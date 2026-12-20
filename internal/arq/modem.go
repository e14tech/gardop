package arq

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/e14tech/gardop/internal/audio"
	"github.com/e14tech/gardop/internal/frame"
	"github.com/e14tech/gardop/internal/rig"
	"github.com/e14tech/gardop/internal/status"
)

// HostSink is the host-protocol callback used by Modem.
type HostSink interface {
	Notify(msg string)
	Deliver(tag string, payload []byte)
}

// ModemConfig wires audio, PTT, and ARQ timing.
type ModemConfig struct {
	Engine    Config
	Audio     audio.Stream
	Rig       rig.Controller
	Host      HostSink
	TXDelay   time.Duration
	AGCBlank  time.Duration
	PeriodMs  int
	Telemetry *status.Monitor
}

// Modem implements live ARQ over an audio stream and optional rig PTT.
type Modem struct {
	cfg    ModemConfig
	engine *Engine

	mu      sync.Mutex
	cancel  context.CancelFunc
	running bool
	wg      sync.WaitGroup

	blankUntil time.Time
}

// NewModem constructs a host modem around engine, audio, and rig.
func NewModem(cfg ModemConfig) *Modem {
	if cfg.TXDelay <= 0 {
		cfg.TXDelay = 100 * time.Millisecond
	}
	if cfg.AGCBlank <= 0 {
		cfg.AGCBlank = 75 * time.Millisecond
	}
	if cfg.Rig == nil {
		cfg.Rig = &rig.Noop{}
	}
	if cfg.PeriodMs <= 0 {
		cfg.PeriodMs = audio.DefaultPeriodMs
	}
	return &Modem{cfg: cfg, engine: New(cfg.Engine)}
}

// Engine exposes the protocol engine.
func (m *Modem) Engine() *Engine { return m.engine }

func (m *Modem) Start(ctx context.Context) error {
	m.mu.Lock()
	if m.running {
		m.mu.Unlock()
		return nil
	}
	if m.cfg.Audio == nil {
		m.mu.Unlock()
		return fmt.Errorf("arq: audio stream is nil")
	}
	runCtx, cancel := context.WithCancel(ctx)
	m.cancel = cancel
	m.running = true
	m.mu.Unlock()

	m.engine.SetFrameHook(m.onFrame)
	m.wg.Add(2)
	go m.rxLoop(runCtx)
	go m.txLoop(runCtx)
	return nil
}

// TelemetrySnapshot implements status.Source.
func (m *Modem) TelemetrySnapshot() status.Snapshot {
	info := m.engine.TelemetryInfo()
	return status.Snapshot{
		State:   info.State,
		MyCall:  info.Callsign,
		Remote:  info.Remote,
		Mode:    info.Mode,
		Quality: info.Quality,
	}
}

func (m *Modem) onFrame(dir string, typ byte, payload []byte, quality int) {
	if m.cfg.Telemetry == nil {
		return
	}
	name := frame.Name(typ)
	detail := status.FrameDetail(name, payload, quality)
	n := 0
	if frame.IsData(typ) {
		n = len(payload)
	}
	m.cfg.Telemetry.Frame(dir, name, detail, n)
}

func (m *Modem) Stop() error {
	m.mu.Lock()
	if !m.running {
		m.mu.Unlock()
		return nil
	}
	m.running = false
	if m.cancel != nil {
		m.cancel()
	}
	m.mu.Unlock()
	if m.cfg.Audio != nil {
		_ = m.cfg.Audio.Close()
	}
	m.wg.Wait()
	if m.cfg.Rig != nil {
		_ = m.cfg.Rig.SetPTT(context.Background(), false)
	}
	return nil
}

func (m *Modem) SendID() error { return m.engine.SendID() }

func (m *Modem) Ping(target string, repeats int) error {
	return m.engine.Ping(target, repeats)
}

func (m *Modem) ARQCall(target string, repeats int) error {
	return m.engine.Call(target, repeats)
}

func (m *Modem) Abort() error {
	m.engine.Abort()
	return nil
}

func (m *Modem) Disconnect() error {
	m.engine.Disconnect()
	return nil
}

func (m *Modem) Enqueue(data []byte) { m.engine.Queue(data) }

func (m *Modem) PendingOut() int { return m.engine.PendingOut() }

func (m *Modem) SetListen(v bool) { m.engine.SetListen(v) }

func (m *Modem) SetCallsign(call, grid string, aux []string) {
	m.engine.SetCallsign(call, grid, aux)
}

func (m *Modem) SetBandwidth(bw string) { m.engine.SetBandwidth(bw) }

func (m *Modem) SetTimeout(sec int) { m.engine.SetTimeout(sec) }

func (m *Modem) SetProtocol(mode string) { m.engine.SetProtocol(mode) }

