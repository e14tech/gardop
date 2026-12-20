package audio

import (
	"io"
	"sync"
	"time"
)

// NoSound is a headless backend that captures silence and discards playback.
type NoSound struct{}

func (n *NoSound) List() ([]DeviceInfo, error) {
	return []DeviceInfo{{Index: 0, Name: "nosound", Capture: true, Playback: true, IsDefault: true}}, nil
}

func (n *NoSound) Open(cfg StreamConfig) (Stream, error) {
	return NewNoSoundStream(ClampPeriodMs(cfg.PeriodMs)), nil
}

func (n *NoSound) Close() error { return nil }

// NoSoundStream is a silent capture/playback stream for CI and VOX-less tests.
type NoSoundStream struct {
	period  time.Duration
	mu      sync.Mutex
	closed  bool
	written int
	played  chan struct{}
}

// NewNoSoundStream returns a silent stream with the given period.
func NewNoSoundStream(periodMs int) *NoSoundStream {
	return &NoSoundStream{
		period: time.Duration(ClampPeriodMs(periodMs)) * time.Millisecond,
		played: make(chan struct{}),
	}
}

func (s *NoSoundStream) Read(buf []int16) (int, error) {
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	if closed {
		return 0, io.EOF
	}
	time.Sleep(s.period)
	for i := range buf {
		buf[i] = 0
	}
	return len(buf), nil
}

func (s *NoSoundStream) Write(buf []int16) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return 0, io.ErrClosedPipe
	}
	s.written += len(buf)
	return len(buf), nil
}

func (s *NoSoundStream) Drain() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return io.ErrClosedPipe
	}
	s.written = 0
	return nil
}

func (s *NoSoundStream) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	return nil
}
