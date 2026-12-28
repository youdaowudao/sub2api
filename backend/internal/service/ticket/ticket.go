package ticket

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const (
	Open       = "open"
	Resolved   = "resolved"
	Closed     = "closed"
	Create     = "create"
	Reply      = "reply"
	ReplyClose = "reply_close"
	Edit       = "edit"
	Resolve    = "resolve"
	Close      = "close"
	Reopen     = "reopen"
	Undo       = "undo"
	MaxPending = 3
)

var (
	ErrNotFound  = infraerrors.NotFound("TICKET_NOT_FOUND", "工单不存在或无权查看")
	ErrChanged   = infraerrors.New(409, "TICKET_CHANGED", "工单有新消息，请先查看最新内容")
	ErrClosed    = infraerrors.New(409, "TICKET_CLOSED", "工单已归档，请先重新打开")
	ErrEdited    = infraerrors.New(409, "TICKET_EDITED", "这条回复已更新，请查看最新内容")
	ErrDuplicate = infraerrors.New(409, "TICKET_REQUEST_REUSED", "这次提交的内容已改变，请重新提交")
	ErrInvalid   = infraerrors.BadRequest("TICKET_INVALID", "请检查工单内容和操作")
	ErrImage     = infraerrors.BadRequest("TICKET_IMAGE_INVALID", "图片无法识别或内容不完整，请重新选择")
	ErrMissing   = infraerrors.NotFound("TICKET_IMAGE_MISSING", "图片不可用")
	ErrExpired   = infraerrors.NotFound("TICKET_IMAGE_EXPIRED", "图片已清理")
)

type Actor struct {
	ID           int64
	Admin        bool
	Owner        bool
	IncludeOwned bool  // Include the signed-in owner’s queue in profile counts.
	SiteID       int64 // Trusted request host for personal tickets. Zero means main site.
}

func (a Actor) Staff() bool { return a.Admin || a.Owner }

type Summary struct {
	Open          map[int64]int64 `json:"open"`
	Unread        map[int64]int64 `json:"unread"`
	PartnerOpen   int64           `json:"partner_open,omitempty"`
	Finance       int64           `json:"finance,omitempty"`
	LatestInvoice int64           `json:"latest_invoice,omitempty"`
	Managed       int64           `json:"managed"`
	LatestEvent   int64           `json:"latest_event"`
}

type Query struct {
	Archived bool
	Search   string
	Status   string
	SiteID   int64
	Page     int
	Size     int
}

type Item struct {
	ReadMessageID int64     `json:"-"`
	AnswerID      int64     `json:"answer_id"`
	ID            int64     `json:"id"`
	Title         string    `json:"title"`
	Status        string    `json:"status"`
	Pending       bool      `json:"pending"`
	Answered      bool      `json:"answered"`
	Version       int64     `json:"version"`
	Unread        bool      `json:"unread"`
	Preview       string    `json:"preview"`
	UpdatedAt     time.Time `json:"updated_at"`
	UserID        int64     `json:"user_id,omitempty"`
	Email         string    `json:"email,omitempty"`
	SiteID        int64     `json:"site_id,omitempty"`
	SiteName      string    `json:"site_name,omitempty"`
	OrderID       int64     `json:"order_id,omitempty"`
	ErrorID       int64     `json:"error_id,omitempty"`
}

type Page struct {
	Items []Item `json:"items"`
	More  bool   `json:"more"`
}

type Image struct {
	ID   string `json:"id"`
	MIME string `json:"mime"`
}

type Revision struct {
	ID      int64     `json:"id"`
	ActorID int64     `json:"actor_id"`
	Body    string    `json:"body"`
	Time    time.Time `json:"time"`
}

type Message struct {
	ID         int64      `json:"id"`
	Action     string     `json:"action"`
	Staff      bool       `json:"staff"`
	Number     int        `json:"number,omitempty"`
	Body       string     `json:"body"`
	Images     []Image    `json:"images,omitempty"`
	Time       time.Time  `json:"time"`
	ActorID    int64      `json:"actor_id,omitempty"`
	RevisionID int64      `json:"revision_id,omitempty"`
	Original   string     `json:"original,omitempty"`
	Revisions  []Revision `json:"revisions,omitempty"`
}

type Detail struct {
	Item        Item      `json:"item"`
	Messages    []Message `json:"messages"`
	More        bool      `json:"more"`
	ReadThrough int64     `json:"read_through,omitempty"`
}

type Command struct {
	Action     string  `json:"action"`
	RequestID  string  `json:"request_id"`
	Title      string  `json:"title"`
	Body       string  `json:"body"`
	OrderID    int64   `json:"order_id"`
	ErrorID    int64   `json:"error_id"`
	Version    int64   `json:"version"`
	TargetID   int64   `json:"target_id"`
	RevisionID int64   `json:"revision_id"`
	Images     []Image `json:"-"`
	Hash       string  `json:"-"`
}

type ReadResult struct {
	Changed bool `json:"changed"`
	Unread  bool `json:"unread"`
}

type Reference struct {
	ID    int64  `json:"id"`
	Title string `json:"title"`
}

