// Package audio provides 12 kHz mono 16-bit PCM capture and playback for
// gardop. Live sound-card I/O uses malgo when CGO is enabled; headless
// builds and tests use nosound, memory pipes, or WAV files.
package audio

import (
	"fmt"
	"strconv"
	"strings"
)

const (
	// SampleRate is the ARDOP PCM rate.
	SampleRate = 12000
	// DefaultPeriodMs is the live capture/playback period. 20–40 ms keeps
	// audio plus CAT PTT latency inside ARDOP ACK turnaround timeouts.
	DefaultPeriodMs = 30
	MinPeriodMs     = 20
	MaxPeriodMs     = 40
)

// DeviceInfo describes one capture or playback endpoint.
type DeviceInfo struct {
	Index    int
	Name     string
	Capture  bool
	Playback bool
}

// StreamConfig selects devices and buffer periods for Open.
type StreamConfig struct {
	RXDevice string // index or substring; empty = default
	TXDevice string
	PeriodMs int
	Backend  string // auto, malgo, nosound, memory, wav
	WAVIn    string
	WAVOut   string
}

// AudioDevice enumerates hardware and opens a Stream.
type AudioDevice interface {
	List() ([]DeviceInfo, error)
	Open(cfg StreamConfig) (Stream, error)
	Close() error
}

// Stream is a 12 kHz mono S16 capture/playback pair.
type Stream interface {
	Read(buf []int16) (int, error)
	Write(buf []int16) (int, error)
	// Drain blocks until every written playback sample has left the device
	// buffer so the last RS/CRC symbols are not clipped when PTT drops.
	Drain() error
	Close() error
}

// ClampPeriodMs keeps live periods inside the 20–40 ms ARQ latency budget.
func ClampPeriodMs(ms int) int {
	if ms <= 0 {
		return DefaultPeriodMs
	}
	if ms < MinPeriodMs {
		return MinPeriodMs
	}
	if ms > MaxPeriodMs {
		return MaxPeriodMs
	}
	return ms
}

// MatchDevice selects a device by decimal index or case-insensitive substring.
func MatchDevice(devices []DeviceInfo, sel string, capture bool) (DeviceInfo, error) {
	var filtered []DeviceInfo
	for _, d := range devices {
		if capture && d.Capture || !capture && d.Playback {
			filtered = append(filtered, d)
		}
	}
	if sel == "" {
		if len(filtered) == 0 {
			return DeviceInfo{}, fmt.Errorf("audio: no %s devices", role(capture))
		}
		return filtered[0], nil
	}
	if idx, err := strconv.Atoi(strings.TrimSpace(sel)); err == nil {
		for _, d := range filtered {
			if d.Index == idx {
				return d, nil
			}
		}
		if idx >= 0 && idx < len(filtered) {
			return filtered[idx], nil
		}
		return DeviceInfo{}, fmt.Errorf("audio: no %s device index %d", role(capture), idx)
	}
	want := strings.ToLower(strings.TrimSpace(sel))
	for _, d := range filtered {
		if strings.Contains(strings.ToLower(d.Name), want) {
			return d, nil
		}
	}
	return DeviceInfo{}, fmt.Errorf("audio: no %s device matching %q", role(capture), sel)
}

func role(capture bool) string {
	if capture {
		return "capture"
	}
	return "playback"
}

// Available reports whether the live malgo backend was compiled in.
func Available() bool { return liveAvailable() }

// ListDevices enumerates live devices, or an empty list on nosound builds.
func ListDevices() ([]DeviceInfo, error) {
	dev, err := OpenDevice("auto")
	if err != nil {
		return nil, err
	}
	defer dev.Close()
	return dev.List()
}

// OpenDevice returns a backend by name: auto, malgo, nosound, memory, wav.
func OpenDevice(backend string) (AudioDevice, error) {
	switch strings.ToLower(strings.TrimSpace(backend)) {
	case "", "auto":
		if liveAvailable() {
			return openLive()
		}
		return &NoSound{}, nil
	case "malgo", "live", "soundcard":
		return openLive()
	case "nosound", "none", "null":
		return &NoSound{}, nil
	case "memory", "pipe":
		return &MemoryDevice{}, nil
	case "wav":
		return &WAVDevice{}, nil
	default:
		return nil, fmt.Errorf("audio: unknown backend %q", backend)
	}
}

// Open is a convenience that opens a stream on the selected backend.
func Open(cfg StreamConfig) (Stream, error) {
	dev, err := OpenDevice(cfg.Backend)
	if err != nil {
		return nil, err
	}
	st, err := dev.Open(cfg)
	if err != nil {
		_ = dev.Close()
		return nil, err
	}
	return st, nil
}
