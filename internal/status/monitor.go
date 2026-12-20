package status

import (
	"math"
	"sync"
	"time"
)

const (
	busyRMS    = 0.02
	busyHold   = 400 * time.Millisecond
	rateWindow = time.Second
)

// Snapshot is the live TNC state sampled for a status line.
type Snapshot struct {
	State   string
	MyCall  string
	Remote  string
	Mode    string
	Quality int
}

// Source supplies protocol state for periodic status emission.
type Source interface {
	TelemetrySnapshot() Snapshot
}

// Monitor collects RX audio, PTT, frames, and protocol state and emits
// NDJSON through a Hub. Audio callbacks only copy samples; FFT work runs
// on the monitor goroutine.
type Monitor struct {
	hub   *Hub
	src   Source
	fftHz float64

	mu        sync.Mutex
	ring      [FFTSize]int16
	ringN     int
	ringPos   int
	rxLevel   float64
	busy      bool
	busyUntil time.Time
	ptt       bool
	snr       float64
	txBytes   []rateSample
	rxBytes   []rateSample
	last      StatusEvent
	haveLast  bool

	stop chan struct{}
	wg   sync.WaitGroup
}

type rateSample struct {
	at    time.Time
	bytes int
}

// NewMonitor constructs a telemetry monitor. fftHz 0 disables FFT lines.
func NewMonitor(hub *Hub, src Source, fftHz float64) *Monitor {
	if fftHz < 0 {
		fftHz = 0
	}
	return &Monitor{hub: hub, src: src, fftHz: fftHz, stop: make(chan struct{})}
}

// Start launches the status and FFT tickers.
func (m *Monitor) Start() {
	if m == nil {
		return
	}
	m.wg.Add(1)
	go m.loop()
}

// Stop ends the monitor loop.
func (m *Monitor) Stop() {
	if m == nil {
		return
	}
	select {
	case <-m.stop:
	default:
		close(m.stop)
	}
	m.wg.Wait()
}

// FeedRX copies capture samples into the waterfall ring and updates level.
// It never waits on JSON encoding, stdout, or TCP clients.
func (m *Monitor) FeedRX(samples []int16) {
	if m == nil || len(samples) == 0 {
		return
	}
	var sum float64
	var peak float64
	m.mu.Lock()
	for _, s := range samples {
		m.ring[m.ringPos] = s
		m.ringPos++
		if m.ringPos == FFTSize {
			m.ringPos = 0
		}
		if m.ringN < FFTSize {
			m.ringN++
		}
		v := math.Abs(float64(s) / pcmFullScale)
		sum += v * v
		if v > peak {
			peak = v
		}
	}
	rms := math.Sqrt(sum / float64(len(samples)))
	level := rms
	if peak > level {
		level = peak
	}
	m.rxLevel = clamp(level, 0, 1)
	now := time.Now()
	if rms >= busyRMS {
		m.busy = true
		m.busyUntil = now.Add(busyHold)
	} else if m.busy && now.After(m.busyUntil) {
		m.busy = false
	}
	m.mu.Unlock()
	if m.statusChanged() {
		m.emitStatus()
	}
}

// SetPTT records the current transmitter key state.
func (m *Monitor) SetPTT(on bool) {
	if m == nil {
		return
	}
	m.mu.Lock()
	changed := m.ptt != on
	m.ptt = on
	m.mu.Unlock()
	if changed {
		m.emitStatus()
	}
}

// Frame records a transmitted or decoded ARDOP frame.
func (m *Monitor) Frame(dir, name, detail string, payloadBytes int) {
	if m == nil {
		return
	}
	now := time.Now()
	m.mu.Lock()
	sample := rateSample{at: now, bytes: payloadBytes}
	if dir == "tx" {
		m.txBytes = append(m.txBytes, sample)
	} else {
		m.rxBytes = append(m.rxBytes, sample)
	}
	m.mu.Unlock()
	m.hub.Emit(FrameEvent{
		Type:   "frame",
		Dir:    dir,
		Frame:  name,
		Detail: detail,
		TS:     now.UnixMilli(),
	})
}

// NotifyChange emits a status line if protocol fields moved.
func (m *Monitor) NotifyChange() {
	if m == nil {
		return
	}
	if m.statusChanged() {
		m.emitStatus()
	}
}

