//go:build integration && !red_old

package repository

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/Wei-Shaw/sub2api/internal/config"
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
	receipt, err := repo.Read(ctx, actor, first.ID, answer.Version)
	require.NoError(t, err)
	require.True(t, receipt.Changed)
	require.True(t, receipt.Unread)
	summary, err = repo.Summary(ctx, actor)
	require.NoError(t, err)
	require.Equal(t, map[int64]int64{first.ID: second.Version}, summary.Unread)
	receipt, err = repo.Read(ctx, outsider, first.ID, second.Version)
	require.NoError(t, err)
	require.False(t, receipt.Changed)
	receipt, err = repo.Read(ctx, actor, first.ID, second.Version)
	require.NoError(t, err)
	require.True(t, receipt.Changed)
	require.False(t, receipt.Unread)
	summary, err = repo.Summary(ctx, actor)
	require.NoError(t, err)
	require.Equal(t, map[int64]int64{}, summary.Unread)
	receipt, err = repo.Read(ctx, actor, first.ID, answer.Version)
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
	summary, err = repo.Summary(ctx, actor)
	require.NoError(t, err)
	require.Equal(t, third.Version, summary.Unread[first.ID])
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

func TestPartnerTicketQueue(t *testing.T) {
	ctx := context.Background()
	client := testEntClient(t)
	settings := NewSettingRepository(client)
	key := service.SettingKeyPartnerPolicy
	old, err := settings.Get(ctx, key)
	if err != nil {
		require.ErrorIs(t, err, service.ErrSettingNotFound)
	}
	t.Cleanup(func() {
		if old != nil {
			require.NoError(t, settings.Set(ctx, key, old.Value))
			return
		}
		_, err := integrationDB.ExecContext(ctx, "DELETE FROM settings WHERE key=$1", key)
		require.NoError(t, err)
	})
	require.NoError(t, settings.Set(ctx, key, `{"enabled":true}`))
	sites := NewPartnerRepository(client, &config.Config{})
	owner := mustCreateUser(t, client, &service.User{})
	site, err := sites.CreateSite(ctx, owner.ID, "test", map[string]string{})
	require.NoError(t, err)
	exec := func(query string, args ...any) {
		t.Helper()
		_, err := integrationDB.ExecContext(ctx, query, args...)
		require.NoError(t, err)
	}
	t.Cleanup(func() {
		exec("DELETE FROM partner_group_prices WHERE site_id=$1", site.ID)
		for _, table := range []string{"partner_events", "partner_domains"} {
			exec("DELETE FROM "+table+" WHERE site_id=$1", site.ID)
		}
		exec("DELETE FROM partner_sites WHERE id=$1", site.ID)
	})

	host, err := sites.FindSiteByHost(ctx, site.Host)
	require.NoError(t, err)
	scoped := service.WithPartnerHost(ctx, host)

	customer := mustCreateUser(t, client, &service.User{})
	exec("UPDATE users SET partner_site_id=$1 WHERE id=$2", site.ID, customer.ID)
	t.Cleanup(func() {
		exec("DELETE FROM support_ticket_messages WHERE ticket_id IN (SELECT id FROM support_tickets WHERE user_id=$1)", customer.ID)
		exec("DELETE FROM support_tickets WHERE user_id=$1", customer.ID)
		exec("UPDATE users SET partner_site_id=NULL WHERE id=$1", customer.ID)
	})
	other := mustCreateUser(t, client, &service.User{})
	app := NewTicketRepository(integrationDB)
	profiles := NewUserRepository(client, integrationDB)
	me := ticket.Actor{ID: customer.ID, SiteID: site.ID}
	manager := ticket.Actor{ID: owner.ID, Owner: true}
	foreign := ticket.Actor{ID: other.ID, Owner: true}
	admin := ticket.Actor{ID: other.ID, Admin: true}
	activity := func(active bool) {
		t.Helper()
		u, err := profiles.GetByID(service.WithTicketProfile(scoped), customer.ID)
		require.NoError(t, err)
		require.Equal(t, active, u.HasOpenTickets)
		u, err = profiles.GetByID(service.WithTicketProfile(ctx), owner.ID)
		require.NoError(t, err)
		if active {
			require.Equal(t, site.ID, u.TicketOwnerSiteID)
		} else {
			require.Zero(t, u.TicketOwnerSiteID)
		}
	}
	activity(false)
	cmd := ticket.Command{Action: ticket.Create, RequestID: "site-photo", Title: "Partner question", Body: "check"}
	require.NoError(t, cmd.Prepare(me, [][]byte{[]byte("synthetic")}))
	cmd.Images = []ticket.Image{{ID: "picture", MIME: "image/png"}}
	created, err := app.Create(scoped, me, cmd)
	require.NoError(t, err)
	activity(true)
	again, err := app.Create(scoped, me, cmd)
	require.NoError(t, err)
	require.True(t, again.Replayed)
	require.Equal(t, created.ID, again.ID)
	for _, who := range []ticket.Actor{manager, admin, me} {
		item, err := app.Detail(ctx, who, created.ID, 0, 20)
		require.NoError(t, err)
		require.Equal(t, site.ID, item.Item.SiteID)
		img, err := app.Image(ctx, who, created.ID, created.Version, "picture")
		require.NoError(t, err)
		require.Equal(t, cmd.Images[0], img)
	}
	reply := ticket.Command{Action: ticket.Reply, RequestID: "site-answer", Version: created.Version, Body: "Answered"}
	require.NoError(t, reply.Prepare(manager, nil))
	for _, who := range []ticket.Actor{foreign, {ID: customer.ID}, {ID: customer.ID, SiteID: site.ID + 1}, {ID: owner.ID}} {
		_, err := app.Detail(ctx, who, created.ID, 0, 20)
		require.ErrorIs(t, err, ticket.ErrNotFound)
		_, err = app.Image(ctx, who, created.ID, created.Version, "picture")
		require.ErrorIs(t, err, ticket.ErrNotFound)
		_, err = app.Change(ctx, who, created.ID, reply)
		require.ErrorIs(t, err, ticket.ErrNotFound)
		page, err := app.List(ctx, who, ticket.Query{Page: 1, Size: 20, SiteID: site.ID})
		require.NoError(t, err)
		require.Empty(t, page.Items)
	}
	ownerList, err := app.List(ctx, manager, ticket.Query{Page: 1, Size: 20})
	require.NoError(t, err)
	require.Len(t, ownerList.Items, 1)
	require.Equal(t, created.ID, ownerList.Items[0].ID)
	answer, err := app.Change(ctx, manager, created.ID, reply)
	require.NoError(t, err)
	require.NotNil(t, answer.PartnerOpen)
	require.EqualValues(t, 1, *answer.PartnerOpen)
	require.True(t, answer.Event.Staff)
	activity(true)
	q, err := app.Summary(ctx, ticket.Actor{ID: owner.ID, IncludeOwned: true})
	require.NoError(t, err)
	require.EqualValues(t, 1, q.PartnerOpen)
	require.Empty(t, q.Unread)
	require.Empty(t, q.Open)
	mine, err := app.Summary(ctx, me)
	require.NoError(t, err)
	require.Equal(t, answer.Version, mine.Unread[created.ID])
	rev := ticket.Command{Action: ticket.Edit, TargetID: answer.Version, RevisionID: answer.Version, Version: answer.Version, RequestID: "correct", Body: "Updated"}
	require.Error(t, rev.Prepare(manager, nil))
	require.NoError(t, rev.Prepare(admin, nil))
	corrected, err := app.Change(ctx, admin, created.ID, rev)
	require.NoError(t, err)
	for _, who := range []ticket.Actor{manager, me} {
		thread, err := app.Detail(ctx, who, created.ID, 0, 20)
		require.NoError(t, err)
		require.Equal(t, rev.Body, thread.Messages[0].Body)
		if who.Owner {
			require.Zero(t, thread.Messages[0].RevisionID)
			require.NotEmpty(t, thread.Messages[0].Revisions)
		} else {
			require.Empty(t, thread.Messages[0].Revisions)
			require.Zero(t, thread.Messages[0].ActorID)
		}
	}
	receipt, err := app.Read(ctx, ticket.Actor{ID: customer.ID}, created.ID, answer.Version)
	require.NoError(t, err)
	require.False(t, receipt.Changed)
	receipt, err = app.Read(scoped, me, created.ID, answer.Version)
	require.NoError(t, err)
	require.True(t, receipt.Changed)
	done := ticket.Command{Action: ticket.Close, Version: corrected.Version, RequestID: "owner-close"}
	require.NoError(t, done.Prepare(manager, nil))
	cmd.RequestID = "another-customer-question"
	cmd.Images = nil
	require.NoError(t, cmd.Prepare(me, nil))
	fresh, err := app.Create(scoped, me, cmd)
	require.NoError(t, err)
	require.NotZero(t, fresh.ID)
	require.NotEqual(t, created.ID, fresh.ID)
	closed, err := app.Change(ctx, manager, created.ID, done)
	require.NoError(t, err)
	require.NotNil(t, closed.PartnerOpen)
	require.EqualValues(t, 1, *closed.PartnerOpen)
	activity(true)
	done.Version = fresh.Version
	done.RequestID = "last-close"
	require.NoError(t, done.Prepare(manager, nil))
	closed, err = app.Change(ctx, manager, fresh.ID, done)
	require.NoError(t, err)
	require.NotNil(t, closed.PartnerOpen)
	require.Zero(t, *closed.PartnerOpen)
	activity(false)
	// The first HTTP response was lost after commit. Retrying on the archive
	// page must bring the owner queue back without another list/summary read.
	resume := ticket.Command{Action: ticket.Reopen, Version: closed.Version, RequestID: "resume"}
	require.NoError(t, resume.Prepare(manager, nil))
	_, err = app.Change(ctx, manager, fresh.ID, resume)
	require.NoError(t, err)
	retry, err := app.Change(ctx, manager, fresh.ID, resume)
	require.NoError(t, err)
	require.True(t, retry.Replayed)
	require.NotNil(t, retry.PartnerOpen)
	require.EqualValues(t, 1, *retry.PartnerOpen)
	activity(true)
}
