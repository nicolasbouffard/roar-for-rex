<p align="center">
  <img src="docs/icon.png" width="128" height="128" alt="Roar for Rex">
</p>

# Roar for Rex

**Your Mac's microphone for remote Rex sessions.** For Rex sessions that run on the Mac in front of you,
Rex's own dictation already works well: Roar for Rex is for the sessions that run on another Mac.

Not affiliated with Superlogical, the maker of Rex.

Use Claude Code's voice mode (`/voice`), or any other program that records, in a [Rex](https://www.superlogical.com/rex)
session on a remote Mac, with the microphone of the Mac in front of you.

Rex can install a virtual microphone, **Rex Microphone**, on a Mac that runs a Rex server: any program there
can record from it, and a Rex client plays audio into it. `rex microphone send` plays a file or a finished
stream, but not a live microphone: it reads standard input to its end before it plays anything.
Roar for Rex is the live client. It streams this Mac's microphone into Rex Microphone, and only while a
program on the remote Mac records from it.

It comes as a menu bar app, and as a command line tool, `roar-for-rex`.

## What it opens up, and what it does not

- **The connection only goes from this Mac to the remote one.** Roar for Rex reaches the remote Rex server
  the way the rex CLI does, with `ssh -N -L` from this Mac to the server's socket. The remote Mac gets no SSH
  access, and no other way, to this one.
- **While Roar for Rex runs, any program on the remote Mac that records from Rex Microphone turns your
  microphone on.** That includes coding agents running there. Limits that are built in:
  - It only runs while you let it: turn it off from its menu, or quit it.
  - macOS shows its orange microphone dot whenever the microphone is on, and the menu bar icon fills in.
  - Each recording stops after a time limit (10 minutes by default). The microphone then stays off until the
    program on the remote Mac stops recording and starts again.

## Requirements

- **On the remote Mac:** a Rex server of API revision 41 or later (`rex api call server.status` shows
  `api_revision`) with Rex Microphone set up: turn on "Rex Microphone" in Rex's settings, which installs the
  driver, and grant Rex Server the microphone permission (`rex microphone access`, run at that Mac).
  `rex microphone status` then says `ready yes`. macOS only plays audio for the account logged in at the
  Mac itself: after a restart, log in there once (Screen Sharing or a KVM will do), or Rex Microphone stays
  "not ready".
- **On this Mac:** macOS 14 or later, and key-based SSH login to the remote Mac, which Rex already uses.

## Install the app

1. Download `RoarForRex-<version>.dmg` from the [releases](https://github.com/nicolasbouffard/roar-for-rex/releases),
   open it, and drag **Roar for Rex** to **Applications**.
2. Open it. A microphone appears in the menu bar, and macOS asks for the microphone: allow it.
3. In its menu, **Settings…**: enter the remote Mac's ssh destination, the same one Rex uses for that host
   (`rex hosts` lists them), such as `user@remote-mac`, then **Apply**.
4. Turn on **Open at Login** in its menu to have it start with your session.

Then use `/voice` in Claude Code on the remote Mac. The menu bar icon shows the state: a microphone when it
is ready, a filled one while it streams, a crossed-out one when it is off or cannot reach Rex Microphone, with
the reason in the menu. **Show Log** opens `~/Library/Logs/Roar for Rex/roar-for-rex.log`.

The releases are not notarized by Apple. The first time, macOS refuses to open the app: open **System
Settings > Privacy & Security** and click **Open Anyway** next to Roar for Rex.

## How it works

```
this Mac                                                       remote Mac
Roar for Rex.app (microphone) --> roar-for-rex --ssh -L--> Rex server --> Rex Microphone --> /voice
                                          ^                        |
                                          +-- status: listening ---+
```

`roar-for-rex` attaches to a session of the remote Rex server, takes its microphone block (it creates one if
the session has none) and follows the block's status. When `listening` turns true, a program on the remote
Mac records from Rex Microphone: the microphone turns on and, at the same time, the block's audio stream
opens; then 16 kHz mono 16-bit samples go out in 20 ms chunks. When `listening` turns false, the microphone
turns off and the stream half-closes.

The app runs `roar-for-rex` as a helper and records the microphone itself (AVAudioEngine), so it holds the
microphone permission. The command line tool records with SoX instead.

The Rex API it speaks is not documented as a client library. It was read from what the rex CLI 1.1.0-preview.1
(API revision 57) exchanges with a server; see `internal/rexapi`. A later Rex may change it.

## Command line

Without the app, with SoX (`brew install sox`):

```sh
go install github.com/nicolasbouffard/roar-for-rex@latest
roar-for-rex user@remote-mac
```

The terminal that runs it needs the microphone permission.

| Flag | Default | |
|---|---|---|
| `--session` | the server's default session | Rex session that holds the microphone block, as a label or ID. Rex Microphone is one device for the whole remote Mac, whichever session holds the block. |
| `--max-duration` | `10m` | Longest recording; `0` means no limit. |
| `--rec` | `rec` | SoX's `rec`. |
| `--remote-socket` | `~/Library/Application Support/rex/server.sock` on HOST | The remote Rex server's socket. |
| `-v`, `--verbose` | off | Log every step. |

## Build the app

With Go and Xcode installed:

```sh
scripts/build-app
```

builds `build/Roar for Rex.app` and `build/RoarForRex-<version>.dmg`. The app is signed ad hoc, so macOS
asks for the microphone again after each new build; set `CODESIGN_IDENTITY` to an "Apple Development"
identity (`security find-identity -v -p codesigning`) to keep the permission. A "Developer ID Application"
identity, with `NOTARY_PROFILE` naming a `notarytool` keychain profile, makes a disk image that opens on any
Mac without the Privacy & Security step.

## Limits

- The first samples reach the remote Mac about a quarter of a second after the program there starts
  recording. Start speaking once Claude Code shows that it listens.
- One microphone stream plays at a time. A Rex client that takes the microphone block (the Rex app on a
  phone, `rex microphone send`) ends the stream; Roar for Rex takes the block back at the next recording.

## Test

`go test -race ./...` runs without a microphone or a Rex server: a fake Rex server and a fake recorder stand
in for them.

## Disclaimer

Roar for Rex was written entirely with Claude Code. I have no particular expertise in macOS audio,
networking or the Rex API: I wanted a fix for the first problem I ran into when I started using Rex,
dictation in remote sessions, and I am sharing it in case it helps others. It is provided as is, without any
warranty (see the license). You are free to use it, knowing that.

This project is not affiliated with, endorsed by or supported by Superlogical. Rex is their product, and
Roar for Rex relies on parts of it that they do not document and may change at any time.

## License

MIT
