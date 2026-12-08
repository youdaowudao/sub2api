//go:build !red_old

package httputil

import (
	"context"
	"io"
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
