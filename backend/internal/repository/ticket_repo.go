package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/service/ticket"
)

type ticketRepository struct {
	db *sql.DB
}

func NewTicketRepository(db *sql.DB) ticket.Repository {
	return &ticketRepository{db: db}
}

// A personal request always includes both the owner and the main-site scope.
// Only the authenticated admin route can select the cross-site management view.
const ticketScope = `($2::boolean OR (t.user_id = $1 AND t.site_id IS NULL))`

func (r *ticketRepository) Summary(ctx context.Context, a ticket.Actor) (ticket.Summary, error) {
	var s ticket.Summary
	var open, unread []byte
	err := r.db.QueryRowContext(ctx, `
        SELECT COALESCE(jsonb_object_agg(id,visible_event_id) FILTER (WHERE mine AND status='open'),'{}'::jsonb),
               COALESCE(jsonb_object_agg(id,last_answer_id)
                   FILTER (WHERE mine AND last_answer_id>read_message_id),'{}'::jsonb),
               count(*) FILTER (WHERE $2 AND status='open'),
               COALESCE(max(last_event_id) FILTER (WHERE $2 AND status='open'),0)
        FROM (
            SELECT id, status, visible_event_id, last_answer_id, read_message_id, last_event_id,
                   user_id=$1 AND site_id IS NULL AS mine
            FROM support_tickets
            WHERE (user_id=$1 AND site_id IS NULL) OR ($2::boolean AND status='open')
        ) scope`, a.ID, a.Admin).Scan(&open, &unread, &s.Managed, &s.LatestEvent)
	if err != nil {
		return s, err
	}
	if err := json.Unmarshal(open, &s.Open); err != nil {
		return s, err
	}
	return s, json.Unmarshal(unread, &s.Unread)
}

const ticketColumns = `
    t.id, t.title, t.status, t.status='open' AND t.last_message_id<>t.last_answer_id,
    t.last_answer_id>0, CASE WHEN $2 THEN t.last_event_id ELSE t.visible_event_id END,
    NOT $2 AND t.last_answer_id>t.read_message_id, t.read_message_id, t.last_answer_id,
    LEFT(COALESCE(NULLIF(revision.body,''), NULLIF(msg.body,''), '图片'), 160),
    CASE WHEN $2 THEN t.updated_at ELSE visible.created_at END,
    CASE WHEN $2 THEN t.user_id ELSE 0 END, COALESCE(u.email, ''),
    COALESCE(t.site_id,0), COALESCE(site.name,''), COALESCE(t.order_id,0), COALESCE(t.error_id,0)
    FROM support_tickets t
    JOIN support_ticket_messages msg ON msg.id=t.last_message_id AND msg.ticket_id=t.id
    JOIN support_ticket_messages visible ON visible.id=t.visible_event_id AND visible.ticket_id=t.id
    LEFT JOIN LATERAL (
        SELECT body FROM support_ticket_messages
        WHERE ticket_id=t.id AND target_id=msg.id AND action='edit'
        ORDER BY id DESC LIMIT 1
    ) revision ON true
    LEFT JOIN users u ON $2 AND u.id=t.user_id AND u.partner_site_id IS NOT DISTINCT FROM t.site_id
    LEFT JOIN partner_sites site ON $2 AND site.id=t.site_id
    WHERE ` + ticketScope

type ticketScanner interface {
	Scan(...any) error
}

func scanTicket(row ticketScanner) (ticket.Item, error) {
	var item ticket.Item
	err := row.Scan(&item.ID, &item.Title, &item.Status, &item.Pending, &item.Answered, &item.Version,
		&item.Unread, &item.ReadMessageID, &item.AnswerID, &item.Preview, &item.UpdatedAt, &item.UserID, &item.Email, &item.SiteID,
		&item.SiteName, &item.OrderID, &item.ErrorID)
	if errors.Is(err, sql.ErrNoRows) {
		return item, ticket.ErrNotFound
	}
	return item, err
}

func (r *ticketRepository) List(ctx context.Context, a ticket.Actor, q ticket.Query) (ticket.Page, error) {
	page := ticket.Page{Items: []ticket.Item{}}
	rows, err := r.db.QueryContext(ctx, `SELECT `+ticketColumns+`
        AND (t.status<>'open')=$3
        AND ($4::text='' OR t.status=$4 OR ($4='pending' AND t.status='open' AND t.last_message_id<>t.last_answer_id)
            OR ($4='answered' AND t.status='open' AND t.last_message_id=t.last_answer_id))
        AND ($5::bigint=0 OR t.site_id=$5)
        AND ($6::text='' OR t.id::text=$6 OR strpos(lower(t.title),lower($6))>0
            OR ($2 AND (t.user_id::text=$6 OR strpos(lower(u.email),lower($6))>0 OR strpos(lower(site.name),lower($6))>0)))
        ORDER BY (t.status='open' AND t.last_message_id<>t.last_answer_id) DESC,
            CASE WHEN $2 THEN t.last_event_id ELSE t.visible_event_id END DESC
        LIMIT $7 OFFSET $8`, a.ID, a.Admin, q.Archived, q.Status, q.SiteID, strings.TrimSpace(q.Search), q.Size+1, (q.Page-1)*q.Size)
	if err != nil {
		return page, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		if len(page.Items) == q.Size {
			page.More = true
			break
		}
		item, err := scanTicket(rows)
		if err != nil {
			return page, err
		}
		page.Items = append(page.Items, item)
	}
	return page, rows.Err()
}

