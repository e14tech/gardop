# gardop

**gardop** is a pure-Go foundation for the Amateur Radio Digital Open Protocol (ARDOP). v0.1 is a drop-in modem skeleton: ARDOP 1 frame parameters, Reed-Solomon / CRC-16 FEC, a 12 kHz 4FSK modulator and demodulator, WAV I/O, the TCP host protocol used by Pat / HamMail / Winlink clients, and radio control via `rigctld` or `flrig`.

The module uses only the Go standard library (no CGO), so it builds on Linux, FreeBSD, macOS, and Windows with `go build`.

## Compatibility targets

| Layer | Target |
| --- | --- |
| Over-the-air parameters | ARDOP 1 / `ARDOP_WIN` / `ardopc` / `ardopcf` |
| Host protocol | TCP command `:8515`, data `:8516` |
| Host applications | `wl2k-go`, Pat, HamMail, Winlink Express |

Sample rate is 12 000 Hz, centre frequency 1500 Hz. The leader is the ARDOP two-tone 1475/1525 Hz 50-baud preamble. Frame-type headers are 50-baud 4FSK with the session ID XOR. Reed-Solomon uses GF(256) with primitive polynomial `0x11D`. Payload CRC is the ARDOP CRC-16 (CCITT polynomial `x^16+x^12+x^5+1`) with the low byte XOR-ed by the frame type.

v0.1 modulates and demodulates 4FSK frames (control, ID, connect, ping, and 50/100/600 baud data). PSK and QAM frame types are catalogued with their exact baud, carrier, payload, and parity lengths; their bodies are scheduled for v0.2.

## Build

```bash
go build -o gardop ./cmd/gardop
```

## Run the host / TNC

```bash
./gardop -port 8515 -call N0CALL -grid FN31 -rig none
```

Point Pat or another ARDOP host at `localhost:8515`. The data socket is always the command port plus one (`8516` by default).

Useful flags:

| Flag | Meaning |
| --- | --- |
| `-port 8515` | Command TCP port |
| `-rig none\|rigctld\|flrig` | Radio control backend |
| `-rig-addr` | `rigctld` (`127.0.0.1:4532`) or `flrig` (`127.0.0.1:12345`) |
| `-call` / `-grid` | Station ID used by the host interface |
| `-encode-wav file.wav` | Write a 12 kHz 4FSK frame |
| `-decode-wav file.wav` | Demodulate a WAV and print the frame |
| `-version` | Print `gardop 0.1.0` |

`-rig none` is a no-op controller for VOX or offline use.

## WAV loopback

Encode a robust 200 Hz short frame, then decode it:

```bash
./gardop -encode-wav /tmp/fsk50.wav -frame 4FSK.200.50S -payload "gardop loopback"
./gardop -decode-wav /tmp/fsk50.wav
```

Other 4FSK names: `4FSK.500.100S`, `4FSK.500.100`, `4FSK.2000.600S`, `4FSK.2000.600`, plus control frames such as `IDFrame`, `ConReq500M`, `Ping`, and `DataACK`.

The same WAV files can be compared offline with `ardopcf` receive tooling.

## Host protocol notes

Commands are CR-terminated ASCII on the command port. Replies follow `ardopcf` conventions (`INITIALIZE`, `MYCALL now N0CALL`, `STATE DISC`, asynchronous `BUFFER n`, `NEWSTATE`, `PTT`, `CONNECTED`, `DISCONNECTED`).

The data port uses big-endian length-prefixed frames. Host-to-TNC frames are `uint16 length` plus payload. TNC-to-host frames add a 3-byte tag (`ARQ`, `FEC`, `ERR`, `IDF`).

v0.1 answers the command set expected by `wl2k-go` and Pat (`INITIALIZE`, `VERSION`, `MYCALL`, `MYAUX`, `GRIDSQUARE`, `ARQBW`, `ARQTIMEOUT`, `PROTOCOLMODE`, `LISTEN`, `ARQCALL`, `PING`, `SENDID`, `ABORT`, `CLOSE`, `STATE`, `BUFFER`, `CWID`, `DRIVELEVEL`, `SQUELCH`, `BUSYDET`, `DEBUGLOG`, `CODEC`). Live ARQ audio is wired through the `host.Modem` hook in v0.2.

## Packages

- `internal/fec` — GF(256) Reed-Solomon and ARDOP CRC-16 / CRC-8
- `internal/frame` — frame catalog, 4FSK modem, WAV reader/writer
- `internal/host` — TCP `:8515` / `:8516` host server
- `internal/rig` — `Controller` plus `rigctld`, `flrig`, and `Noop`
- `cmd/gardop` — CLI

## v0.2 roadmap

- 4PSK, 8PSK, and 16QAM modulators and demodulators
- Full ARQ state machine (ISS/IRS, gearshift, BREAK, DISC/END)
- Live sound-card audio (`malgo`) and PTT timing
- Streaming receive from the radio instead of WAV-only loopback

## License

BSD 3-Clause. See `LICENSE`.
