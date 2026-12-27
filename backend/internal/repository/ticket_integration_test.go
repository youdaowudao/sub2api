//go:build integration && !red_old

package repository

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/Wei-Shaw/sub2api/internal/service/ticket"
	"github.com/stretchr/testify/require"
)

func TestTicketLifecycle(t *testing.T) {
	ctx := context.Background()
	client := testEntClient(t)
	user := mustCreateUser(t, client, &service.User{})
	other := mustCreateUser(t, client, &service.User{})
	staff := mustCreateUser(t, client, &service.User{Role: service.RoleAdmin})
	actor := ticket.Actor{ID: user.ID}
	admin := ticket.Actor{ID: staff.ID, Admin: true}
	outsider := ticket.Actor{ID: other.ID}
	repo := NewTicketRepository(integrationDB)
	t.Cleanup(func() {
		_, err := integrationDB.ExecContext(ctx, "DELETE FROM support_ticket_messages WHERE ticket_id IN (SELECT id FROM support_tickets WHERE user_id=$1)", actor.ID)
		require.NoError(t, err)
		_, err = integrationDB.ExecContext(ctx, "DELETE FROM support_tickets WHERE user_id=$1", actor.ID)
		require.NoError(t, err)
	})
	create := func(key string) ticket.Command {
		c := ticket.Command{Action: ticket.Create, RequestID: key, Title: "Order " + key, Body: "Help"}
		require.NoError(t, c.Prepare(actor, nil))
		return c
	}
	change := func(who ticket.Actor, id int64, cmd ticket.Command) ticket.Result {
		t.Helper()
		require.NoError(t, cmd.Prepare(who, nil))
		result, err := repo.Change(ctx, who, id, cmd)
		require.NoError(t, err)
		return result
	}
	first, err := repo.Create(ctx, actor, create("one"))
	require.NoError(t, err)
	otherTicket, err := repo.Create(ctx, actor, create("two"))
	require.NoError(t, err)
	var wg sync.WaitGroup
	type attempt struct {
		result ticket.Result
		err    error
	}
	ch := make(chan attempt, 2)
	for i := 0; i < 2; i++ {
		cmd := create(fmt.Sprint(i))
		wg.Add(1)
		go func() {
			defer wg.Done()
			result, err := repo.Create(ctx, actor, cmd)
			ch <- attempt{result, err}
		}()
	}
	wg.Wait()
	close(ch)
	count := 0
	var thirdTicket ticket.Result
	for attempt := range ch {
		require.NoError(t, attempt.err)
		if attempt.result.Full() {
			require.Len(t, attempt.result.Limit, 3)
			count++
		} else {
			thirdTicket = attempt.result
		}
	}
	require.Equal(t, 1, count)
	duplicate, err := repo.Create(ctx, actor, create("one"))
	require.NoError(t, err)
	require.True(t, duplicate.Replayed)
	require.Equal(t, first.ID, duplicate.ID)
	// An unanswered ticket can return to the queue only when a slot exists.
	closed := change(actor, first.ID, ticket.Command{Action: ticket.Resolve, Version: first.Version, RequestID: "close-before-answer"})
	reopened := change(actor, first.ID, ticket.Command{Action: ticket.Undo, Version: closed.Version, RequestID: "undo-before-answer"})
	require.Equal(t, ticket.Open, reopened.Status)
	closed = change(actor, first.ID, ticket.Command{Action: ticket.Close, Version: reopened.Version, RequestID: "close-again"})
	temporary, err := repo.Create(ctx, actor, create("temporary"))
	require.NoError(t, err)
	blocked := change(actor, first.ID, ticket.Command{Action: ticket.Reopen, Version: closed.Version, RequestID: "reopen-when-full"})
	require.Len(t, blocked.Limit, 3)
	after, err := repo.Detail(ctx, actor, first.ID, 0, 20)
	require.NoError(t, err)
	require.Equal(t, ticket.Closed, after.Item.Status)
	require.Equal(t, closed.Version, after.Item.Version)
	change(actor, temporary.ID, ticket.Command{Action: ticket.Close, Version: temporary.Version, RequestID: "free-slot"})
	reopened = change(actor, first.ID, ticket.Command{Action: ticket.Reopen, Version: closed.Version, RequestID: "reopen-with-slot"})
	require.Equal(t, ticket.Open, reopened.Status)
	first.Version = reopened.Version
	answer := change(admin, first.ID, ticket.Command{Action: ticket.Reply, Version: first.Version, Body: "initial answer", RequestID: "answer"})
	require.False(t, answer.Pending)
	require.True(t, answer.Answered)
	fourth, err := repo.Create(ctx, actor, create("four"))
	require.NoError(t, err)
	require.NotZero(t, fourth.ID)
	follow := change(actor, first.ID, ticket.Command{Action: ticket.Reply, Version: answer.Version, Body: "follow-up", RequestID: "follow"})
	require.True(t, follow.Pending)
	require.True(t, follow.Answered)
	summary, err := repo.Summary(ctx, actor)
	require.NoError(t, err)
	require.Equal(t, map[int64]int64{
		first.ID: follow.Version, otherTicket.ID: otherTicket.Version, thirdTicket.ID: thirdTicket.Version, fourth.ID: fourth.Version,
	}, summary.Open)
	require.Equal(t, map[int64]int64{first.ID: answer.Version}, summary.Unread)
	list, err := repo.List(ctx, actor, ticket.Query{Page: 1, Size: 20})
	require.NoError(t, err)
	require.Len(t, list.Items, 4)
	require.Empty(t, list.Items[0].Email)
	_, err = repo.Change(ctx, admin, first.ID, ticket.Command{Action: ticket.Close, RequestID: "stale", Version: answer.Version})
	require.ErrorIs(t, err, ticket.ErrChanged)
	edited := change(admin, first.ID, ticket.Command{Action: ticket.Edit, TargetID: answer.Version, Version: follow.Version, RevisionID: answer.Version, Body: "corrected answer", RequestID: "edit"})
	summary, err = repo.Summary(ctx, actor)
	require.NoError(t, err)
	list, err = repo.List(ctx, actor, ticket.Query{Page: 1, Size: 20})
	require.NoError(t, err)
	require.Equal(t, follow.Version, summary.Open[first.ID])
	for _, item := range list.Items {
		require.Equal(t, item.Version, summary.Open[item.ID])
	}
	userDetail, err := repo.Detail(ctx, actor, first.ID, 0, 20)
	require.NoError(t, err)
	require.Equal(t, follow.Version, userDetail.Item.Version)
	require.Equal(t, answer.Version, userDetail.ReadThrough)
	require.Equal(t, answer.Version, userDetail.Item.AnswerID)
	require.Len(t, userDetail.Messages, 7)
	require.Equal(t, "corrected answer", userDetail.Messages[1].Body)
	require.Equal(t, 1, userDetail.Messages[1].Number)
	visible, err := json.Marshal(userDetail)
	require.NoError(t, err)
	for _, field := range []string{"initial answer", "actor_id", "revision_id", "revisions", "original"} {
		require.NotContains(t, string(visible), field)
	}
	adminDetail, err := repo.Detail(ctx, admin, first.ID, 0, 20)
	require.NoError(t, err)
	require.Equal(t, edited.Version, adminDetail.Item.Version)
	require.Equal(t, "initial answer", adminDetail.Messages[1].Original)
	require.Equal(t, admin.ID, adminDetail.Messages[1].Revisions[0].ActorID)
	_, err = repo.Detail(ctx, outsider, first.ID, 0, 20)
	require.ErrorIs(t, err, ticket.ErrNotFound)
	_, err = repo.Change(ctx, outsider, first.ID, ticket.Command{Action: ticket.Close, RequestID: "foreign", Version: follow.Version})
	require.ErrorIs(t, err, ticket.ErrNotFound)
	second := change(admin, first.ID, ticket.Command{Action: ticket.Reply, Version: edited.Version, Body: "latest", RequestID: "second"})
	receipt, err := repo.Read(ctx, actor.ID, first.ID, answer.Version)
	require.NoError(t, err)
	require.True(t, receipt.Changed)
	require.True(t, receipt.Unread)
	summary, err = repo.Summary(ctx, actor)
	require.NoError(t, err)
	require.Equal(t, map[int64]int64{first.ID: second.Version}, summary.Unread)
	receipt, err = repo.Read(ctx, outsider.ID, first.ID, second.Version)
	require.NoError(t, err)
	require.False(t, receipt.Changed)
	receipt, err = repo.Read(ctx, actor.ID, first.ID, second.Version)
	require.NoError(t, err)
	require.True(t, receipt.Changed)
	require.False(t, receipt.Unread)
	summary, err = repo.Summary(ctx, actor)
	require.NoError(t, err)
	require.Equal(t, map[int64]int64{}, summary.Unread)
	receipt, err = repo.Read(ctx, actor.ID, first.ID, answer.Version)
	require.NoError(t, err)
	require.False(t, receipt.Changed)
	third := change(admin, first.ID, ticket.Command{Action: ticket.Reply, Version: second.Version, RequestID: "new-unread", Body: "new unread"})
	older, err := repo.Detail(ctx, actor, first.ID, second.Version, 20)
	require.NoError(t, err)
	require.True(t, older.Item.Unread)
	require.Zero(t, older.ReadThrough)
	current, err := repo.Detail(ctx, actor, first.ID, 0, 20)
	require.NoError(t, err)
	require.Equal(t, third.Version, current.ReadThrough)
	second = third
	closeCommand := ticket.Command{Action: ticket.Resolve, Version: second.Version, RequestID: "resolve"}
	done := change(actor, first.ID, closeCommand)
	require.Equal(t, ticket.Resolved, done.Status)
	require.True(t, change(actor, first.ID, closeCommand).Replayed)
	archived, err := repo.List(ctx, actor, ticket.Query{Archived: true, Page: 1, Size: 20})
	require.NoError(t, err)
	require.Len(t, archived.Items, 2)
	require.Equal(t, "new unread", archived.Items[0].Preview)
	require.Equal(t, third.Version, archived.Items[0].AnswerID)
	summary, err = repo.Summary(ctx, actor)
	require.NoError(t, err)
	require.Equal(t, map[int64]int64{first.ID: third.Version}, summary.Unread)
	require.Equal(t, map[int64]int64{
		otherTicket.ID: otherTicket.Version, thirdTicket.ID: thirdTicket.Version, fourth.ID: fourth.Version,
	}, summary.Open)
	staffSummary, err := repo.Summary(ctx, admin)
	require.NoError(t, err)
	require.Empty(t, staffSummary.Unread)
	require.Empty(t, staffSummary.Open)
	require.Equal(t, int64(3), staffSummary.Managed)
	archiveDetail, err := repo.Detail(ctx, admin, first.ID, 0, 20)
	require.NoError(t, err)
	require.Zero(t, archiveDetail.Messages[0].RevisionID)
	require.Equal(t, ticket.Resolve, archiveDetail.Messages[0].Action)
	require.Equal(t, ticket.Open, change(actor, first.ID, ticket.Command{Action: ticket.Undo, Version: done.Version, RequestID: "undo"}).Status)
}

