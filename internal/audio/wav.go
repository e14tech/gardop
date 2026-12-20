package audio

import (
	"fmt"
	"io"
	"sync"

	"github.com/e14tech/gardop/internal/frame"
)

// WAVDevice opens WAV-backed capture/playback for offline use.
type WAVDevice struct{}

func (w *WAVDevice) List() ([]DeviceInfo, error) {
	return []DeviceInfo{{Index: 0, Name: "wav", Capture: true, Playback: true, IsDefault: true}}, nil
}

func (w *WAVDevice) Open(cfg StreamConfig) (Stream, error) {
	return OpenWAV(cfg.WAVIn, cfg.WAVOut)
}

func (w *WAVDevice) Close() error { return nil }

// WAVStream plays optional RX audio from a WAV file and records TX to another.
type WAVStream struct {
	mu     sync.Mutex
	rx     []int16
	rxPos  int
	tx     []int16
	txPath string
	closed bool
}

// OpenWAV loads rxPath (optional) and records playback to txPath (optional).
func OpenWAV(rxPath, txPath string) (*WAVStream, error) {
	s := &WAVStream{txPath: txPath}
	if rxPath != "" {
		pcm, err := frame.ReadWAVFile(rxPath)
		if err != nil {
			return nil, fmt.Errorf("audio: wav capture: %w", err)
		}
		s.rx = pcm
	}
	return s, nil
}

func (s *WAVStream) Read(buf []int16) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return 0, io.EOF
	}
	if s.rxPos >= len(s.rx) {
		for i := range buf {
			buf[i] = 0
		}
		return len(buf), nil
	}
	n := copy(buf, s.rx[s.rxPos:])
	s.rxPos += n
	for i := n; i < len(buf); i++ {
		buf[i] = 0
	}
	return len(buf), nil
}

func (s *WAVStream) Write(buf []int16) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return 0, io.ErrClosedPipe
	}
	s.tx = append(s.tx, buf...)
	return len(buf), nil
}

func (s *WAVStream) Drain() error { return nil }

func (s *WAVStream) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	if s.txPath != "" {
		return frame.WriteWAVFile(s.txPath, s.tx)
	}
	return nil
}

// TXSamples returns recorded playback audio.
func (s *WAVStream) TXSamples() []int16 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]int16(nil), s.tx...)
}