func (m *Modem) State() string { return m.engine.State() }

// SetTelemetry attaches an optional NDJSON monitor.
func (m *Modem) SetTelemetry(mon *status.Monitor) {
	m.cfg.Telemetry = mon
}

func (m *Modem) rxLoop(ctx context.Context) {
	defer m.wg.Done()
	period := audio.ClampPeriodMs(m.cfg.PeriodMs)
	buf := make([]int16, audio.SampleRate*period/1000)
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}
		n, err := m.cfg.Audio.Read(buf)
		if err != nil {
			return
		}
		if m.cfg.Telemetry != nil {
			m.cfg.Telemetry.FeedRX(buf[:n])
		}
		m.mu.Lock()
		blank := time.Now().Before(m.blankUntil)
		m.mu.Unlock()
		if blank {
			continue
		}
		m.engine.FeedPCM(buf[:n])
		m.flushHost()
		if m.cfg.Telemetry != nil {
			m.cfg.Telemetry.NotifyChange()
		}
	}
}

func (m *Modem) txLoop(ctx context.Context) {
	defer m.wg.Done()
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			m.engine.Poll(time.Now())
			pcm := m.engine.TakeTX()
			if len(pcm) == 0 {
				m.flushHost()
				if m.cfg.Telemetry != nil {
					m.cfg.Telemetry.NotifyChange()
				}
				continue
			}
			if err := m.transmit(ctx, pcm); err != nil {
				m.notify("FAULT audio transmit: " + err.Error())
			}
			m.flushHost()
			if m.cfg.Telemetry != nil {
				m.cfg.Telemetry.NotifyChange()
			}
		}
	}
}

func (m *Modem) transmit(ctx context.Context, pcm []int16) error {
	if m.cfg.Host != nil {
		m.cfg.Host.Notify("PTT TRUE")
	}
	if m.cfg.Telemetry != nil {
		m.cfg.Telemetry.SetPTT(true)
	}
	if err := m.cfg.Rig.SetPTT(ctx, true); err != nil {
		if m.cfg.Telemetry != nil {
			m.cfg.Telemetry.SetPTT(false)
		}
		return err
	}
	// Lead-in after PTT so the rig is keyed before the two-tone leader.
	if err := sleepCtx(ctx, m.cfg.TXDelay); err != nil {
		_ = m.cfg.Rig.SetPTT(context.Background(), false)
		if m.cfg.Telemetry != nil {
			m.cfg.Telemetry.SetPTT(false)
		}
		return err
	}
	if _, err := m.cfg.Audio.Write(pcm); err != nil {
		_ = m.cfg.Rig.SetPTT(context.Background(), false)
		if m.cfg.Telemetry != nil {
			m.cfg.Telemetry.SetPTT(false)
		}
		return err
	}
	// Drain the playback buffer completely so RS parity/CRC is not clipped.
	if err := m.cfg.Audio.Drain(); err != nil {
		_ = m.cfg.Rig.SetPTT(context.Background(), false)
		if m.cfg.Telemetry != nil {
			m.cfg.Telemetry.SetPTT(false)
		}
		return err
	}
	if err := m.cfg.Rig.SetPTT(ctx, false); err != nil {
		if m.cfg.Telemetry != nil {
			m.cfg.Telemetry.SetPTT(false)
		}
		return err
	}
	if m.cfg.Host != nil {
		m.cfg.Host.Notify("PTT FALSE")
	}
	if m.cfg.Telemetry != nil {
		m.cfg.Telemetry.SetPTT(false)
	}
	m.mu.Lock()
	m.blankUntil = time.Now().Add(m.cfg.AGCBlank)
	m.mu.Unlock()
	return nil
}

func (m *Modem) flushHost() {
	if m.cfg.Host == nil {
		_ = m.engine.DrainEvents()
		return
	}
	for _, ev := range m.engine.DrainEvents() {
		switch ev.Kind {
		case "notify":
			m.cfg.Host.Notify(ev.Text)
		case "data", "id":
			tag := ev.Tag
			if tag == "" {
				tag = "ARQ"
			}
			m.cfg.Host.Deliver(tag, ev.Payload)
		}
	}
}

func (m *Modem) notify(msg string) {
	if m.cfg.Host != nil {
		m.cfg.Host.Notify(msg)
	}
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// Frame helpers used by tests and WAV tools.
func DataFrameType(bw int, quality int, odd bool) byte {
	e := &Engine{bw: bw, quality: quality, avgQuality: quality, odd: odd}
	return e.dataTypeLocked()
}

// DataModes returns the even-frame gearshift ladder for a session bandwidth.
func DataModes(bw int) []byte {
	return append([]byte(nil), dataModesForBW(bw)...)
}

var _ = frame.SampleRate
