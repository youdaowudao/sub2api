package ticket

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestTicketState(t *testing.T) {
	user, admin := Actor{ID: 1}, Actor{ID: 2, Admin: true}
	var s State
	s.Apply(1, Create, Open, false)
	if !s.Result(1, false).Pending || s.Result(1, false).Answered {
		t.Fatal("new request must occupy a slot")
	}
	s.Apply(2, Reply, Open, true)
	s.Apply(3, Reply, Open, false)
	if got := s.Result(1, false); !got.Pending || !got.Answered {
		t.Fatalf("follow-up must be pending without reclaiming the slot: %+v", got)
	}
	s.Apply(4, Edit, Open, true)
	if s.Result(1, false).Version != 3 || s.Result(1, true).Version != 4 || s.LastAnswer != 2 {
		t.Fatal("the customer's message and read position changed during edit")
	}
	if _, err := s.Next(admin, Command{Action: Close, Version: 3}); !errors.Is(err, ErrChanged) {
		t.Fatalf("stale admin close: %v", err)
	}
	if status, err := s.Next(user, Command{Action: Resolve, Version: 3}); err != nil || status != Resolved {
		t.Fatalf("customer resolution: %v %s", err, status)
	}
	s.Apply(5, Resolve, Resolved, false)
	if _, err := s.Next(user, Command{Action: Reply}); !errors.Is(err, ErrClosed) {
		t.Fatalf("reply to closed ticket: %v", err)
	}
	if s.NeedsSlot(Open) || !(State{Status: Closed}).NeedsSlot(Open) {
		t.Fatal("only an unanswered ticket must reacquire a slot")
	}
}

func TestTicketStaleReplyCannotAdvanceCloseVersion(t *testing.T) {
	staff := Actor{ID: 2, Admin: true}
	s := State{Status: Open, LastEvent: 12, VisibleEvent: 12, LastMessage: 12, LastAnswer: 12}
	s.Apply(13, Reply, Open, false)
	if _, err := s.Next(staff, Command{Action: Reply, Version: 12}); !errors.Is(err, ErrChanged) {
		t.Fatalf("stale reply could advance the closing version over a new message: %v", err)
	}
	if _, err := s.Next(staff, Command{Action: Edit, Version: 12, TargetID: 12}); !errors.Is(err, ErrChanged) {
		t.Fatalf("stale edit could advance the closing version over a new message: %v", err)
	}
	if _, err := s.Next(staff, Command{Action: Reply, Version: 13}); err != nil {
		t.Fatal(err)
	}
}

func TestTicketCommand(t *testing.T) {
	user := Actor{ID: 42}
	admin := Actor{ID: 43, Admin: true}
	for _, c := range []Command{
		{Action: Edit, TargetID: 1, Version: 1, Body: "edit", RequestID: "a"},
		{Action: ReplyClose, Body: "answer", Version: 1, RequestID: "b"},
		{Action: Create, Title: "help", OrderID: 12, ErrorID: 23, Body: "details", RequestID: "c"},
	} {
		if err := c.Prepare(user, nil); !errors.Is(err, ErrInvalid) {
			t.Fatal("unexpected command accepted", c.Action)
		}
	}
	c := Command{Action: Resolve, Version: 7, RequestID: "a"}
	if !errors.Is(c.Prepare(admin, nil), ErrInvalid) {
		t.Fatal("staff cannot resolve on behalf of the customer")
	}
	c = Command{Action: Reply, RequestID: "reply", Version: 12}
	if err := c.Prepare(user, [][]byte{[]byte("screenshot")}); err != nil {
		t.Fatal(err)
	}
	other := c
	other.Images = []Image{{ID: "new-filename"}}
	if err := other.Prepare(user, [][]byte{[]byte("screenshot")}); err != nil || other.Hash != c.Hash {
		t.Fatal("same upload should be idempotent")
	}
	if err := other.Prepare(user, [][]byte{[]byte("changed")}); err != nil || other.Hash == c.Hash {
		t.Fatal("changed upload should have a different hash")
	}
}

func TestTicketFileRetention(t *testing.T) {
	var imageBytes bytes.Buffer
	if err := png.Encode(&imageBytes, image.NewRGBA(image.Rect(0, 0, 3, 3))); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	files := NewFiles(dir)
	start := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	ctx := context.Background()
	if _, err := files.schedule(ctx, start); err != nil {
		t.Fatal(err)
	}
	save := func(at time.Time) Image {
		stored, err := files.Save([][]byte{imageBytes.Bytes()}, at)
		if err != nil {
			t.Fatal(err)
		}
		return stored[0]
	}
	old := save(start)
	fresh := save(start.Add(time.Second))
	if _, err := files.Save([][]byte{imageBytes.Bytes(), []byte("plain text")}, start); !errors.Is(err, ErrImage) {
		t.Fatal("invalid image accepted")
	}
	day := filepath.Join(dir, start.Format(time.DateOnly))
	entries, err := os.ReadDir(day)
	if err != nil || len(entries) != 2 {
		t.Fatal("partial upload left extra files", err)
	}
	other := filepath.Join(day, "unrelated")
	if err := os.WriteFile(other, []byte("other"), 0600); err != nil {
		t.Fatal(err)
	}
	due := start.Add(retention)
	if d, err := NewFiles(dir).schedule(ctx, due.Add(-time.Second)); err != nil || d != time.Second {
		t.Fatalf("restart reset cleanup schedule: %v %v", d, err)
	}
	if _, err := files.schedule(ctx, due); err != nil {
		t.Fatal(err)
	}
	if _, err := files.Open(old.ID, due); !errors.Is(err, ErrExpired) {
		t.Fatalf("exactly 15 days: %v", err)
	}
	file, err := files.Open(fresh.ID, due)
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(other); err != nil {
		t.Fatal("cleanup touched unrelated files", err)
	}
	if _, err := files.Open("../unrelated", due); !errors.Is(err, ErrMissing) {
		t.Fatal("unsafe path accepted")
	}
	if _, err := files.schedule(ctx, due.Add(retention)); err != nil {
		t.Fatal(err)
	}
	if _, err := files.Open(fresh.ID, due.Add(retention)); !errors.Is(err, ErrExpired) {
		t.Fatal("next sweep did not clear the remaining image")
	}
}

func TestTicketOwnerCanAnswerButOnlyMainAdminCanEdit(t *testing.T) {
	owner := Actor{ID: 9, Owner: true}
	cmd := Command{Action: ReplyClose, Version: 12, RequestID: "help-site", Body: "Done"}
	if err := cmd.Prepare(owner, nil); err != nil {
		t.Fatal(err)
	}
	state := State{Status: Open, VisibleEvent: 9, LastEvent: 12}
	if next, err := state.Next(owner, cmd); err != nil || next != Closed {
		t.Fatalf("owner response: status=%s err=%v", next, err)
	}
	correction := Command{Action: Edit, Version: 12, RevisionID: 9, TargetID: 9, RequestID: "correct", Body: "corrected"}
	if err := correction.Prepare(owner, nil); !errors.Is(err, ErrInvalid) {
		t.Fatalf("site owner edit: %v", err)
	}
	if err := correction.Prepare(Actor{ID: 12, Admin: true}, nil); err != nil {
		t.Fatal(err)
	}
}
