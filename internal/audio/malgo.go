//go:build cgo && !nogardopaudio

package audio

import (
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/gen2brain/malgo"
)

func liveAvailable() bool { return true }

func openLive() (AudioDevice, error) {
	return OpenMalgo()
}

// MalgoDevice is the live miniaudio backend (CoreAudio, ALSA/PipeWire, OSS, WASAPI).
type MalgoDevice struct {
	ctx *malgo.AllocatedContext
}

// OpenMalgo initializes a miniaudio context.
func OpenMalgo() (*MalgoDevice, error) {
	ctx, err := malgo.InitContext(nil, malgo.ContextConfig{}, nil)
	if err != nil {
		return nil, fmt.Errorf("audio: malgo context: %w", err)
	}
	return &MalgoDevice{ctx: ctx}, nil
}

func (d *MalgoDevice) List() ([]DeviceInfo, error) {
	if d.ctx == nil {
		return nil, fmt.Errorf("audio: malgo closed")
	}
	caps, err := d.ctx.Devices(malgo.Capture)
	if err != nil {
		return nil, fmt.Errorf("audio: list capture: %w", err)
	}
	plays, err := d.ctx.Devices(malgo.Playback)
	if err != nil {
		return nil, fmt.Errorf("audio: list playback: %w", err)
	}
	var out []DeviceInfo
	for i, info := range caps {
		out = append(out, DeviceInfo{Index: i, Name: info.Name(), Capture: true, IsDefault: info.IsDefault != 0})
	}
	base := len(out)
	for i, info := range plays {
		out = append(out, DeviceInfo{Index: base + i, Name: info.Name(), Playback: true, IsDefault: info.IsDefault != 0})
	}
	return out, nil
}