type Result struct {
	Event       *Message    `json:"event,omitempty"`
	KeepFiles   bool        `json:"-"`
	ID          int64       `json:"id"`
	Status      string      `json:"status"`
	Version     int64       `json:"version"`
	Pending     bool        `json:"pending"`
	Answered    bool        `json:"answered"`
	PartnerOpen *int64      `json:"partner_open,omitempty"`
	Replayed    bool        `json:"replayed,omitempty"`
	Limit       []Reference `json:"limit,omitempty"`
}

type Repository interface {
	Summary(context.Context, Actor) (Summary, error)
	List(context.Context, Actor, Query) (Page, error)
	Detail(context.Context, Actor, int64, int64, int) (Detail, error)
	Image(context.Context, Actor, int64, int64, string) (Image, error)
	Read(context.Context, Actor, int64, int64) (ReadResult, error)
	Create(context.Context, Actor, Command) (Result, error)
	Change(context.Context, Actor, int64, Command) (Result, error)
}

// Prepare validates the public command and fingerprints the submitted content,
// independent of the random filenames assigned on each attempt.
func (c *Command) Prepare(actor Actor, uploads [][]byte) error {
	c.RequestID = strings.TrimSpace(c.RequestID)
	c.Title = strings.TrimSpace(c.Title)
	if c.RequestID == "" || actor.ID <= 0 || c.OrderID < 0 || c.ErrorID < 0 || c.OrderID > 0 && c.ErrorID > 0 {
		return ErrInvalid
	}
	if c.Action != Create && (c.Title != "" || c.OrderID != 0 || c.ErrorID != 0) {
		return ErrInvalid
	}
	hasText := strings.TrimSpace(c.Body) != ""
	switch c.Action {
	case Create, Reply, ReplyClose:
		if !hasText && len(uploads) == 0 {
			return infraerrors.BadRequest("TICKET_EMPTY", "请填写内容或添加图片")
		}
		if c.Action == Create && (actor.Staff() || c.Title == "") || c.Action == ReplyClose && !actor.Staff() {
			return ErrInvalid
		}
	case Edit:
		if !actor.Admin || c.TargetID <= 0 || c.RevisionID <= 0 || len(uploads) != 0 || !hasText {
			return ErrInvalid
		}
	case Resolve, Close, Reopen, Undo:
		if hasText || len(uploads) != 0 || actor.Staff() && c.Action == Resolve {
			return ErrInvalid
		}
	default:
		return ErrInvalid
	}
	if (c.Action != Create && c.Version <= 0) || (c.Action != Edit && (c.TargetID != 0 || c.RevisionID != 0)) {
		return ErrInvalid
	}
	payload, err := json.Marshal(c)
	if err != nil {
		return err
	}
	hash := sha256.New()
	_, _ = hash.Write(payload)
	for _, data := range uploads {
		sum := sha256.Sum256(data)
		_, _ = hash.Write(sum[:])
	}
	c.Hash = hex.EncodeToString(hash.Sum(nil))
	return nil
}

// State is read under the ticket row lock. Only a successful staff reply
// releases the initial quota. A later customer follow-up never takes it back.
type State struct {
	Status       string
	LastEvent    int64
	VisibleEvent int64
	LastMessage  int64
	LastAnswer   int64
}

func (s State) Result(id int64, admin bool) Result {
	version := s.VisibleEvent
	if admin {
		version = s.LastEvent
	}
	return Result{ID: id, Status: s.Status, Version: version, Pending: s.Status == Open && s.LastMessage != s.LastAnswer, Answered: s.LastAnswer > 0}
}

func (s State) Next(actor Actor, c Command) (string, error) {
	if (c.Action == Reply || c.Action == ReplyClose) && s.Status != Open {
		return "", ErrClosed
	}
	if c.Version != s.Result(0, actor.Staff()).Version {
		return "", ErrChanged
	}
	if c.Action == Edit && !actor.Admin {
		return "", ErrInvalid
	}
	if c.Action == Edit {
		return s.Status, nil
	}
	if c.Action == Reply {
		return Open, nil
	}
	if c.Action == Reopen || c.Action == Undo {
		if s.Status == Open {
			return "", ErrChanged
		}
		return Open, nil
	}
	if s.Status != Open {
		return "", ErrClosed
	}
	switch c.Action {
	case Resolve:
		return Resolved, nil
	case Close, ReplyClose:
		return Closed, nil
	}
	return "", ErrInvalid
}

func (s *State) Apply(id int64, action, status string, staff bool) {
	s.Status = status
	s.LastEvent = id
	if action != Edit {
		s.VisibleEvent = id
	}
	if action == Reply || action == ReplyClose || action == Create {
		s.LastMessage = id
		if staff {
			s.LastAnswer = id
		}
	}
}

func (s State) NeedsSlot(status string) bool {
	return s.Status != Open && status == Open && s.LastAnswer == 0
}

func Replay(result Result, stored, supplied string) (Result, error) {
	if stored != supplied {
		return Result{}, ErrDuplicate
	}
	result.Replayed = true
	return result, nil
}

func (r Result) Full() bool {
	return len(r.Limit) >= MaxPending
}
