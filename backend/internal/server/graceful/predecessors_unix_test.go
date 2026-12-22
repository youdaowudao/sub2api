//go:build (linux || darwin || freebsd || netbsd || openbsd) && unit && !red_old

package graceful_test

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func handoffVersion(t *testing.T, addr, version string) *versionPayload {
	t.Helper()
	var result *versionPayload
	require.Eventually(t, func() bool {
		got, err := fetchVersion(addr)
		if err == nil && got.Version == version {
			result = got
			return true
		}
		return false
	}, 5*time.Second, 25*time.Millisecond)
	return result
}

func holdHandoffSocket(t *testing.T, addr, version string) net.Conn {
	t.Helper()
	var selected net.Conn
	require.Eventually(t, func() bool {
		conn, err := net.DialTimeout("tcp", addr, 300*time.Millisecond)
		if err != nil {
			return false
		}
		_ = conn.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
		_, err = io.WriteString(conn, "GET /ws HTTP/1.1\r\nHost: localhost\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n")
		if err == nil {
			reader := bufio.NewReader(conn)
			for {
				line, err := reader.ReadString('\n')
				if err != nil {
					break
				}
				if strings.HasPrefix(line, "ws:") {
					if strings.HasPrefix(line, "ws:"+version+":") {
						selected = conn
						return true
					}
					break
				}
			}
		}
		_ = conn.Close()
		return false
	}, 3*time.Second, 20*time.Millisecond)
	t.Cleanup(func() { _ = selected.Close() })
	return selected
}

func waitForRetiredWorker(t *testing.T, logs *syncLogBuffer, pid int) {
	t.Helper()
	require.Eventually(t, func() bool {
		logs.mu.Lock()
		defer logs.mu.Unlock()
		for _, line := range strings.Split(logs.buf.String(), "\n") {
			if strings.Contains(line, fmt.Sprintf("Retiring worker (pid=%d,", pid)) && strings.Contains(line, "finished draining and exited") {
				return true
			}
		}
		return false
	}, 5*time.Second, 25*time.Millisecond)
}

func TestPredecessorNotificationWaitsForAllGenerations(t *testing.T) {
	dir := t.TempDir()
	binPath, cfgPath := filepath.Join(dir, "sub2api"), filepath.Join(dir, "mode.json")
	addr := freeTCPAddr(t)
	copyTestBinary(t, binPath)
	config := helperModeConfig{Version: "1.0.0", Address: addr}
	writeHelperConfig(t, cfgPath, config)
	supervisor, _, logs := startHelperSupervisorFull(t, binPath, cfgPath)
	first := handoffVersion(t, addr, config.Version)
	require.False(t, first.AwaitingPredecessors)
	require.False(t, first.PredecessorsExited)
	firstSocket := holdHandoffSocket(t, addr, config.Version)
	config.Version = "2.0.0"
	writeHelperConfig(t, cfgPath, config)
	require.NoError(t, supervisor.Process.Signal(syscall.SIGUSR2))
	second := handoffVersion(t, addr, config.Version)
	waitSupervisorWorkerReady(t, logs, second.PID)
	require.True(t, second.AwaitingPredecessors)
	require.False(t, second.PredecessorsExited)
	secondSocket := holdHandoffSocket(t, addr, config.Version)

	// The official supervisor coalesces reload signals received within 250ms.
	time.Sleep(300 * time.Millisecond)
	config.Version = "3.0.0"
	writeHelperConfig(t, cfgPath, config)
	require.NoError(t, supervisor.Process.Signal(syscall.SIGUSR2))
	third := handoffVersion(t, addr, config.Version)
	require.True(t, third.AwaitingPredecessors)
	require.False(t, third.PredecessorsExited)
	require.NoError(t, firstSocket.Close())
	waitForRetiredWorker(t, logs, first.PID)
	// A second retiring generation is still serving an old WebSocket.
	require.Never(t, func() bool {
		got, err := fetchVersion(addr)
		return err == nil && got.PredecessorsExited
	}, 250*time.Millisecond, 25*time.Millisecond)
	// Abrupt death must be recognized by the same supervisor exit path.
	process, err := os.FindProcess(second.PID)
	require.NoError(t, err)
	require.NoError(t, process.Kill())
	_ = secondSocket.Close()
	require.Eventually(t, func() bool {
		got, err := fetchVersion(addr)
		return err == nil && got.PID == third.PID && got.PredecessorsExited
	}, 5*time.Second, 25*time.Millisecond)
}