func (d *MalgoDevice) Open(cfg StreamConfig) (Stream, error) {
	if d.ctx == nil {
		return nil, fmt.Errorf("audio: malgo closed")
	}
	period := ClampPeriodMs(cfg.PeriodMs)
	caps, err := d.ctx.Devices(malgo.Capture)
	if err != nil {
		return nil, err
	}
	plays, err := d.ctx.Devices(malgo.Playback)
	if err != nil {
		return nil, err
	}
	capInfos := make([]DeviceInfo, len(caps))
	for i, info := range caps {
		capInfos[i] = DeviceInfo{Index: i, Name: info.Name(), Capture: true, IsDefault: info.IsDefault != 0}
	}
	playInfos := make([]DeviceInfo, len(plays))
	for i, info := range plays {
		playInfos[i] = DeviceInfo{Index: i, Name: info.Name(), Playback: true, IsDefault: info.IsDefault != 0}
	}

	s := &malgoStream{
		periodMs: period,
		rx:       make([]int16, 0, SampleRate),
		tx:       make([]int16, 0, SampleRate),
	}
	s.cond = sync.NewCond(&s.mu)

	capCfg := malgo.DefaultDeviceConfig(malgo.Capture)
	capCfg.Capture.Format = malgo.FormatS16
	capCfg.Capture.Channels = 1
	capCfg.SampleRate = SampleRate
	capCfg.PeriodSizeInMilliseconds = uint32(period)
	capCfg.Periods = 2
	if !UseDefaultDevice(cfg.RXDevice) {
		dev, err := MatchDevice(capInfos, cfg.RXDevice, true)
		if err != nil {
			return nil, err
		}
		capCfg.Capture.DeviceID = caps[dev.Index].ID.Pointer()
	}

	playCfg := malgo.DefaultDeviceConfig(malgo.Playback)
	playCfg.Playback.Format = malgo.FormatS16
	playCfg.Playback.Channels = 1
	playCfg.SampleRate = SampleRate
	playCfg.PeriodSizeInMilliseconds = uint32(period)
	playCfg.Periods = 2
	if !UseDefaultDevice(cfg.TXDevice) {
		dev, err := MatchDevice(playInfos, cfg.TXDevice, false)
		if err != nil {
			return nil, err
		}
		playCfg.Playback.DeviceID = plays[dev.Index].ID.Pointer()
	}

	s.capture, err = malgo.InitDevice(d.ctx.Context, capCfg, malgo.DeviceCallbacks{
		Data: func(_, in []byte, framecount uint32) {
			s.pushCapture(in, framecount)
		},
	})
	if err != nil {
		return nil, fmt.Errorf("audio: open capture: %w", err)
	}
	s.playback, err = malgo.InitDevice(d.ctx.Context, playCfg, malgo.DeviceCallbacks{
		Data: func(out, _ []byte, framecount uint32) {
			s.pullPlayback(out, framecount)
		},
	})
	if err != nil {
		s.capture.Uninit()
		return nil, fmt.Errorf("audio: open playback: %w", err)
	}
	if err := s.capture.Start(); err != nil {
		s.Close()
		return nil, err
	}
	if err := s.playback.Start(); err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

func (d *MalgoDevice) Close() error {
	if d.ctx == nil {
		return nil
	}
	_ = d.ctx.Uninit()
	d.ctx.Free()
	d.ctx = nil
	return nil
}

type malgoStream struct {
	mu       sync.Mutex
	cond     *sync.Cond
	rx       []int16
	tx       []int16
	closed   bool
	periodMs int
	capture  *malgo.Device
	playback *malgo.Device
	played   int
	written  int
}

func (s *malgoStream) pushCapture(in []byte, framecount uint32) {
	n := int(framecount)
	if n*2 > len(in) {
		n = len(in) / 2
	}
	samples := bytesToS16(in[:n*2])
	s.mu.Lock()
	if !s.closed {
		s.rx = append(s.rx, samples...)
		s.cond.Broadcast()
	}
	s.mu.Unlock()
}

func (s *malgoStream) pullPlayback(out []byte, framecount uint32) {
	n := int(framecount)
	need := n * 2
	if need > len(out) {
		n = len(out) / 2
		need = n * 2
	}
	s.mu.Lock()
	got := n
	if got > len(s.tx) {
		got = len(s.tx)
	}
	for i := 0; i < got; i++ {
		out[i*2] = byte(s.tx[i])
		out[i*2+1] = byte(s.tx[i] >> 8)
	}
	for i := got * 2; i < need; i++ {
		out[i] = 0
	}
	s.tx = s.tx[got:]
	s.played += n
	s.cond.Broadcast()
	s.mu.Unlock()
}

func (s *malgoStream) Read(buf []int16) (int, error) {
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

func (s *malgoStream) Write(buf []int16) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return 0, io.ErrClosedPipe
	}
	s.tx = append(s.tx, buf...)
	s.written += len(buf)
	s.cond.Broadcast()
	return len(buf), nil
}

func (s *malgoStream) Drain() error {
	s.mu.Lock()
	for len(s.tx) > 0 && !s.closed {
		s.cond.Wait()
	}
	closed := s.closed
	period := s.periodMs
	s.mu.Unlock()
	if closed {
		return io.ErrClosedPipe
	}
	// The device still holds the last period after the software queue empties.
	time.Sleep(time.Duration(period) * time.Millisecond)
	return nil
}

func (s *malgoStream) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	s.cond.Broadcast()
	capDev, playDev := s.capture, s.playback
	s.capture, s.playback = nil, nil
	s.mu.Unlock()
	if capDev != nil {
		_ = capDev.Stop()
		capDev.Uninit()
	}
	if playDev != nil {
		_ = playDev.Stop()
		playDev.Uninit()
	}
	return nil
}

func bytesToS16(b []byte) []int16 {
	n := len(b) / 2
	out := make([]int16, n)
	for i := 0; i < n; i++ {
		out[i] = int16(b[i*2]) | int16(b[i*2+1])<<8
	}
	return out
}
