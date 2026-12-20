// Package status emits optional NDJSON live TNC telemetry and a 1024-point
// FFT waterfall so a GUI such as HamMail can monitor gardop while the modem
// itself stays fully headless.
package status

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/e14tech/gardop/internal/frame"
)

const (
	// StatusInterval is the maximum gap between status NDJSON lines.
	StatusInterval = 250 * time.Millisecond
	// DefaultFFTHz is the waterfall emission rate when telemetry is enabled.
	DefaultFFTHz = 12.0
)

// StatusEvent is one NDJSON status line.
type StatusEvent struct {
	Type    string  `json:"type"`
	State   string  `json:"state"`
	PTT     bool    `json:"ptt"`
	Busy    bool    `json:"busy"`
	MyCall  string  `json:"mycall"`
	Remote  string  `json:"remote"`
	Mode    string  `json:"mode"`
	SNRdB   float64 `json:"snr_db"`
	Quality int     `json:"quality"`
	RXLevel float64 `json:"rx_level"`
	TXBps   int     `json:"tx_bps"`
	RXBps   int     `json:"rx_bps"`
	TS      int64   `json:"ts"`
}

// FrameEvent is one NDJSON frame line.
type FrameEvent struct {
	Type   string `json:"type"`
	Dir    string `json:"dir"`
	Frame  string `json:"frame"`
	Detail string `json:"detail"`
	TS     int64  `json:"ts"`
}

// FFTEvent is one NDJSON waterfall line.
type FFTEvent struct {
	Type  string    `json:"type"`
	MinHz int       `json:"min_hz"`
	MaxHz int       `json:"max_hz"`
	Bins  []float64 `json:"bins"`
	TS    int64     `json:"ts"`
}

// MarshalLine encodes v as one NDJSON record, including the trailing newline.
func MarshalLine(v any) ([]byte, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

func nowMillis() int64 { return time.Now().UnixMilli() }

func round1(v float64) float64 {
	return math.Round(v*10) / 10
}

func clamp(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// FrameDetail builds a short human-readable description of an ARDOP frame.
func FrameDetail(name string, payload []byte, quality int) string {
	switch {
	case name == "IDFrame":
		if call, grid, err := frame.DecodeIDPayload(payload); err == nil {
			if grid != "" {
				return call + " " + grid
			}
			return call
		}
	case name == "Ping" || strings.HasPrefix(name, "ConReq"):
		if caller, target, err := frame.DecodeStationPair(payload); err == nil {
			return caller + " -> " + target
		}
	case strings.HasPrefix(name, "ConAck"):
		if quality > 0 {
			return fmt.Sprintf("quality %d", quality)
		}
	case name == "PingAck":
		if quality > 0 {
			return fmt.Sprintf("quality %d", quality)
		}
	case strings.HasPrefix(name, "DataACK") || strings.HasPrefix(name, "DataNAK"):
		if quality > 0 {
			return fmt.Sprintf("quality %d", quality)
		}
	}
	if len(payload) > 0 {
		return fmt.Sprintf("%d bytes", len(payload))
	}
	if quality > 0 {
		return fmt.Sprintf("quality %d", quality)
	}
	return ""
}
