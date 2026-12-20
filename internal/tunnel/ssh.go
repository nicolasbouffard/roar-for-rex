// Package tunnel reaches a remote Rex server's control socket through an SSH connection that this machine opens.
//
// The connection only ever goes from this machine to the remote one, as the rex CLI's own does: the remote
// machine gets no way back in.
package tunnel

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/nicolasbouffard/rex-mic-bridge/internal/tailbuf"
)

const (
	// Where a Rex server listens on macOS, relative to the account's home directory.
	rexSocketInHome = "Library/Application Support/rex/server.sock"
	readyTimeout    = 20 * time.Second
	readyPoll       = 50 * time.Millisecond
	stopGrace       = 2 * time.Second
)

// SSH opens one tunnel per Open call, and closes it on Close.
type SSH struct {
	// Host is an ssh destination: a Host alias, or user@host.
	Host string
	// RemoteSocket is the Rex server's socket on Host; empty means the default place under the remote home.
	RemoteSocket string

	cancel context.CancelFunc
	dir    string
	exited chan struct{}
	stderr *tailbuf.Buffer
}

// Open starts `ssh -N -L` and returns the local socket that leads to the remote Rex server.
func (s *SSH) Open(ctx context.Context) (socketPath string, err error) {
	if s.RemoteSocket == "" {
		// Kept for the next Open: looking it up costs a whole SSH connection.
		s.RemoteSocket, err = remoteSocketPath(ctx, s.Host)
		if err != nil {
			return
		}
	}
	// A Unix socket path is limited to 104 bytes on macOS, so the directory is kept short.
	s.dir, err = os.MkdirTemp("", "rmb")
	if err != nil {
		return
	}
	socketPath = filepath.Join(s.dir, "rex.sock")
	var runCtx context.Context
	runCtx, s.cancel = context.WithCancel(context.WithoutCancel(ctx))
	cmd := exec.CommandContext(runCtx, "ssh",
		"-N", "-T",
		"-o", "BatchMode=yes",
		"-o", "ExitOnForwardFailure=yes",
		"-o", "StreamLocalBindUnlink=yes",
		"-o", "StreamLocalBindMask=0177",
		"-o", "ServerAliveInterval=15",
		"-o", "ServerAliveCountMax=3",
		"-o", "ControlMaster=no",
		"-o", "ControlPath=none",
		"-o", "ForwardAgent=no",
		"-o", "ForwardX11=no",
		"-L", socketPath+":"+s.RemoteSocket,
		"--", s.Host,
	)
	cmd.Cancel = func() (err error) {
		err = cmd.Process.Signal(syscall.SIGTERM)
		return
	}
	cmd.WaitDelay = stopGrace
	s.stderr = &tailbuf.Buffer{}
	cmd.Stderr = s.stderr
	err = cmd.Start()
	if err != nil {
		err = fmt.Errorf("start ssh: %w", err)
		s.cleanup(ctx)
		return
	}
	s.exited = make(chan struct{})
	go func() {
		waitErr := cmd.Wait()
		slog.DebugContext(ctx, "SSH tunnel ended", "stderr", s.stderr.String(), "err", waitErr)
		close(s.exited)
	}()
	err = s.waitReady(ctx, socketPath)
	if err != nil {
		closeErr := s.Close(ctx)
		if closeErr != nil {
			slog.DebugContext(ctx, "Close tunnel that never became ready", "err", closeErr)
		}
	}
	return
}

func (s *SSH) Close(ctx context.Context) (err error) {
	if s.cancel != nil {
		s.cancel()
	}
	if s.exited != nil {
		<-s.exited
	}
	s.cleanup(ctx)
	return
}

func remoteSocketPath(ctx context.Context, host string) (path string, err error) {
	// printenv prints the same thing whatever the remote login shell is, unlike echo $HOME.
	cmd := exec.CommandContext(ctx, "ssh", "-o", "BatchMode=yes", "-o", "ConnectTimeout=10", "--", host, "printenv", "HOME")
	stderr := &tailbuf.Buffer{}
	cmd.Stderr = stderr
	var out []byte
	out, err = cmd.Output()
	if err != nil {
		err = fmt.Errorf("ssh %s printenv HOME: %w: %s", host, err, stderr.String())
		return
	}
	home := strings.TrimSpace(string(out))
	if !strings.HasPrefix(home, "/") {
		err = fmt.Errorf("ssh %s printenv HOME gave %q, not an absolute path", host, home)
		return
	}
	path = home + "/" + rexSocketInHome
	return
}

func (s *SSH) waitReady(ctx context.Context, socketPath string) (err error) {
	deadline := time.NewTimer(readyTimeout)
	defer deadline.Stop()
	tick := time.NewTicker(readyPoll)
	defer tick.Stop()
	for {
		var info os.FileInfo
		info, err = os.Stat(socketPath)
		if err == nil && info.Mode()&os.ModeSocket != 0 {
			return
		}
		select {
		case <-ctx.Done():
			err = ctx.Err()
			return
		case <-s.exited:
			err = fmt.Errorf("ssh %s exited: %s", s.Host, s.stderr.String())
			return
		case <-deadline.C:
			err = fmt.Errorf("ssh %s did not open the tunnel within %s", s.Host, readyTimeout)
			return
		case <-tick.C:
		}
	}
}

func (s *SSH) cleanup(ctx context.Context) {
	if s.dir == "" {
		return
	}
	err := os.RemoveAll(s.dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		slog.WarnContext(ctx, "Couldn't remove tunnel directory", "dir", s.dir, "err", err)
	}
	s.dir = ""
}
