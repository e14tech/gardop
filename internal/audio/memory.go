package audio

import (
	"io"
	"sync"
)

// MemoryDevice opens in-memory streams. Pair two engines with Pipe.
type MemoryDevice struct{}

func (m *MemoryDevice) List() ([]DeviceInfo, error) {
	return []DeviceInfo{{Index: 0, Name: "memory", Capture: true, Playback: true, IsDefault: true}}, nil
}

func (m *MemoryDevice) Open(StreamConfig) (Stream, error) {
	return NewMemoryStream(), nil
}

func (m *MemoryDevice) Close() error { return nil }

// MemoryStream is a FIFO capture/playback buffer for tests.
type MemoryStream struct {
	mu     sync.Mutex
	cond   *sync.Cond
	rx     []int16
	tx     []int16
	closed bool
	peer   *MemoryStream
	loss   func([]int16) []int16
}

// NewMemoryStream returns an unpaired memory stream.
func NewMemoryStream() *MemoryStream {
	s := &MemoryStream{}
	s.cond = sync.NewCond(&s.mu)
	return s
}

// Pipe returns two streams whose playback is the peer's capture.
func Pipe() (*MemoryStream, *MemoryStream) {
	a := NewMemoryStream()
	b := NewMemoryStream()
	a.peer = b
	b.peer = a
	return a, b
}

// DuplexPipe returns two full-duplex memory streams for two-instance tests.
func DuplexPipe() (*duplexStream, *duplexStream) {
	aToB := NewMemoryStream()
	bToA := NewMemoryStream()
	aToB.peer = aToB
	bToA.peer = bToA
	return &duplexStream{rx: bToA, tx: aToB}, &duplexStream{rx: aToB, tx: bToA}
}

type duplexStream struct {
	rx *MemoryStream
	tx *MemoryStream
}

func (d *duplexStream) Read(buf []int16) (int, error)  { return d.rx.Read(buf) }
func (d *duplexStream) Write(buf []int16) (int, error) { return d.tx.Write(buf) }
func (d *duplexStream) Drain() error                   { return d.tx.Drain() }
func (d *duplexStream) Close() error {
	_ = d.rx.Close()
	return d.tx.Close()
}

// SetImpair transforms samples written by this endpoint.
func (d *duplexStream) SetImpair(fn func([]int16) []int16) { d.tx.SetImpair(fn) }

// SetImpair installs a transform applied to samples written to the peer.
func (s *MemoryStream) SetImpair(fn func([]int16) []int16) {
	s.mu.Lock()
	s.loss = fn
	s.mu.Unlock()
}

// PushRX injects capture samples (used when the stream is unpaired).
func (s *MemoryStream) PushRX(samples []int16) {
	s.mu.Lock()
	s.rx = append(s.rx, samples...)
	s.cond.Broadcast()
	s.mu.Unlock()
}

// TXSamples returns a copy of audio written for playback.
func (s *MemoryStream) TXSamples() []int16 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]int16(nil), s.tx...)
}

func (s *MemoryStream) Read(buf []int16) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for len(s.rx) == 0 && !s.closed {
		s.cond.Wait()
	}
	if len(s.rx) == 0 && s.closed {
		return 0, io.EOF
	}
	n := copy(buf, s.rx)
	s.rx = s.rx[n:]
	return n, nil
}

func (s *MemoryStream) Write(buf []int16) (int, error) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return 0, io.ErrClosedPipe
	}
	cp := append([]int16(nil), buf...)
	s.tx = append(s.tx, cp...)
	peer := s.peer
	impair := s.loss
	s.mu.Unlock()
	if impair != nil {
		cp = impair(cp)
	}
	if peer != nil && len(cp) > 0 {
		peer.PushRX(cp)
	}
	return len(buf), nil
}

func (s *MemoryStream) Drain() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return io.ErrClosedPipe
	}
	return nil
}

func (s *MemoryStream) Close() error {
	s.mu.Lock()
	s.closed = true
	s.cond.Broadcast()
	peer := s.peer
	s.mu.Unlock()
	if peer != nil {
		peer.mu.Lock()
		peer.cond.Broadcast()
		peer.mu.Unlock()
	}
	return nil
}
