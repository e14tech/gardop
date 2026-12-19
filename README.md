# gardop

**gardop** is a Go implementation of the Amateur Radio Digital Open Protocol (ARDOP). v0.3 adds the ARDOP 1.x / `ardopcf` multi-carrier 4PSK, 8PSK, and 16QAM data modes and an adaptive ARQ gearshift on top of the v0.2 live-audio 4FSK TNC.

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

v0.3 modulates and demodulates the full ARDOP 1 100-baud PSK/QAM family: 1/2/4/8 carriers at 200/500/1000/2000 Hz, differential 4PSK and 8PSK, 16QAM with a half-magnitude bit, a phase-0 reference symbol on every carrier, and the `ardopcf` carrier plan (1500 Hz for one carrier; 200 Hz spacing that skips 1500 Hz for multi-carrier frames). Control, connect, ACK/NAK, ping, and ID frames remain 50-baud 4FSK. The 4FSK demodulator tracks carrier offset across ±200 Hz and modest sample-clock drift. PSK/QAM receive estimates residual offset from the reference symbol and mixes on the absolute sample clock.

The ARQ session still runs `CONREQ`/`CONACK`, even/odd data with `DataACK`/`DataNAK`, `PING`/`PINGACK`, `IDFrame`, `BREAK` turnaround, `IDLE`, and `DISC`/`END`. After connect, the ISS starts on the most robust 4FSK mode for the negotiated bandwidth and shifts up through 4PSK, 8PSK, and 16QAM when ACK quality stays above the `ardopcf` thresholds. NAKs, timeouts, QRN, and QSB step the gearshift back down. Session bandwidth follows `ARQBW` (`200MAX`, `500MAX`, `1000MAX`, `2000MAX`, and the matching `FORCED` modes).

## Supported data modes

| Frame types | Mode | Carriers | Baud | Payload | RS / carrier | Bandwidth |
| --- | --- | --- | --- | --- | --- | --- |
| `0x48`/`0x49` | `4FSK.200.50S` | 1 | 50 | 16 | 4 | 200 Hz |
| `0x42`/`0x43` | `4PSK.200.100S` | 1 | 100 | 16 | 8 | 200 Hz |
| `0x40`/`0x41` | `4PSK.200.100` | 1 | 100 | 64 | 32 | 200 Hz |
| `0x44`/`0x45` | `8PSK.200.100` | 1 | 100 | 108 | 36 | 200 Hz |
| `0x46`/`0x47` | `16QAM.200.100` | 1 | 100 | 128 | 64 | 200 Hz |
| `0x4C`/`0x4D` | `4FSK.500.100S` | 1 | 100 | 32 | 8 | 500 Hz |
| `0x4A`/`0x4B` | `4FSK.500.100` | 1 | 100 | 64 | 16 | 500 Hz |
| `0x50`/`0x51` | `4PSK.500.100` | 2 | 100 | 128 | 32 | 500 Hz |
| `0x52`/`0x53` | `8PSK.500.100` | 2 | 100 | 216 | 36 | 500 Hz |
| `0x54`/`0x55` | `16QAM.500.100` | 2 | 100 | 256 | 64 | 500 Hz |
| `0x60`/`0x61` | `4PSK.1000.100` | 4 | 100 | 256 | 32 | 1000 Hz |
| `0x62`/`0x63` | `8PSK.1000.100` | 4 | 100 | 432 | 36 | 1000 Hz |
| `0x64`/`0x65` | `16QAM.1000.100` | 4 | 100 | 512 | 64 | 1000 Hz |
| `0x70`/`0x71` | `4PSK.2000.100` | 8 | 100 | 512 | 32 | 2000 Hz |
| `0x72`/`0x73` | `8PSK.2000.100` | 8 | 100 | 864 | 36 | 2000 Hz |
| `0x74`/`0x75` | `16QAM.2000.100` | 8 | 100 | 1024 | 64 | 2000 Hz |
| `0x7C`/`0x7D` | `4FSK.2000.600S` | 1 | 600 | 200 | 50 | 2000 Hz |
| `0x7A`/`0x7B` | `4FSK.2000.600` | 1 | 600 | 600 | 150 | 2000 Hz |

