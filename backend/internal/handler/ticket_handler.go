package handler

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/Wei-Shaw/sub2api/internal/service/ticket"
	"github.com/gin-gonic/gin"
)

type TicketHandler struct {
	repo     ticket.Repository
	files    *ticket.Files
	payments *service.PaymentService
	settings *service.SettingService
	ops      *service.OpsService
}

func NewTicketHandler(repo ticket.Repository, files *ticket.Files, payments *service.PaymentService, settings *service.SettingService, ops *service.OpsService) *TicketHandler {
	return &TicketHandler{repo: repo, files: files, payments: payments, settings: settings, ops: ops}
}

func (h *TicketHandler) Register(group *gin.RouterGroup, admin bool) {
	h.register(group, admin, false)
}

func (h *TicketHandler) RegisterOwner(group *gin.RouterGroup) {
	h.register(group.Group("/partner"), false, true)
}

func (h *TicketHandler) register(group *gin.RouterGroup, admin, owner bool) {
	routes := group.Group("/tickets", func(c *gin.Context) {
		subject, ok := middleware.GetAuthSubjectFromContext(c)
		_, machine := middleware.MachineCredentialReason(c)
		if !ok || subject.UserID <= 0 || machine || admin && c.GetString("auth_method") != service.AuditAuthMethodJWT {
			c.Abort()
			response.Forbidden(c, "请使用网页登录工单")
			return
		}
		siteID := service.PartnerSiteID(c.Request.Context())
		if (admin || owner) && siteID != 0 {
			c.AbortWithStatus(http.StatusNotFound)
			return
		}
		c.Header("Cache-Control", "private, no-store")
		c.Set("ticket_actor", ticket.Actor{ID: subject.UserID, Admin: admin, Owner: owner, SiteID: siteID})
	})
	routes.GET("", h.List)
	routes.GET("/:id", h.Detail)
	routes.GET("/:id/messages/:messageID/images/:imageID", h.Image)
	routes.POST("/:id/actions", h.Change)
	if !admin && !owner {
		routes.POST("", h.Create)
		routes.POST("/:id/read", h.Read)
	}
}

func ticketActor(c *gin.Context) ticket.Actor {
	actor, ok := c.MustGet("ticket_actor").(ticket.Actor)
	if !ok {
		panic("invalid ticket actor")
	}
	return actor
}

func ticketID(c *gin.Context, key string) int64 {
	id, err := strconv.ParseInt(c.Param(key), 10, 64)
	if err != nil || id <= 0 {
		response.ErrorFrom(c, ticket.ErrNotFound)
		return 0
	}
	return id
}

func (h *TicketHandler) List(c *gin.Context) {
	page, size := response.ParsePagination(c)
	query := ticket.Query{Archived: c.Query("archive") == "1", Search: c.Query("search"), Status: c.Query("status"), Page: page, Size: size}
	if site := c.Query("site_id"); site != "" {
		id, err := strconv.ParseInt(site, 10, 64)
		if err != nil || id <= 0 || !ticketActor(c).Admin {
			response.ErrorFrom(c, ticket.ErrInvalid)
			return
		}
		query.SiteID = id
	}
	result, err := h.repo.List(c.Request.Context(), ticketActor(c), query)
	if !response.ErrorFrom(c, err) {
		response.Success(c, result)
	}
}

func (h *TicketHandler) Detail(c *gin.Context) {
	id := ticketID(c, "id")
	if id == 0 {
		return
	}
	_, size := response.ParsePagination(c)
	before, err := strconv.ParseInt(c.DefaultQuery("before", "0"), 10, 64)
	if err != nil || before < 0 {
		response.ErrorFrom(c, ticket.ErrInvalid)
		return
	}
	result, err := h.repo.Detail(c.Request.Context(), ticketActor(c), id, before, size)
	if !response.ErrorFrom(c, err) {
		response.Success(c, result)
	}
}

func (h *TicketHandler) Read(c *gin.Context) {
	id := ticketID(c, "id")
	if id == 0 {
		return
	}
	var data struct {
		Through int64 `json:"through"`
	}
	if c.ShouldBindJSON(&data) != nil || data.Through <= 0 {
		response.ErrorFrom(c, ticket.ErrInvalid)
		return
	}
	result, err := h.repo.Read(c.Request.Context(), ticketActor(c), id, data.Through)
	if !response.ErrorFrom(c, err) {
		response.Success(c, result)
	}
}

