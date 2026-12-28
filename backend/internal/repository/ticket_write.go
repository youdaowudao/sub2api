package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/Wei-Shaw/sub2api/internal/service/ticket"
)

// Keep the lock and the count in separate statements at READ COMMITTED. A
// waiter must count the first transaction's newly committed ticket.
func lockTicketQuota(ctx context.Context, tx *sql.Tx, userID int64) error {
	_, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('tickets:' || $1::text,0))`, userID)
	return err
}

const pendingTickets = `SELECT COALESCE(jsonb_agg(jsonb_build_object('id',id,'title',title) ORDER BY id),'[]'::jsonb)
    FROM support_tickets WHERE user_id=$1 AND (($2::bigint=0 AND site_id IS NULL) OR ($2>0 AND site_id IS NOT NULL AND site_id=$2)) AND status='open' AND last_answer_id=0`

func (r *ticketRepository) Create(ctx context.Context, a ticket.Actor, c ticket.Command) (ticket.Result, error) {
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return ticket.Result{}, err
	}
	defer func() { _ = tx.Rollback() }()
	if err := lockTicketQuota(ctx, tx, a.ID); err != nil {
		return ticket.Result{}, err
	}
	var existing ticket.State
	var id int64
	var hash string
	var pending []byte
	err = tx.QueryRowContext(ctx, `
        SELECT COALESCE(t.id,0), COALESCE(m.request_hash,''), COALESCE(t.status,''),
               COALESCE(t.last_event_id,0),COALESCE(t.visible_event_id,0),
               COALESCE(t.last_message_id,0),COALESCE(t.last_answer_id,0),
               (`+pendingTickets+`)
        FROM (SELECT 1) seed
        LEFT JOIN support_ticket_messages m ON m.actor_id=$1 AND m.request_id=$3 AND m.action='create'
        LEFT JOIN support_tickets t ON t.id=m.ticket_id AND t.user_id=$1 AND t.site_id IS NOT DISTINCT FROM NULLIF($2::bigint,0)`, a.ID, a.SiteID, c.RequestID).
		Scan(&id, &hash, &existing.Status, &existing.LastEvent, &existing.VisibleEvent, &existing.LastMessage, &existing.LastAnswer, &pending)
	if err != nil {
		return ticket.Result{}, err
	}
	if id != 0 {
		return ticket.Replay(existing.Result(id, false), hash, c.Hash)
	}
	var result ticket.Result
	if err := json.Unmarshal(pending, &result.Limit); err != nil {
		return ticket.Result{}, err
	}
	if result.Full() {
		return result, nil
	}
	var messageID int64
	err = tx.QueryRowContext(ctx, `
        INSERT INTO support_tickets(site_id,user_id,title,order_id,error_id,last_event_id,visible_event_id,last_message_id,visible_actor_id)
        SELECT NULLIF($5::bigint,0),$1,$2,NULLIF($3::bigint,0),NULLIF($4::bigint,0),seq.id,seq.id,seq.id,$1
        FROM (SELECT nextval(pg_get_serial_sequence('support_ticket_messages','id')) AS id) seq
        RETURNING id,last_message_id`, a.ID, c.Title, c.OrderID, c.ErrorID, a.SiteID).Scan(&id, &messageID)
	if err != nil {
		return ticket.Result{}, err
	}
	event, err := insertTicketEvent(ctx, tx, a, id, messageID, c)
	if err != nil {
		return ticket.Result{}, err
	}
	state := ticket.State{Status: ticket.Open, LastEvent: messageID, VisibleEvent: messageID, LastMessage: messageID}
	return commitTicket(tx, state.Result(id, false), event)
}

func insertTicketEvent(ctx context.Context, tx *sql.Tx, a ticket.Actor, id, messageID int64, c ticket.Command) (ticket.Message, error) {
	images := "[]"
	if len(c.Images) > 0 {
		encoded, err := json.Marshal(c.Images)
		if err != nil {
			return ticket.Message{}, err
		}
		images = string(encoded)
	}
	event := ticket.Message{Staff: a.Staff(), Body: c.Body, Images: c.Images, Action: c.Action}
	if a.Staff() {
		event.ActorID = a.ID
	}
	err := tx.QueryRowContext(ctx, `
        INSERT INTO support_ticket_messages(id,ticket_id,actor_id,staff,action,target_id,body,images,request_id,request_hash)
        VALUES(COALESCE(NULLIF($1::bigint,0),nextval(pg_get_serial_sequence('support_ticket_messages','id'))),
            $2,$3,$4,$5,NULLIF($6::bigint,0),$7,$8::jsonb,$9,$10)
        ON CONFLICT (ticket_id,actor_id,staff,request_id) DO NOTHING RETURNING id,created_at`,
		messageID, id, a.ID, a.Staff(), c.Action, c.TargetID, c.Body, images, c.RequestID, c.Hash).Scan(&event.ID, &event.Time)
	if a.Staff() && (c.Action == ticket.Reply || c.Action == ticket.ReplyClose) {
		event.RevisionID = event.ID
	}
	return event, err
}

func commitTicket(tx *sql.Tx, result ticket.Result, event ticket.Message) (ticket.Result, error) {
	if err := tx.Commit(); err != nil {
		// A connection failure at COMMIT may have left a durable message.
		// Never delete its files on an ambiguous outcome.
		return ticket.Result{KeepFiles: true}, err
	}
	result.Event = &event
	return result, nil
}

func (r *ticketRepository) Change(ctx context.Context, a ticket.Actor, id int64, c ticket.Command) (ticket.Result, error) {
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return ticket.Result{}, err
	}
	defer func() { _ = tx.Rollback() }()
	var state ticket.State
	var userID, siteID, lastActor int64
	var lastStaff bool
	err = tx.QueryRowContext(ctx, `
        SELECT t.user_id,COALESCE(t.site_id,0),t.status,t.last_event_id,t.visible_event_id,
               t.last_message_id,t.last_answer_id,t.visible_actor_id,t.visible_staff
        FROM support_tickets t
        WHERE `+ticketScope+` AND t.id=$5 FOR UPDATE OF t`, a.ID, a.Staff(), a.SiteID, a.Admin, id).
		Scan(&userID, &siteID, &state.Status, &state.LastEvent, &state.VisibleEvent, &state.LastMessage, &state.LastAnswer, &lastActor, &lastStaff)
	if errors.Is(err, sql.ErrNoRows) {
		return ticket.Result{}, ticket.ErrNotFound
	}
	if err != nil {
		return ticket.Result{}, err
	}
	current := state.Result(id, a.Staff())
	next, err := state.Next(a, c)
	if err != nil {
		return replayTicket(ctx, tx, a, siteID, c, current, err)
	}
	if c.Action == ticket.Undo && (lastActor != a.ID || lastStaff != a.Staff()) {
		return replayTicket(ctx, tx, a, siteID, c, current, ticket.ErrChanged)
	}
	if c.Action == ticket.Edit {
		var revision int64
		err := tx.QueryRowContext(ctx, `
            SELECT COALESCE(max(edit.id),m.id)
            FROM support_ticket_messages m
            LEFT JOIN support_ticket_messages edit ON edit.ticket_id=m.ticket_id AND edit.action='edit' AND edit.target_id=m.id
            WHERE m.ticket_id=$1 AND m.id=$2 AND m.staff AND m.action IN ('reply','reply_close')
            GROUP BY m.id`, id, c.TargetID).Scan(&revision)
		if errors.Is(err, sql.ErrNoRows) {
			return ticket.Result{}, ticket.ErrNotFound
		}
		if err != nil {
			return ticket.Result{}, err
		}
		if revision != c.RevisionID {
			return replayTicket(ctx, tx, a, siteID, c, current, ticket.ErrEdited)
		}
	}
	if state.NeedsSlot(next) {
		if err := lockTicketQuota(ctx, tx, userID); err != nil {
			return ticket.Result{}, err
		}
		var pending []byte
		if err := tx.QueryRowContext(ctx, pendingTickets, userID, siteID).Scan(&pending); err != nil {
			return ticket.Result{}, err
		}
		var limit ticket.Result
		if err := json.Unmarshal(pending, &limit.Limit); err != nil {
			return ticket.Result{}, err
		}
		if limit.Full() {
			return limit, nil
		}
	}
	event, err := insertTicketEvent(ctx, tx, a, id, 0, c)
	if errors.Is(err, sql.ErrNoRows) {
		return replayTicket(ctx, tx, a, siteID, c, current, ticket.ErrDuplicate)
	}
	if err != nil {
		return ticket.Result{}, err
	}
	state.Apply(event.ID, c.Action, next, a.Staff())
	if c.Action != ticket.Edit {
		lastActor, lastStaff = a.ID, a.Staff()
	}
	// Derive the owner queue from the mutation snapshot. A stale sidebar
	// count of one cannot hide a second conversation opened before this close.
	result := state.Result(id, a.Staff())
	err = tx.QueryRowContext(ctx, `
        UPDATE support_tickets SET status=$2,last_event_id=$3,visible_event_id=$4,
            last_message_id=$5,last_answer_id=$6,visible_actor_id=$7,visible_staff=$8,updated_at=now() WHERE id=$1
        RETURNING CASE WHEN $9::boolean THEN
            (SELECT count(*) FROM support_tickets other
             WHERE other.site_id=$10 AND other.status='open' AND other.id<>$1)
            + CASE WHEN status='open' THEN 1 ELSE 0 END
        END`,
		id, state.Status, state.LastEvent, state.VisibleEvent, state.LastMessage, state.LastAnswer, lastActor, lastStaff, a.Owner, siteID).Scan(&result.PartnerOpen)
	if err != nil {
		return ticket.Result{}, err
	}
	return commitTicket(tx, result, event)
}

func replayTicket(ctx context.Context, tx *sql.Tx, a ticket.Actor, siteID int64, c ticket.Command, current ticket.Result, conflict error) (ticket.Result, error) {
	var hash string
	err := tx.QueryRowContext(ctx, `
        SELECT request_hash, CASE WHEN $5::boolean THEN
            (SELECT count(*) FROM support_tickets WHERE site_id=$6 AND status='open')
        END
        FROM support_ticket_messages
        WHERE ticket_id=$1 AND actor_id=$2 AND staff=$3 AND request_id=$4`, current.ID, a.ID, a.Staff(), c.RequestID, a.Owner, siteID).Scan(&hash, &current.PartnerOpen)
	if errors.Is(err, sql.ErrNoRows) {
		return ticket.Result{}, conflict
	}
	if err != nil {
		return ticket.Result{}, err
	}
	return ticket.Replay(current, hash, c.Hash)
}
