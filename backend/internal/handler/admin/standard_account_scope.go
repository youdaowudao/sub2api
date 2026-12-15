package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"strconv"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

type standardAccountResourceReader interface {
	StandardAccountReplayResources(context.Context, []int64) (map[int64]adminaccess.Account, error)
}

type standardAccountScopeService interface {
	AuthorizeStandardAccountIDs(context.Context, []int64) error
}

func (h *AccountHandler) checkStandardAccountIDs(ctx context.Context, ids []int64) error {
	if adminaccess.StandardAccountPrincipal(ctx) == nil {
		return nil
	}
	checker, ok := h.adminService.(standardAccountScopeService)
	if !ok {
		return infraerrors.ServiceUnavailable("ACCOUNT_SCOPE_UNAVAILABLE", "账号授权校验暂不可用")
	}
	return checker.AuthorizeStandardAccountIDs(ctx, ids)
}

func (h *AccountHandler) authorizeStandardBatchAccounts(c *gin.Context, ids []int64) bool {
	ctx := c.Request.Context()
	if err := h.checkStandardAccountIDs(ctx, ids); err != nil {
		response.ErrorFrom(c, service.StandardAccountBatchError(ctx, err))
		return false
	}
	return true
}

// AuthorizeStandardAccountID handles explicit account IDs on operations that
// would otherwise access a cache or write before loading an account.
func (h *AccountHandler) AuthorizeStandardAccountID(c *gin.Context) {
	ctx := c.Request.Context()
	if adminaccess.StandardAccountPrincipal(ctx) == nil {
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		response.BadRequest(c, "Invalid account ID")
		c.Abort()
		return
	}
	if err := h.checkStandardAccountIDs(ctx, []int64{id}); err != nil {
		response.ErrorFrom(c, err)
		c.Abort()
	}
}

func standardAccountCreateAllowed(c *gin.Context, platform, kind string, groups []int64) bool {
	if err := service.StandardAccountCreateAccess(c.Request.Context(), platform, kind, groups); err != nil {
		response.ErrorFrom(c, err)
		return false
	}
	return true
}

func (h *AccountHandler) standardReplay(c *gin.Context, kind string, sourceIDs ...int64) func(any) (any, error) {
	return func(data any) (any, error) {
		p := adminaccess.StandardAccountPrincipal(c.Request.Context())
		if p == nil {
			return data, nil
		}
		raw, err := json.Marshal(data)
		if err != nil {
			return nil, err
		}
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		var body map[string]any
		if err := dec.Decode(&body); err != nil {
			return nil, service.ErrAccountNotFound
		}
		ids := append([]int64(nil), sourceIDs...)
		readID := func(v any) int64 {
			if n, ok := v.(json.Number); ok {
				id, _ := n.Int64()
				return id
			}
			return 0
		}
		var directID int64
		switch kind {
		case "account":
			directID = readID(body["id"])
			if directID <= 0 {
				return nil, service.ErrAccountNotFound
			}
			ids = append(ids, directID)
		case "batch", "codex":
			listName, idName := "results", "id"
			if kind == "codex" {
				listName, idName = "items", "account_id"
			}
			list, ok := body[listName].([]any)
			if !ok {
				return nil, service.ErrAccountNotFound
			}
			for _, row := range list {
				item, ok := row.(map[string]any)
				if !ok {
					return nil, service.ErrAccountNotFound
				}
				if id := readID(item[idName]); id > 0 {
					ids = append(ids, id)
				}
			}
		default:
			return nil, service.ErrAccountNotFound
		}
		reader, ok := h.adminService.(standardAccountResourceReader)
		if !ok {
			return nil, service.ErrAccountNotFound
		}
		resources, err := reader.StandardAccountReplayResources(c.Request.Context(), ids)
		if err != nil {
			return nil, err
		}
		if directID > 0 {
			resource := resources[directID]
			allowed := func(id int64) bool {
				return slices.Contains(resource.GroupIDs, id) && p.Policy.AllowsGroup(adminaccess.AccountFullPermission, resource, id)
			}
			for _, name := range []string{"group_ids", "groups", "account_groups"} {
				if rows, ok := body[name].([]any); ok {
					out := make([]any, 0, len(rows))
					for _, row := range rows {
						id := readID(row)
						if obj, ok := row.(map[string]any); ok {
							field := "id"
							if name == "account_groups" {
								field = "group_id"
							}
							id = readID(obj[field])
						}
						if allowed(id) {
							out = append(out, row)
						}
					}
					body[name] = out
				}
			}
		}
		return body, nil
	}
}

// Existing handlers keep their own operation and response. Only group-scoped
// writes need to hold membership stable across an external call or several writes.
func (h *AccountHandler) runGroupAccountWrite(ctx context.Context, id int64, run func(context.Context) error) error {
	if p := adminaccess.StandardAccountPrincipal(ctx); p == nil || !p.Policy.HasGroups() {
		return run(ctx)
	}
	svc, ok := h.adminService.(interface {
		RunGroupAccountWrite(context.Context, int64, func(context.Context) error) error
	})
	if !ok {
		return infraerrors.ServiceUnavailable("ACCOUNT_SCOPE_UNAVAILABLE", "账号授权校验暂不可用")
	}
	return svc.RunGroupAccountWrite(ctx, id, run)
}
