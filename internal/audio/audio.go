// Package audio provides 12 kHz mono 16-bit PCM capture and playback for
// gardop. Live sound-card I/O uses malgo when CGO is enabled; headless
// builds and tests use nosound, memory pipes, or WAV files.
package audio

import (
	"encoding/json"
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
	Index     int
	Name      string
	Capture   bool
	Playback  bool
	IsDefault bool
}

// ListedDevice is one capture or playback endpoint in JSON listings.
// Index is 0-based within that direction so it can be passed to
// --rx-device or --tx-device.
type ListedDevice struct {
	Index     int    `json:"index"`
	Name      string `json:"name"`
	IsDefault bool   `json:"is_default"`
}

// DeviceListing is the structured audio-device list used by --list-audio-json.
type DeviceListing struct {
	Capture  []ListedDevice `json:"capture"`
	Playback []ListedDevice `json:"playback"`
}

// StreamConfig selects devices and buffer periods for Open.
type StreamConfig struct {
	RXDevice string // default, index, or device name; empty = default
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

// UseDefaultDevice reports whether sel requests the OS default endpoint.
// Empty strings and "default" (any case) select the default device.
func UseDefaultDevice(sel string) bool {
	s := strings.TrimSpace(sel)
	return s == "" || strings.EqualFold(s, "default")
}

// MatchDevice selects a capture or playback device.
//
// Selectors:
//   - "" or "default" (case-insensitive): the device marked default, or the
//     first device of that direction if none is marked
//   - a non-negative integer string: DeviceInfo.Index, then the position in
//     the filtered direction list (backward compatible)
//   - any other string: case-insensitive exact name, then unique
//     case-insensitive substring
//
// Missing devices and ambiguous names return an error that lists the
// available devices of that direction.
func MatchDevice(devices []DeviceInfo, sel string, capture bool) (DeviceInfo, error) {
	filtered := filterDevices(devices, capture)
	sel = strings.TrimSpace(sel)
	if UseDefaultDevice(sel) {
		if len(filtered) == 0 {
			return DeviceInfo{}, fmt.Errorf("audio: no %s devices", role(capture))
		}
		for _, d := range filtered {
			if d.IsDefault {
				return d, nil
			}
		}
		return filtered[0], nil
	}
	if idx, ok := parseDeviceIndex(sel); ok {
		for _, d := range filtered {
			if d.Index == idx {
				return d, nil
			}
		}
		if idx < len(filtered) {
			return filtered[idx], nil
		}
		return DeviceInfo{}, fmt.Errorf("audio: no %s device index %d; available %s devices: %s",
			role(capture), idx, role(capture), formatDeviceChoices(filtered))
	}

	var exact []DeviceInfo
	for _, d := range filtered {
		if strings.EqualFold(d.Name, sel) {
			exact = append(exact, d)
		}
	}
	if len(exact) == 1 {
		return exact[0], nil
	}
	if len(exact) > 1 {
		return DeviceInfo{}, ambiguousDeviceError(capture, sel, exact)
	}

	want := strings.ToLower(sel)
	var sub []DeviceInfo
	for _, d := range filtered {
		if strings.Contains(strings.ToLower(d.Name), want) {
			sub = append(sub, d)
		}
	}
	if len(sub) == 1 {
		return sub[0], nil
	}
	if len(sub) > 1 {
		return DeviceInfo{}, ambiguousDeviceError(capture, sel, sub)
	}
	return DeviceInfo{}, fmt.Errorf("audio: no %s device matching %q; available %s devices: %s",
		role(capture), sel, role(capture), formatDeviceChoices(filtered))
}

func parseDeviceIndex(sel string) (int, bool) {
	if sel == "" {
		return 0, false
	}
	for _, r := range sel {
		if r < '0' || r > '9' {
			return 0, false
		}
	}
	idx, err := strconv.Atoi(sel)
	if err != nil {
		return 0, false
	}
	return idx, true
}

func filterDevices(devices []DeviceInfo, capture bool) []DeviceInfo {
	var filtered []DeviceInfo
	for _, d := range devices {
		if capture && d.Capture || !capture && d.Playback {
			filtered = append(filtered, d)
		}
	}
	return filtered
}

func formatDeviceChoices(devices []DeviceInfo) string {
	if len(devices) == 0 {
		return "none"
	}
	parts := make([]string, len(devices))
	for i, d := range devices {
		parts[i] = fmt.Sprintf("[%d] %s", d.Index, d.Name)
	}
	return strings.Join(parts, ", ")
}

func ambiguousDeviceError(capture bool, sel string, matches []DeviceInfo) error {
	return fmt.Errorf("audio: %s device name %q is ambiguous; matching devices: %s",
		role(capture), sel, formatDeviceChoices(matches))
}

func role(capture bool) string {
	if capture {
		return "capture"
	}
	return "playback"
}

// ListingFromDevices splits a List() result into capture and playback arrays
// with 0-based indices for each direction.
func ListingFromDevices(devices []DeviceInfo) DeviceListing {
	out := DeviceListing{
		Capture:  []ListedDevice{},
		Playback: []ListedDevice{},
	}
	for _, d := range devices {
		if d.Capture {
			out.Capture = append(out.Capture, ListedDevice{
				Index:     len(out.Capture),
				Name:      d.Name,
				IsDefault: d.IsDefault,
			})
		}
		if d.Playback {
			out.Playback = append(out.Playback, ListedDevice{
				Index:     len(out.Playback),
				Name:      d.Name,
				IsDefault: d.IsDefault,
			})
		}
	}
	return out
}

// MarshalDeviceListing encodes a List() result as JSON for GUI frontends.
func MarshalDeviceListing(devices []DeviceInfo) ([]byte, error) {
	return json.MarshalIndent(ListingFromDevices(devices), "", "  ")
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