func (m *Monitor) loop() {
	defer m.wg.Done()
	statusTick := time.NewTicker(StatusInterval)
	defer statusTick.Stop()
	var fftC <-chan time.Time
	var fftTick *time.Ticker
	if m.fftHz > 0 {
		fftTick = time.NewTicker(time.Duration(float64(time.Second) / m.fftHz))
		defer fftTick.Stop()
		fftC = fftTick.C
	}
	m.emitStatus()
	for {
		select {
		case <-m.stop:
			return
		case <-statusTick.C:
			m.emitStatus()
		case <-fftC:
			m.emitFFT()
		}
	}
}

func (m *Monitor) emitStatus() {
	ev := m.buildStatus()
	m.hub.Emit(ev)
	m.mu.Lock()
	m.last = ev
	m.haveLast = true
	m.mu.Unlock()
}

func (m *Monitor) emitFFT() {
	samples := m.copyRing()
	bins := WaterfallBins(samples)
	snr := EstimateSNR(bins)
	m.mu.Lock()
	m.snr = snr
	m.mu.Unlock()
	m.hub.Emit(FFTEvent{
		Type:  "fft",
		MinHz: WaterfallMinHz,
		MaxHz: WaterfallMaxHz,
		Bins:  bins,
		TS:    nowMillis(),
	})
}

func (m *Monitor) copyRing() []int16 {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]int16, FFTSize)
	if m.ringN < FFTSize {
		copy(out[FFTSize-m.ringN:], m.orderedRingLocked())
		return out
	}
	copy(out, m.ring[m.ringPos:])
	copy(out[FFTSize-m.ringPos:], m.ring[:m.ringPos])
	return out
}

func (m *Monitor) orderedRingLocked() []int16 {
	if m.ringN == 0 {
		return nil
	}
	if m.ringN < FFTSize {
		return append([]int16(nil), m.ring[:m.ringN]...)
	}
	out := make([]int16, FFTSize)
	copy(out, m.ring[m.ringPos:])
	copy(out[FFTSize-m.ringPos:], m.ring[:m.ringPos])
	return out
}

func (m *Monitor) buildStatus() StatusEvent {
	snap := Snapshot{State: "DISC"}
	if m.src != nil {
		snap = m.src.TelemetrySnapshot()
		if snap.State == "" {
			snap.State = "DISC"
		}
	}
	now := time.Now()
	m.mu.Lock()
	defer m.mu.Unlock()
	m.txBytes = pruneRates(m.txBytes, now)
	m.rxBytes = pruneRates(m.rxBytes, now)
	return StatusEvent{
		Type:    "status",
		State:   snap.State,
		PTT:     m.ptt,
		Busy:    m.busy,
		MyCall:  snap.MyCall,
		Remote:  snap.Remote,
		Mode:    snap.Mode,
		SNRdB:   m.snr,
		Quality: snap.Quality,
		RXLevel: round1(m.rxLevel),
		TXBps:   rateBps(m.txBytes),
		RXBps:   rateBps(m.rxBytes),
		TS:      now.UnixMilli(),
	}
}

func (m *Monitor) statusChanged() bool {
	snap := Snapshot{State: "DISC"}
	if m.src != nil {
		snap = m.src.TelemetrySnapshot()
		if snap.State == "" {
			snap.State = "DISC"
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.haveLast {
		return true
	}
	return m.last.State != snap.State ||
		m.last.PTT != m.ptt ||
		m.last.Busy != m.busy ||
		m.last.Mode != snap.Mode ||
		m.last.Remote != snap.Remote ||
		m.last.Quality != snap.Quality ||
		m.last.MyCall != snap.MyCall ||
		math.Abs(m.last.SNRdB-m.snr) >= 0.1
}

func pruneRates(in []rateSample, now time.Time) []rateSample {
	cut := now.Add(-rateWindow)
	i := 0
	for i < len(in) && in[i].at.Before(cut) {
		i++
	}
	if i == 0 {
		return in
	}
	return append([]rateSample(nil), in[i:]...)
}

func rateBps(in []rateSample) int {
	n := 0
	for _, s := range in {
		n += s.bytes
	}
	return n * 8
}