func (r *ticketRepository) Detail(ctx context.Context, a ticket.Actor, id, before int64, size int) (ticket.Detail, error) {
	detail := ticket.Detail{Messages: []ticket.Message{}}
	item, err := scanTicket(r.db.QueryRowContext(ctx, `SELECT `+ticketColumns+` AND t.id=$3`, a.ID, a.Admin, id))
	if err != nil {
		return detail, err
	}
	detail.Item = item
	// Pin the visible thread to the first read. A concurrent reply remains
	// unread until its own message has actually been returned to the caller.
	rows, err := r.db.QueryContext(ctx, `
        WITH staff AS (
            SELECT actor_id, row_number() OVER (ORDER BY min(id)) AS number
            FROM support_ticket_messages
            WHERE ticket_id=$1 AND staff AND action IN ('reply','reply_close')
            GROUP BY actor_id
        ), messages AS (
            SELECT * FROM support_ticket_messages
            WHERE ticket_id=$1 AND action<>'edit' AND id<=$2 AND ($3::bigint=0 OR id<$3)
            ORDER BY id DESC LIMIT $4
        )
        SELECT m.id,m.action,m.staff,COALESCE(s.number,0),
               COALESCE(ed.current_body,m.body),m.images,m.created_at,
               CASE WHEN $5 THEN m.actor_id ELSE 0 END,
               CASE WHEN $5 AND m.staff AND m.action IN ('reply','reply_close') THEN COALESCE(ed.last_id,m.id) ELSE 0 END,
               CASE WHEN $5 AND ed.last_id IS NOT NULL THEN m.body ELSE '' END,
               CASE WHEN $5 THEN COALESCE(ed.history,'[]'::jsonb) ELSE '[]'::jsonb END
        FROM messages m
        LEFT JOIN staff s ON m.staff AND s.actor_id=m.actor_id
        LEFT JOIN LATERAL (
            SELECT max(id) AS last_id, (array_agg(body ORDER BY id DESC))[1] AS current_body,
                   jsonb_agg(jsonb_build_object('id',id,'actor_id',actor_id,'body',body,'time',created_at) ORDER BY id) AS history
            FROM support_ticket_messages
            WHERE ticket_id=m.ticket_id AND action='edit' AND target_id=m.id
        ) ed ON true
        ORDER BY m.id DESC`, id, item.Version, before, size+1, a.Admin)
	if err != nil {
		return detail, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		if len(detail.Messages) == size {
			detail.More = true
			break
		}
		var msg ticket.Message
		var images, history []byte
		if err := rows.Scan(&msg.ID, &msg.Action, &msg.Staff, &msg.Number, &msg.Body, &images, &msg.Time,
			&msg.ActorID, &msg.RevisionID, &msg.Original, &history); err != nil {
			return detail, err
		}
		if err := json.Unmarshal(images, &msg.Images); err != nil {
			return detail, err
		}
		if err := json.Unmarshal(history, &msg.Revisions); err != nil {
			return detail, err
		}
		if !a.Admin && item.Unread && msg.ID > item.ReadMessageID && detail.ReadThrough == 0 && msg.Staff && (msg.Action == ticket.Reply || msg.Action == ticket.ReplyClose) {
			detail.ReadThrough = msg.ID
		}
		detail.Messages = append(detail.Messages, msg)
	}
	return detail, rows.Err()
}

func (r *ticketRepository) Read(ctx context.Context, userID, id, through int64) (ticket.ReadResult, error) {
	var result ticket.ReadResult
	err := r.db.QueryRowContext(ctx, `
        UPDATE support_tickets t SET read_message_id=$3
        WHERE t.user_id=$1 AND t.site_id IS NULL AND t.id=$2
          AND t.read_message_id<$3 AND $3<=t.last_answer_id
          AND EXISTS (SELECT 1 FROM support_ticket_messages m
                WHERE m.ticket_id=t.id AND m.id=$3 AND m.staff AND m.action IN ('reply','reply_close'))
        RETURNING t.last_answer_id>t.read_message_id`, userID, id, through).Scan(&result.Unread)
	if errors.Is(err, sql.ErrNoRows) {
		return result, nil
	}
	result.Changed = err == nil
	return result, err
}

func (r *ticketRepository) Image(ctx context.Context, a ticket.Actor, id, messageID int64, key string) (ticket.Image, error) {
	var img ticket.Image
	err := r.db.QueryRowContext(ctx, `
        SELECT image->>'id', image->>'mime'
        FROM support_tickets t
        JOIN support_ticket_messages m ON m.ticket_id=t.id
        CROSS JOIN LATERAL jsonb_array_elements(m.images) AS image
        WHERE `+ticketScope+` AND t.id=$3 AND m.id=$4 AND image->>'id'=$5`, a.ID, a.Admin, id, messageID, key).Scan(&img.ID, &img.MIME)
	if errors.Is(err, sql.ErrNoRows) {
		return img, ticket.ErrNotFound
	}
	return img, err
}
