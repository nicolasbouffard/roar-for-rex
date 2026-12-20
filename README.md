# rex-mic-bridge

Use Claude Code's voice mode (`/voice`), or any other program that records, in a [Rex](https://www.superlogical.com/rex)
session on a remote Mac, with the microphone of the Mac in front of you.

Rex can install a virtual microphone, **Rex Microphone**, on a Mac that runs a Rex server: any program there
can record from it, and a Rex client plays audio into it. `rex microphone send` plays a file or a finished
stream, but not a live microphone: it reads standard input to its end before it plays anything.
rex-mic-bridge is the live client. It streams this Mac's microphone into Rex Microphone, and only while a
program on the remote Mac records from it.

## What it opens up, and what it does not

- **The connection only goes from this Mac to the remote one.** rex-mic-bridge reaches the remote Rex server
  the way the rex CLI does, with `ssh -N -L` from this Mac to the server's socket. The remote Mac gets no SSH
  access, and no other way, to this one.
- **While rex-mic-bridge runs, any program on the remote Mac that records from Rex Microphone turns your
  microphone on.** That includes coding agents running there. Limits that are built in:
  - It only runs while you keep it running. Ctrl+C stops it, and turns the microphone off first.
  - macOS shows its orange microphone dot whenever the microphone is on, and rex-mic-bridge logs each
    recording.
  - Each recording stops after `--max-duration` (10 minutes by default). The microphone then stays off until
    the program on the remote Mac stops recording and starts again.

## How it works

```
this Mac                                                 remote Mac
rec (SoX) --> rex-mic-bridge --ssh -L--> Rex server --> Rex Microphone --> Claude Code /voice
                    ^                         |
                    +---- status: listening --+
```

rex-mic-bridge attaches to a session of the remote Rex server, takes its microphone block (it creates one if
the session has none) and follows the block's status. When `listening` turns true, a program on the remote
Mac records from Rex Microphone: rex-mic-bridge starts `rec` and, at the same time, opens the block's audio
stream, then sends 16 kHz mono 16-bit samples in 20 ms chunks. When `listening` turns false, it stops `rec`
and half-closes the stream.

The Rex API it speaks is not documented as a client library. It was read from what the rex CLI 1.1.0-preview.1
(API revision 57) exchanges with a server; see `internal/rexapi`. A later Rex may change it.

## Requirements

- On the remote Mac: a Rex server of API revision 41 or later (`rex api call server.status` shows
  `api_revision`) with Rex Microphone set up: turn on "Rex Microphone" in Rex's settings, which installs the
  driver, and grant Rex Server the microphone permission (`rex microphone access`, run at that Mac).
  `rex microphone status` then says `ready yes`.
- On this Mac: SoX (`brew install sox`), and key-based SSH login to the remote Mac, which Rex already uses.
  The terminal that runs rex-mic-bridge needs microphone access.

## Install

```sh
go install github.com/nicolasbouffard/rex-mic-bridge@latest
```

## Use

```sh
rex-mic-bridge user@remote-mac
```

`HOST` is an ssh destination, the same one Rex uses for that host (`rex hosts` lists them). Leave it running,
then use `/voice` in Claude Code on the remote Mac.

| Flag | Default | |
|---|---|---|
| `--session` | the server's default session | Rex session that holds the microphone block, as a label or ID. Rex Microphone is one device for the whole remote Mac, whichever session holds the block. |
| `--max-duration` | `10m` | Longest recording; `0` means no limit. |
| `--rec` | `rec` | SoX's `rec`. |
| `--remote-socket` | `~/Library/Application Support/rex/server.sock` on HOST | The remote Rex server's socket. |
| `-v`, `--verbose` | off | Log every step. |

## Start at login

```sh
contrib/macos/install-launch-agent user@remote-mac
```

This installs a launch agent that, at each login, starts rex-mic-bridge in a Rex session on this Mac called
`rex-mic-bridge`, and starts it right away. It runs inside Rex rather than straight from launchd so that `rec`
records under the microphone permission Rex already has: a program that launchd starts has no app to hold
that permission. rex-mic-bridge must be on the `PATH` it sets (`~/.local/bin`, `~/go/bin` or Homebrew's).

- The bridge reconnects by itself when the network or the remote Mac goes away, and the session restarts it
  if it ever exits on its own.
- Ctrl+C in that session, or closing it, stops the bridge until the next login.
  `~/.local/bin/rex-mic-bridge-session user@remote-mac` starts it again.
- `contrib/macos/install-launch-agent --uninstall` removes the launch agent.
- The launcher's own messages go to `~/Library/Logs/rex-mic-bridge-session.log`; the bridge logs in its
  Rex session.

## Limits

- The microphone turns on when the remote program starts recording, and the first samples arrive about a
  quarter of a second later. Start speaking once Claude Code shows that it listens.
- One microphone stream plays at a time. A Rex client that takes the microphone block (the Rex app on a
  phone, `rex microphone send`) ends the stream; rex-mic-bridge takes the block back at the next recording.
- The remote machine must be a Mac, since Rex Microphone is a macOS audio driver. This side only needs SoX
  and ssh, but has only been tried on macOS.

## Test

`go test -race ./...` runs without a microphone or a Rex server: a fake Rex server and a fake recorder stand
in for them.

## License

MIT
