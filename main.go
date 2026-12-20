// rex-mic-bridge lends this Mac's microphone to Rex Microphone on a remote Mac. See cmd.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/nicolasbouffard/rex-mic-bridge/cmd"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := cmd.Execute(ctx)
	stop()
	if err != nil {
		fmt.Fprintf(os.Stderr, "rex-mic-bridge: %v\n", err)
		os.Exit(1)
	}
}
