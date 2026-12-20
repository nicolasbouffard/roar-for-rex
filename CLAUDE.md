# rex-mic-bridge

Conventions specific to this repository, which take precedence over general preferences:

- Errors: the standard library only (`errors`, `fmt.Errorf` with `%w`). Do not add `github.com/pkg/errors`.
- Logging: `log/slog`, with `"err"` as the key for errors, last in the arguments.
- CLI: cobra flags only; there is no configuration file or environment layer.
- `internal/rexapi` mirrors an undocumented wire format. When it changes, update `messages_test.go`, which pins the exact JSON this client sends.
- The macOS app (`app/`) runs the Go binary with `--app` and reads `internal/appio` events. `bridge.State` numbers cross to Swift's `BridgeState`: append new states to both, never renumber, and keep `appio_test.go` in step.
- `scripts/build-app` builds the app and its disk image; check that it still builds after touching `app/` or `cmd/`.