func (h *TicketHandler) Image(c *gin.Context) {
	id := ticketID(c, "id")
	if id == 0 {
		return
	}
	messageID := ticketID(c, "messageID")
	if messageID == 0 {
		return
	}
	image, err := h.repo.Image(c.Request.Context(), ticketActor(c), id, messageID, c.Param("imageID"))
	if response.ErrorFrom(c, err) {
		return
	}
	file, err := h.files.Open(image.ID, time.Now())
	if response.ErrorFrom(c, err) {
		return
	}
	defer func() { _ = file.Close() }()
	c.Header("Content-Type", image.MIME)
	c.Header("Content-Security-Policy", "default-src 'none'; sandbox")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Content-Disposition", "attachment")
	http.ServeContent(c.Writer, c.Request, "", time.Time{}, file)
}

func (h *TicketHandler) Create(c *gin.Context) {
	h.submit(c, 0)
}

func (h *TicketHandler) Change(c *gin.Context) {
	if id := ticketID(c, "id"); id != 0 {
		h.submit(c, id)
	}
}

func readTicketCommand(c *gin.Context) (ticket.Command, [][]byte, error) {
	var cmd ticket.Command
	if c.ContentType() != "multipart/form-data" {
		err := c.ShouldBindJSON(&cmd)
		return cmd, nil, err
	}
	reader, err := c.Request.MultipartReader()
	if err != nil {
		return cmd, nil, err
	}
	var images [][]byte
	for {
		part, err := reader.NextPart()
		if errors.Is(err, io.EOF) {
			return cmd, images, nil
		}
		if err != nil {
			return cmd, nil, err
		}
		data, err := io.ReadAll(part)
		if err != nil {
			return cmd, nil, err
		}
		switch part.FormName() {
		case "command":
			if err := json.Unmarshal(data, &cmd); err != nil {
				return cmd, nil, err
			}
		case "images":
			images = append(images, data)
		default:
			return cmd, nil, ticket.ErrInvalid
		}
	}
}

func (h *TicketHandler) submit(c *gin.Context, id int64) {
	actor := ticketActor(c)
	cmd, uploads, err := readTicketCommand(c)
	if err != nil {
		var large *http.MaxBytesError
		if errors.As(err, &large) {
			response.Error(c, http.StatusRequestEntityTooLarge, "工单内容和图片超过请求大小限制，请减少图片再提交")
			return
		}
		response.BadRequest(c, "工单内容读取失败，请检查后重试")
		return
	}
	if (id == 0) != (cmd.Action == ticket.Create) {
		response.ErrorFrom(c, ticket.ErrInvalid)
		return
	}
	if response.ErrorFrom(c, cmd.Prepare(actor, uploads)) {
		return
	}
	ctx := c.Request.Context()
	if cmd.OrderID != 0 {
		if _, err := h.payments.GetActorOrder(ctx, cmd.OrderID, enterpriseActor(c)); err != nil {
			response.NotFound(c, "找不到这笔订单，请取消关联后再提交")
			return
		}
	}
	if cmd.ErrorID != 0 {
		if !h.settings.IsUserErrorViewAllowed(ctx) {
			response.Forbidden(c, "当前无法查看报错详情，请取消关联后再提交")
			return
		}
		if _, err := h.ops.GetUserErrorRequestDetail(ctx, actor.ID, cmd.ErrorID); err != nil {
			if infraerrors.IsNotFound(err) {
				response.NotFound(c, "找不到这条报错，请取消关联后再提交")
			} else {
				response.ErrorFrom(c, err)
			}
			return
		}
	}
	cmd.Images, err = h.files.Save(uploads, time.Now())
	if err != nil {
		if errors.Is(err, ticket.ErrImage) {
			response.ErrorFrom(c, err)
		} else {
			response.InternalError(c, "图片保存失败，工单未提交，请稍后重试")
		}
		return
	}
	var result ticket.Result
	if id == 0 {
		result, err = h.repo.Create(ctx, actor, cmd)
	} else {
		result, err = h.repo.Change(ctx, actor, id, cmd)
	}
	if !result.KeepFiles && (err != nil || result.Replayed || result.Full()) {
		h.files.Discard(cmd.Images)
	}
	if !response.ErrorFrom(c, err) {
		response.Success(c, result)
	}
}
