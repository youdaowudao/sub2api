package sysutil

import (
	"os"
	"runtime"
)

// PredecessorNoticeEnv declares that the resident supervisor can notify a
// replacement worker once every previous worker has exited.
const PredecessorNoticeEnv = "SUB2API_PREDECESSOR_NOTICE"

func AwaitsPredecessors() bool {
	switch runtime.GOOS {
	case "linux", "darwin", "freebsd", "netbsd", "openbsd":
	default:
		return false
	}
	return os.Getenv("SUB2API_WORKER") == "1" &&
		os.Getenv("SUB2API_SKIP_STARTUP_SLOT_CLEANUP") == "1" &&
		os.Getenv(PredecessorNoticeEnv) == "1"
}
