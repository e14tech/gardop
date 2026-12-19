# gardop

**gardop** is a Go implementation of the Amateur Radio Digital Open Protocol (ARDOP). v0.2 adds live sound-card audio, a 4FSK ARQ state machine, and a host modem that Pat, HamMail, and `wl2k-go` can dial on TCP `:8515` / `:8516`.

The default build uses `github.com/gen2brain/malgo` (miniaudio) for native CoreAudio, ALSA/PipeWire, OSS, and WASAPI I/O. Pure-Go cross-builds still work with `CGO_ENABLED=0`; those binaries use the headless `nosound` backend.

## Compatibility targets

| Layer | Target |
| --- | --- |
| Over-the-air parameters | ARDOP 1 / `ARDOP_WIN` / `ardopc` / `ardopcf` |
| Host protocol | TCP command `:8515`, data `:8516` |
| Host applications | `wl2k-go`, Pat, HamMail, Winlink Express |
| Audio | 12 000 Hz mono 16-bit PCM |
| PTT | `rigctld`, `flrig` / XML-RPC, or `none` (VOX) |

Sample rate is 12 000 Hz, centre frequency 1500 Hz. The leader is the ARDOP two-tone 1475/1525 Hz 50-baud preamble. Frame-type headers are 50-baud 4FSK with the session ID XOR. Reed-Solomon uses GF(256) with primitive polynomial `0x11D`. Payload CRC is the ARDOP CRC-16 (CCITT polynomial `x^16+x^12+x^5+1`) with the low byte XOR-ed by the frame type.

v0.2 modulates and demodulates 4FSK frames and runs the ARQ session: `CONREQ`/`CONACK`, even/odd data with `DataACK`/`DataNAK`, `PING`/`PINGACK`, `IDFrame`, `BREAK` turnaround, `IDLE`, and `DISC`/`END`. The 4FSK demodulator tracks carrier offset across ±200 Hz and modest sample-clock drift.

## Build

```bash
go build -o gardop ./cmd/gardop
CGO_ENABLED=0 go build -o gardop ./cmd/gardop   # nosound stub, no live audio
```

Live audio needs CGO and a C compiler. On Linux, install ALSA development headers if the toolchain does not already provide them.

## Run the host / TNC

```bash
./gardop --port 8515 --call N0CALL --grid FN31 --rig none --tx-delay-ms 100
```

Point Pat or another ARDOP host at `localhost:8515`. The data socket is always the command port plus one (`8516` by default).

List sound cards, then pin capture and playback by index or name substring:

```bash
./gardop --list-audio
./gardop --rx-device USB --tx-device USB --rig rigctld --rig-addr 127.0.0.1:4532
```

Useful flags:

| Flag | Meaning |
| --- | --- |
| `--port 8515` | Command TCP port |
| `--rx-device` / `--tx-device` | Capture/playback device index or substring |
| `--list-audio` | Print capture and playback devices |
| `--audio auto\|malgo\|nosound\|wav` | Audio backend (`auto` uses malgo when CGO is enabled) |
| `--rig none\|rigctld\|flrig\|xmlrpc` | Radio control backend (`xmlrpc` is an alias for `flrig`) |
| `--rig-addr` | `rigctld` (`127.0.0.1:4532`) or `flrig` (`127.0.0.1:12345`) |
| `--tx-delay-ms 100` | PTT lead-in before the ARDOP leader |
| `--call` / `--grid` | Station ID used by the host interface |
| `--encode-wav file.wav` | Write a 12 kHz 4FSK frame |
| `--decode-wav file.wav` | Demodulate a WAV and print the frame |
| `--version` | Print `gardop 0.2.0` |

`--rig none` is a no-op controller for VOX or offline use. After transmit, gardop drains the playback buffer before dropping PTT and blanks receive for about 75 ms so rig AGC recovery does not false-trigger leader detection. malgo period buffers stay in the 20–40 ms range so audio plus CAT latency fits ARDOP ACK turnaround.

Headless hosts and CI can run with `--audio nosound`.

## HamMail / Pat

1. Start `gardop` with your callsign, grid, audio devices, and PTT method.
2. In Pat, set the ARDOP TNC to `localhost:8515`.
3. Connect as usual. Pat issues `INITIALIZE`, `MYCALL`, `ARQBW`, `ARQCALL`, then exchanges B2F payloads on `:8516` and finishes with `DISCONNECT`.

HamMail and `wl2k-go` use the same command and data sockets. Asynchronous host messages include `NEWSTATE`, `PENDING`, `TARGET`, `CONNECTED`, `DISCONNECTED`, `BUFFER`, and `PTT`.

## WAV loopback

Encode a robust 200 Hz short frame, then decode it:

```bash
./gardop --encode-wav /tmp/fsk50.wav --frame 4FSK.200.50S --payload "gardop loopback"
./gardop --decode-wav /tmp/fsk50.wav
```

Other 4FSK names: `4FSK.500.100S`, `4FSK.500.100`, `4FSK.2000.600S`, `4FSK.2000.600`, plus control frames such as `IDFrame`, `ConReq500M`, `Ping`, and `DataACK`.

The same WAV files can be compared offline with `ardopcf` receive tooling.

## Host protocol notes

Commands are CR-terminated ASCII on the command port. Replies follow `ardopcf` conventions (`INITIALIZE`, `MYCALL now N0CALL`, `STATE DISC`, asynchronous `BUFFER n`, `NEWSTATE`, `PTT`, `CONNECTED`, `DISCONNECTED`).

The data port uses big-endian length-prefixed frames. Host-to-TNC frames are `uint16 length` plus payload. TNC-to-host frames add a 3-byte tag (`ARQ`, `FEC`, `ERR`, `IDF`).

v0.2 answers the command set expected by `wl2k-go` and Pat (`INITIALIZE`, `VERSION`, `MYCALL`, `MYAUX`, `GRIDSQUARE`, `ARQBW`, `ARQTIMEOUT`, `PROTOCOLMODE`, `LISTEN`, `ARQCALL`, `PING`, `SENDID`, `ABORT`, `DISCONNECT`, `CLOSE`, `STATE`, `BUFFER`, `CWID`, `DRIVELEVEL`, `SQUELCH`, `BUSYDET`, `DEBUGLOG`, `CODEC`) and drives live ARQ through `host.Modem`.

## Packages

- `internal/fec` — GF(256) Reed-Solomon and ARDOP CRC-16 / CRC-8
- `internal/frame` — frame catalog, 4FSK modem, streaming decoder, WAV reader/writer
- `internal/audio` — `AudioDevice` / `Stream`, malgo live I/O, nosound / memory / WAV backends
- `internal/arq` — 4FSK ARQ state machine and host modem
- `internal/host` — TCP `:8515` / `:8516` host server
- `internal/rig` — `Controller` plus `rigctld`, `flrig`/XML-RPC, and `Noop`
- `cmd/gardop` — CLI

## v0.3 roadmap

- 4PSK, 8PSK, and 16QAM modulators and demodulators
- Wider ARQ gearshift across the PSK/QAM ladder
- Busy-channel detection and forced-bandwidth reject policy refinements
- Memory ARQ for repeated FEC frames

## License

BSD 3-Clause. See `LICENSE`.