func TestPredecessorNotificationWhenOldWorkerExitsBeforeReadiness(t *testing.T) {
	dir := t.TempDir()
	binPath, cfgPath := filepath.Join(dir, "sub2api"), filepath.Join(dir, "mode.json")
	addr := freeTCPAddr(t)
	copyTestBinary(t, binPath)
	config := helperModeConfig{Version: "1.0.0", Address: addr}
	writeHelperConfig(t, cfgPath, config)
	supervisor, _, logs := startHelperSupervisorFull(t, binPath, cfgPath)
	first := handoffVersion(t, addr, config.Version)

	config.Version = "2.0.0"
	config.ReadyDelayMs = 1000
	writeHelperConfig(t, cfgPath, config)
	require.NoError(t, supervisor.Process.Signal(syscall.SIGUSR2))
	require.Eventually(t, func() bool {
		logs.mu.Lock()
		defer logs.mu.Unlock()
		return strings.Contains(logs.buf.String(), "Spawned replacement green worker")
	}, 5*time.Second, 10*time.Millisecond)
	process, err := os.FindProcess(first.PID)
	require.NoError(t, err)
	require.NoError(t, process.Kill())
	require.Eventually(t, func() bool {
		got, err := fetchVersion(addr)
		return err == nil && got.Version == config.Version && got.AwaitingPredecessors && got.PredecessorsExited
	}, 5*time.Second, 25*time.Millisecond)
}

func TestPredecessorNotificationSurvivesFailedReplacement(t *testing.T) {
	for _, hang := range []bool{false, true} {
		t.Run(fmt.Sprintf("hang=%t", hang), func(t *testing.T) {
			dir := t.TempDir()
			binPath, cfgPath := filepath.Join(dir, "sub2api"), filepath.Join(dir, "mode.json")
			addr := freeTCPAddr(t)
			copyTestBinary(t, binPath)
			config := helperModeConfig{Version: "1.0.0", Address: addr, ReadyTimeoutMs: 3000}
			writeHelperConfig(t, cfgPath, config)
			supervisor, _, logs := startHelperSupervisorFull(t, binPath, cfgPath)
			first := handoffVersion(t, addr, config.Version)
			firstSocket := holdHandoffSocket(t, addr, config.Version)
			config.Version = "2.0.0"
			writeHelperConfig(t, cfgPath, config)
			require.NoError(t, supervisor.Process.Signal(syscall.SIGUSR2))
			second := handoffVersion(t, addr, config.Version)
			waitSupervisorWorkerReady(t, logs, second.PID)
			require.False(t, second.PredecessorsExited)

			time.Sleep(300 * time.Millisecond)
			config.Version = "3.0.0"
			config.CrashBeforeReady, config.HangBeforeReady = !hang, hang
			writeHelperConfig(t, cfgPath, config)
			require.NoError(t, supervisor.Process.Signal(syscall.SIGUSR2))
			require.Eventually(t, func() bool {
				logs.mu.Lock()
				defer logs.mu.Unlock()
				if hang {
					return strings.Contains(logs.buf.String(), "did not report READY")
				}
				return strings.Contains(logs.buf.String(), "exited before READY")
			}, 5*time.Second, 25*time.Millisecond)
			stillActive := handoffVersion(t, addr, "2.0.0")
			require.Equal(t, second.PID, stillActive.PID)
			require.False(t, stillActive.PredecessorsExited)
			require.NoError(t, firstSocket.Close())
			waitForRetiredWorker(t, logs, first.PID)
			require.Eventually(t, func() bool {
				got, err := fetchVersion(addr)
				return err == nil && got.PID == second.PID && got.PredecessorsExited
			}, 5*time.Second, 25*time.Millisecond)
		})
	}
}