Each PSK/QAM carrier carries its own length byte, payload, frame-type-keyed CRC-16, and Reed-Solomon parity. Multi-carrier payloads are split across carriers in order.

ARQ gearshift ladders, most robust first:

| ARQBW | Ladder |
| --- | --- |
| 200 / 200MAX / 200FORCED | `4FSK.200.50S` → `4PSK.200.100S` → `4PSK.200.100` → `8PSK.200.100` → `16QAM.200.100` |
| 500 / 500MAX / 500FORCED | `4FSK.200.50S` → `4PSK.200.100S` → `4PSK.200.100` → `4PSK.500.100` → `8PSK.500.100` → `16QAM.500.100` |
| 1000 / 1000MAX / 1000FORCED | `4FSK.500.100S` → `4FSK.500.100` → `4PSK.500.100` → `4PSK.1000.100` → `8PSK.1000.100` → `16QAM.1000.100` |
| 2000 / 2000MAX / 2000FORCED | `4FSK.500.100S` → `4FSK.500.100` → `4PSK.500.100` → `4PSK.1000.100` → `4PSK.2000.100` → `8PSK.2000.100` → `16QAM.2000.100` |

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
| `--encode-wav file.wav` | Write a 12 kHz ARDOP frame |
| `--decode-wav file.wav` | Demodulate a WAV and print the frame |
| `--version` | Print `gardop 0.3.0` |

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

PSK/QAM names use the same CLI:

```bash
./gardop --encode-wav /tmp/qam.wav --frame 16QAM.2000.100 --payload "gardop 16qam"
./gardop --decode-wav /tmp/qam.wav
```

Other names: `4PSK.200.100S`, `4PSK.500.100`, `8PSK.1000.100`, `4FSK.500.100S`, `4FSK.500.100`, `4FSK.2000.600S`, `4FSK.2000.600`, plus control frames such as `IDFrame`, `ConReq500M`, `Ping`, and `DataACK`.

The same WAV files can be compared offline with `ardopcf` receive tooling.

## Host protocol notes

Commands are CR-terminated ASCII on the command port. Replies follow `ardopcf` conventions (`INITIALIZE`, `MYCALL now N0CALL`, `STATE DISC`, asynchronous `BUFFER n`, `NEWSTATE`, `PTT`, `CONNECTED`, `DISCONNECTED`).

The data port uses big-endian length-prefixed frames. Host-to-TNC frames are `uint16 length` plus payload. TNC-to-host frames add a 3-byte tag (`ARQ`, `FEC`, `ERR`, `IDF`).

v0.3 answers the command set expected by `wl2k-go` and Pat (`INITIALIZE`, `VERSION`, `MYCALL`, `MYAUX`, `GRIDSQUARE`, `ARQBW`, `ARQTIMEOUT`, `PROTOCOLMODE`, `LISTEN`, `ARQCALL`, `PING`, `SENDID`, `ABORT`, `DISCONNECT`, `CLOSE`, `STATE`, `BUFFER`, `CWID`, `DRIVELEVEL`, `SQUELCH`, `BUSYDET`, `DEBUGLOG`, `CODEC`) and drives live ARQ through `host.Modem`.

v0.2.1 `ardopcf` interop is unchanged: callsign/SSID packing, leader/sync, 4FSK frame types, ConReq/ConAck/ConRej handling, TCP `:8515`/`:8516`, malgo audio, and the `CGO_ENABLED=0` fallback.

## Packages

- `internal/fec` — GF(256) Reed-Solomon and ARDOP CRC-16 / CRC-8
- `internal/frame` — frame catalog, 4FSK and PSK/QAM modem, streaming decoder, WAV reader/writer
- `internal/audio` — `AudioDevice` / `Stream`, malgo live I/O, nosound / memory / WAV backends
- `internal/arq` — ARQ state machine, PSK/QAM gearshift, and host modem
- `internal/host` — TCP `:8515` / `:8516` host server
- `internal/rig` — `Controller` plus `rigctld`, `flrig`/XML-RPC, and `Noop`
- `cmd/gardop` — CLI

## License

BSD 3-Clause. See `LICENSE`.
