# Changelog

## Unreleased

- `--licenses` prints gardop's full license summary and the full texts in `LICENSE` and `THIRD_PARTY_LICENSES`.
- `--version` still starts with `gardop 0.4.0`, then prints the copyright, license, and a short Built with table of Go, malgo, and miniaudio.
- `--rx-device` / `--tx-device` accept `default`, a numeric index, or a device name (case-insensitive exact match, then unique substring).
- `--list-audio-json` prints capture and playback devices as JSON with `index`, `name`, and `is_default`.

## 0.4.0

- Optional NDJSON live connection telemetry for HamMail and other GUIs, with gardop remaining fully headless.
- `--status-json` writes `status`, `frame`, and `fft` events to stdout; human-readable logs stay on stderr.
- `--status-addr` broadcasts the same NDJSON lines to TCP monitor clients without blocking audio or DSP.
- `--fft-hz` sets the 1024-point Hann-windowed waterfall rate (default 12 Hz; 0 disables FFT lines).
- Waterfall bins cover 300–2800 Hz at 12 kHz / 1024 (11.71875 Hz/bin), reported in dBFS.

## 0.3.0

- ARDOP 1 multi-carrier 4PSK, 8PSK, and 16QAM data modes.
- Adaptive ARQ gearshift across the negotiated session bandwidth.

## 0.2.0

- Live audio TNC with 4FSK ARQ, malgo I/O, and rigctld/flrig PTT.

## 0.1.0

- ARDOP modem foundation, host TCP protocol, and WAV encode/decode.