func TestTicketImageOwnership(t *testing.T) {
	ctx := context.Background()
	client := testEntClient(t)
	user := mustCreateUser(t, client, &service.User{})
	other := mustCreateUser(t, client, &service.User{})
	actor := ticket.Actor{ID: user.ID}
	repo := NewTicketRepository(integrationDB)
	cmd := ticket.Command{RequestID: "with-image", Title: "Image", Action: ticket.Create}
	require.NoError(t, cmd.Prepare(actor, [][]byte{[]byte("simulated")}))
	cmd.Images = []ticket.Image{{ID: "image-id", MIME: "image/png"}}
	result, err := repo.Create(ctx, actor, cmd)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := integrationDB.ExecContext(ctx, "DELETE FROM support_ticket_messages WHERE ticket_id=$1", result.ID)
		require.NoError(t, err)
		_, err = integrationDB.ExecContext(ctx, "DELETE FROM support_tickets WHERE id=$1", result.ID)
		require.NoError(t, err)
	})
	img, err := repo.Image(ctx, actor, result.ID, result.Version, "image-id")
	require.NoError(t, err)
	require.Equal(t, cmd.Images[0], img)
	_, err = repo.Image(ctx, ticket.Actor{ID: other.ID}, result.ID, result.Version, "image-id")
	require.ErrorIs(t, err, ticket.ErrNotFound)
	_, err = repo.Image(ctx, actor, result.ID, result.Version+1, "image-id")
	require.ErrorIs(t, err, ticket.ErrNotFound)
}
