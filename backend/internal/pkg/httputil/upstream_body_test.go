//go:build !red_old

package httputil

import (
	"context"
	"io"
	"net/http"
	"testing"
)

func TestUpstreamBodyRetainsBudgetUntilEveryReaderCloses(t *testing.T) {
	budget := NewBodyMemoryBudget(1024)
	ctx, finishRequest := WithRequestBodyMemoryBudget(context.Background(), budget)
	scope, release := WithRequestBodyMemoryScope(ctx)
	if err := ReserveRequestBodyMemory(scope, 256); err != nil {
		t.Fatal(err)
	}
	owner := NewUpstreamBody([]byte("compressed"), release)
	first, err := owner.Open()
	if err != nil {
		t.Fatal(err)
	}
	replay, err := owner.Open()
	if err != nil {
		t.Fatal(err)
	}
	owner.Finish()
	owner.Finish()
	finishRequest()
	if _, err := owner.Open(); err == nil {
		t.Fatal("finished factory reopened")
	}
	if got := budget.Snapshot().Used; got != 256 {
		t.Fatalf("delayed transport readers lost budget: %d", got)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(replay)
	if err != nil || string(got) != "compressed" {
		t.Fatalf("replay data=%q, error=%v", got, err)
	}
	if got := budget.Snapshot().Used; got != 256 {
		t.Fatalf("first close released live replay: %d", got)
	}
	if err := replay.Close(); err != nil {
		t.Fatal(err)
	}
	firstReader, firstOK := first.(*upstreamBodyReader)
	replayReader, replayOK := replay.(*upstreamBodyReader)
	if !firstOK || !replayOK {
		t.Fatal("factory returned an unexpected reader type")
	}
	if owner.data != nil || firstReader.reader != nil || replayReader.reader != nil {
		t.Fatal("closed factory or readers retained backing memory")
	}
	if got := budget.Snapshot().Used; got != 0 {
		t.Fatalf("last close leaked reservation: %d", got)
	}
}

func TestUpstreamBodyOwnedRequestPreflightAndPatch(t *testing.T) {
	b := NewBodyMemoryBudget(1024)
	ctx, release := WithRequestBodyMemoryBudget(context.Background(), b)
	defer release()
	data := []byte("uncompressed")
	token, err := ReserveRequestBodyMemoryOwner(ctx, int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	factory := NewUpstreamBody(data, token.Drop)
	req := &http.Request{}
	patched := append([]byte(nil), data...)
	SetReplayableRequestBody(req, patched)
	original := req.Body
	factory.AttachIfOriginal(req)
	if req.Body != original {
		t.Fatal("policy patch was replaced by stale tool bytes")
	}
	SetReplayableRequestBody(req, data)
	factory.AttachIfOriginal(req)
	borrowed, err := req.GetBody()
	if err != nil {
		t.Fatal(err)
	}
	direct, ok := borrowed.(interface{ Bytes() []byte })
	if !ok || &direct.Bytes()[0] != &data[0] {
		t.Fatal("compression lost its zero-copy input")
	}
	if err := borrowed.Close(); err != nil {
		t.Fatal(err)
	}
	if direct.Bytes() != nil {
		t.Fatal("closed reader still exposes owned data")
	}
	CloseUnsentUpstreamBody(req)
	factory.Finish()
	if b.Snapshot().Used != 0 {
		t.Fatal("local rejection left a live reservation")
	}
}
