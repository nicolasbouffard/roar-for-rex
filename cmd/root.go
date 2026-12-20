// Package cmd is rex-mic-bridge's command line.
package cmd

import (
	"context"
	"log/slog"
	"os"
	"runtime"
	"time"

	"github.com/spf13/cobra"

	"github.com/nicolasbouffard/rex-mic-bridge/internal/appio"
	"github.com/nicolasbouffard/rex-mic-bridge/internal/bridge"
	"github.com/nicolasbouffard/rex-mic-bridge/internal/recorder"
	"github.com/nicolasbouffard/rex-mic-bridge/internal/rexapi"
	"github.com/nicolasbouffard/rex-mic-bridge/internal/tunnel"
)

// Claude Code's longest dictation.
const defaultMaxDuration = 10 * time.Minute

type options struct {
	session      string
	remoteSocket string
	maxDuration  time.Duration
	rec          string
	verbose      bool
	app          bool
}

// Version is set at build time with -ldflags "-X github.com/nicolasbouffard/rex-mic-bridge/cmd.Version=...".
var Version = "dev"

func Execute(ctx context.Context) (err error) {
	err = newRootCommand(ctx).ExecuteContext(ctx)
	return
}

func newRootCommand(ctx context.Context) (root *cobra.Command) {
	var opts options
	root = &cobra.Command{
		Use:   "rex-mic-bridge HOST",
		Short: "Lend this Mac's microphone to Rex Microphone on a remote Mac, only while a program there records",
		Long: `rex-mic-bridge streams this Mac's microphone into Rex Microphone, the virtual microphone that Rex installs
on a remote Mac, so that programs there, such as Claude Code's /voice, can record you.

HOST is the ssh destination of the remote Mac (a Host alias or user@host). rex-mic-bridge opens an SSH
connection from this Mac to HOST to reach its Rex server, like the rex CLI does. HOST never connects back.

The microphone stays off until a program on HOST records from Rex Microphone, and turns off again when it
stops, or after --max-duration.`,
		Args:          cobra.ExactArgs(1),
		SilenceUsage:  true,
		SilenceErrors: true,
		Version:       Version,
		RunE: func(cmd *cobra.Command, args []string) (err error) {
			err = run(cmd.Context(), opts, args[0])
			return
		},
	}
	flags := root.Flags()
	flags.StringVar(&opts.session, "session", "", "Rex session that holds the microphone block, as a label or ID (default: the server's default session)")
	flags.StringVar(&opts.remoteSocket, "remote-socket", "", "the Rex server's socket on HOST (default: ~/Library/Application Support/rex/server.sock there)")
	flags.DurationVar(&opts.maxDuration, "max-duration", defaultMaxDuration, "longest recording; 0 means no limit")
	flags.StringVar(&opts.rec, "rec", "rec", "SoX's rec executable")
	flags.BoolVarP(&opts.verbose, "verbose", "v", false, "log every step")
	flags.BoolVar(&opts.app, "app", false, "run as the macOS app's helper: audio on standard input, state as JSON lines on standard output")
	flags.Lookup("app").Hidden = true
	return
}

func run(ctx context.Context, opts options, host string) (err error) {
	level := slog.LevelInfo
	if opts.verbose {
		level = slog.LevelDebug
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{
		Level: level,
	})))
	bridgeOpts := bridge.Options{
		Endpoint: &tunnel.SSH{
			Host:         host,
			RemoteSocket: opts.remoteSocket,
		},
		Recorder: &recorder.Sox{
			Path: opts.rec,
		},
		Session:     opts.session,
		MaxDuration: opts.maxDuration,
		Client: rexapi.ClientInfo{
			Kind:     "cli",
			Platform: runtime.GOOS,
			Name:     "rex-mic-bridge",
			Version:  Version,
		},
	}
	if opts.app {
		stdin := appio.NewStdinRecorder(ctx, os.Stdin)
		bridgeOpts.Recorder = stdin
		bridgeOpts.OnState = appio.NewReporter(ctx, os.Stdout).Report
		bridgeOpts.Client.Kind = "app"
		// The app closes standard input when it quits, or dies: the helper must not outlive it.
		var cancel context.CancelFunc
		ctx, cancel = context.WithCancel(ctx)
		defer cancel()
		go func() {
			<-stdin.Done
			cancel()
		}()
	}
	slog.InfoContext(ctx, "Start, Ctrl+C stops", "host", host)
	err = bridge.Run(ctx, bridgeOpts)
	slog.InfoContext(ctx, "Stopped")
	return
}
