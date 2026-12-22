package sysutil

import (
	"runtime"
	"slices"
	"testing"
)

func TestAwaitsPredecessorsRequiresBothHandshakeFlags(t *testing.T) {
	switch runtime.GOOS {
	case "linux", "darwin", "freebsd", "netbsd", "openbsd":
	default:
		t.Skip("supervised workers require Unix")
	}
	t.Setenv("SUB2API_WORKER", "1")
	t.Setenv("SUB2API_SKIP_STARTUP_SLOT_CLEANUP", "")
	t.Setenv(PredecessorNoticeEnv, "1")
	if AwaitsPredecessors() {
		t.Fatal("cold supervised worker must not wait")
	}
	t.Setenv("SUB2API_SKIP_STARTUP_SLOT_CLEANUP", "1")
	t.Setenv(PredecessorNoticeEnv, "")
	if AwaitsPredecessors() {
		t.Fatal("old supervisor cannot send the notice")
	}
	t.Setenv(PredecessorNoticeEnv, "1")
	if !AwaitsPredecessors() {
		t.Fatal("replacement with a compatible supervisor must wait")
	}
	if slices.Contains(CleanSupervisorEnv([]string{PredecessorNoticeEnv + "=1", "A=1"}), PredecessorNoticeEnv+"=1") {
		t.Fatal("standalone child must not inherit the capability")
	}
}
