// Package arq implements the ARDOP 1 ARQ state machine over 4FSK and PSK/QAM frames.
package arq

import (
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/e14tech/gardop/internal/frame"
)

const (
	StateDISC    = "DISC"
	StateISS     = "ISS"
	StateIRS     = "IRS"
	StateIDLE    = "IDLE"
	StateFECRcv  = "FECRcv"
	StateFECSend = "FECSend"
)

// Config controls one ARQ engine.
type Config struct {
	Callsign     string
	Grid         string
	Aux          []string
	Bandwidth    string
	Listen       bool
	Protocol     string
	LeaderMs     int
	MaxRetries   int
	FrameTimeout time.Duration
	ARQTimeout   time.Duration
}

// Event is a host-facing notification produced by the engine.
type Event struct {
	Kind    string // notify, data, state, id
	Text    string
	Payload []byte
	Tag     string
}

// Engine is a single-station ARDOP ARQ/FEC protocol engine.
type Engine struct {
	mu sync.Mutex

	cfg   Config
	now   time.Time
	state string

	sessionID byte
	remote    string
	bw        int
	odd       bool
	lastOdd   int // -1 unknown, 0 even, 1 odd
	quality   int

	modeIdx    int
	ackCtr     int
	nakCtr     int
	avgQuality int
	modeWorked [16]int
	modeTried  [16]int
	shiftUp    int
	shiftDn    int

	outbox []byte
	inbox  []Event

	pending     []int16
	txQueue     [][]int16
	lastTX      []int16
	lastEnc     frame.Encoded
	awaiting    bool
	retries     int
	deadline    time.Time
	idleSince   time.Time
	callTarget  string
	callRepeats int
	calling     bool
	answering   bool
	confirming  bool
	discSent    bool
	connected   bool
	fecMode     bool

	decoder *frame.StreamDecoder
	decMu   sync.Mutex

	frameHook func(dir string, typ byte, payload []byte, quality int)
}

// TelemetryInfo is a lock-safe snapshot of protocol fields used by NDJSON status.
type TelemetryInfo struct {
	State    string
	Callsign string
	Remote   string
	Mode     string
	Quality  int
}

// New returns an engine in DISC.
func New(cfg Config) *Engine {
	if cfg.LeaderMs <= 0 {
		cfg.LeaderMs = frame.DefaultLeaderMs
	}
	if cfg.MaxRetries <= 0 {
		cfg.MaxRetries = 10
	}
	if cfg.FrameTimeout <= 0 {
		cfg.FrameTimeout = 3 * time.Second
	}
	if cfg.ARQTimeout <= 0 {
		cfg.ARQTimeout = 120 * time.Second
	}
	if cfg.Bandwidth == "" {
		cfg.Bandwidth = "2000MAX"
	}
	if cfg.Protocol == "" {
		cfg.Protocol = "ARQ"
	}
	cfg.Callsign = canonicalCallsign(cfg.Callsign)
	cfg.Grid = strings.ToUpper(strings.TrimSpace(cfg.Grid))
	cfg.Aux = canonicalAux(cfg.Aux)
	e := &Engine{
		cfg:     cfg,
		now:     time.Now(),
		state:   StateDISC,
		lastOdd: -1,
		quality: 90,
		decoder: frame.NewStreamDecoder(),
		bw:      parseBW(cfg.Bandwidth),
	}
	e.fecMode = strings.EqualFold(cfg.Protocol, "FEC")
	if !cfg.Listen {
		// Default to answering unless the host later issues LISTEN FALSE.
		e.cfg.Listen = true
	}
	return e
}

// SetNow overrides the engine clock (tests).
func (e *Engine) SetNow(t time.Time) {
	e.mu.Lock()
	e.now = t
	e.mu.Unlock()
}

// State returns the host-visible protocol state.
func (e *Engine) State() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.state
}

// SetFrameHook registers a callback for transmitted and decoded frames.
// The hook must not call back into Engine methods that take e.mu.
func (e *Engine) SetFrameHook(h func(dir string, typ byte, payload []byte, quality int)) {
	e.mu.Lock()
	e.frameHook = h
	e.mu.Unlock()
}

// TelemetryInfo returns the current protocol snapshot for status monitors.
func (e *Engine) TelemetryInfo() TelemetryInfo {
	e.mu.Lock()
	defer e.mu.Unlock()
	info := TelemetryInfo{
		State:    e.state,
		Callsign: e.cfg.Callsign,
		Remote:   e.remote,
		Quality:  e.quality,
	}
	if e.state == StateDISC && !e.calling && !e.answering && !e.confirming {
		info.Remote = ""
		info.Mode = ""
		return info
	}
	modes := dataModesForBW(e.bw)
	idx := e.modeIdx
	if idx < 0 {
		idx = 0
	}
	if idx >= len(modes) {
		idx = len(modes) - 1
	}
	info.Mode = frame.Name(modes[idx])
	return info
}

// SetListen enables or disables answering ConReq/Ping.
func (e *Engine) SetListen(v bool) {
	e.mu.Lock()
	e.cfg.Listen = v
	e.mu.Unlock()
}

// SetCallsign updates MYCALL / grid / aux.
func (e *Engine) SetCallsign(call, grid string, aux []string) {
	e.mu.Lock()
	e.cfg.Callsign = canonicalCallsign(call)
	e.cfg.Grid = strings.ToUpper(strings.TrimSpace(grid))
	e.cfg.Aux = canonicalAux(aux)
	e.mu.Unlock()
}

// SetBandwidth updates ARQBW.
func (e *Engine) SetBandwidth(bw string) {
	e.mu.Lock()
	e.cfg.Bandwidth = strings.ToUpper(bw)
	e.bw = parseBW(e.cfg.Bandwidth)
	e.mu.Unlock()
}

// SetTimeout updates ARQTIMEOUT seconds.
func (e *Engine) SetTimeout(sec int) {
	e.mu.Lock()
	if sec >= 30 {
		e.cfg.ARQTimeout = time.Duration(sec) * time.Second
	}
	e.mu.Unlock()
}

// SetProtocol updates PROTOCOLMODE.
func (e *Engine) SetProtocol(mode string) {
	e.mu.Lock()
	e.cfg.Protocol = strings.ToUpper(mode)
	e.fecMode = e.cfg.Protocol == "FEC"
	e.mu.Unlock()
}

// Queue appends host payload bytes for transmission.
func (e *Engine) Queue(p []byte) {
	e.mu.Lock()
	e.outbox = append(e.outbox, p...)
	e.mu.Unlock()
}

// PendingOut is the unsent host byte count.
func (e *Engine) PendingOut() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.outbox)
}

// Call starts an ARQ connect to target.
func (e *Engine) Call(target string, repeats int) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.cfg.Callsign == "" {
		return fmt.Errorf("arq: MYCALL not set")
	}
	target = canonicalCallsign(target)
	if !frame.ValidCallsign(e.cfg.Callsign) || !frame.ValidCallsign(target) {
		return fmt.Errorf("arq: invalid callsign")
	}
	if repeats < 2 {
		repeats = 2
	}
	if repeats > 15 {
		repeats = 15
	}
	e.callTarget = target
	e.callRepeats = repeats
	e.calling = true
	e.remote = target
	e.sessionID = frame.SessionID(e.cfg.Callsign, target)
	e.retries = 0
	e.sendIDLocked()
	e.sendConReqLocked()
	e.noteLocked("PENDING")
	e.noteLocked("TARGET " + target)
	return nil
}

// Ping sends a Ping frame.
func (e *Engine) Ping(target string, repeats int) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.cfg.Callsign == "" {
		return fmt.Errorf("arq: MYCALL not set")
	}
	if repeats < 1 {
		repeats = 1
	}
	enc, err := frame.EncodePing(e.cfg.Callsign, canonicalCallsign(target))
	if err != nil {
		return err
	}
	e.callRepeats = repeats
	e.queueEncLocked(enc, true)
	return nil
}

// SendID transmits an IDFrame.
func (e *Engine) SendID() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.cfg.Callsign == "" {
		return fmt.Errorf("arq: MYCALL not set")
	}
	e.sendIDLocked()
	return nil
}

// Disconnect starts a graceful DISC/END teardown.
func (e *Engine) Disconnect() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.state == StateDISC {
		return
	}
	e.sendControlLocked(0x29, true)
	e.discSent = true
}

// Abort drops the session immediately.
func (e *Engine) Abort() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.pending = nil
	e.txQueue = nil
	e.resetLocked(true)
}

// FECSend transmits queued data as unconnected FEC frames.
func (e *Engine) FECSend() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.setStateLocked(StateFECSend)
	e.sendFECLocked()
}

// FeedPCM demodulates streaming audio and advances the protocol.
func (e *Engine) FeedPCM(samples []int16) {
	// Decode outside the protocol lock so a long PSK/QAM search cannot
	// stall Poll, TakeTX, or host DISCONNECT.
	e.decMu.Lock()
	frames, failed := e.decoder.FeedFrames(samples)
	e.decMu.Unlock()

	e.mu.Lock()
	defer e.mu.Unlock()
	for _, dec := range frames {
		e.onDecodedLocked(dec)
	}
	for _, dec := range failed {
		if frame.IsData(dec.Type) {
			e.handleBadFrameLocked(dec.SessionID)
		}
	}
}

// FeedDecoded injects an already-demodulated frame (tests).
func (e *Engine) FeedDecoded(dec frame.Decoded) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.onDecodedLocked(dec)
}

// Poll handles timeouts and queued transmissions.
func (e *Engine) Poll(now time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.now = now
	if e.pending != nil || len(e.txQueue) > 0 {
		return
	}
	if e.awaiting && !e.deadline.IsZero() && now.After(e.deadline) {
		e.onTimeoutLocked()
		return
	}
	if e.connected && !e.idleSince.IsZero() && now.Sub(e.idleSince) > e.cfg.ARQTimeout {
		e.noteLocked("STATUS ARQ Timeout from Protocol State: " + e.state)
		e.sendControlLocked(0x29, true)
		e.discSent = true
		return
	}
	e.maybeSendLocked()
}

// TakeTX returns the next PCM burst to transmit, if any.
func (e *Engine) TakeTX() []int16 {
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.pending) == 0 {
		return nil
	}
	pcm := e.pending
	e.pending = nil
	if len(e.txQueue) > 0 {
		e.pending = e.txQueue[0]
		e.txQueue = e.txQueue[1:]
	}
	if e.awaiting {
		// Start the reply timer when audio actually leaves, not when it was queued.
		e.deadline = e.now.Add(e.timeoutFor(pcm))
	}
	return pcm
}

// DrainEvents returns and clears host events.
func (e *Engine) DrainEvents() []Event {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := e.inbox
	e.inbox = nil
	return out
}

func (e *Engine) onTimeoutLocked() {
	e.retries++
	if e.retries > e.cfg.MaxRetries {
		if e.calling {
			e.noteLocked("STATUS CONNECT TO " + e.callTarget + " FAILED!")
		} else if e.discSent {
			e.noteLocked("STATUS END NOT RECEIVED CLOSING ARQ SESSION WITH " + e.remote)
		}
		e.resetLocked(true)
		return
	}
	if e.connected && e.lastEnc.Type != 0 && frame.IsData(e.lastEnc.Type) {
		e.nakCtr++
		e.ackCtr = 0
		e.gearshiftLocked()
		if e.modeShiftedLocked() {
			e.sendDataLocked()
			return
		}
	}
	if len(e.lastTX) > 0 {
		e.pending = append([]int16(nil), e.lastTX...)
		e.deadline = e.now.Add(e.timeoutFor(e.lastTX))
	}
}

func (e *Engine) maybeSendLocked() {
	if e.pending != nil || len(e.txQueue) > 0 || e.awaiting {
		return
	}
	switch e.state {
	case StateISS:
		if len(e.outbox) > 0 {
			e.sendDataLocked()
			return
		}
		e.sendControlLocked(0x24, true) // IDLE
		e.setStateLocked(StateIDLE)
	case StateIDLE:
		if len(e.outbox) > 0 {
			e.setStateLocked(StateISS)
			e.sendDataLocked()
			return
		}
		if e.idleSince.IsZero() || e.now.Sub(e.idleSince) > 2*time.Second {
			e.sendControlLocked(0x24, true)
		}
	case StateFECSend:
		e.sendFECLocked()
	}
}

func (e *Engine) onDecodedLocked(dec frame.Decoded) {
	info, ok := frame.Lookup(dec.Type)
	if !ok {
		return
	}
	if dec.Quality > 0 {
		e.quality = dec.Quality
	}
	e.emitFrameLocked("rx", dec.Type, dec.Payload, dec.Quality)
	switch info.Kind {
	case frame.KindID:
		e.onIDLocked(dec)
	case frame.KindPing:
		e.onPingLocked(dec, info)
	case frame.KindConnect:
		e.onConnectLocked(dec, info)
	case frame.KindControl:
		e.onControlLocked(dec, info)
	case frame.KindDataACK:
		e.onACKLocked(dec)
	case frame.KindDataNAK:
		e.onNAKLocked(dec)
	case frame.KindData:
		e.onDataLocked(dec, info)
	}
}

func (e *Engine) onIDLocked(dec frame.Decoded) {
	if len(dec.Payload) >= 12 {
		call, grid, err := frame.DecodeIDPayload(dec.Payload)
		if err != nil {
			return
		}
		e.inbox = append(e.inbox, Event{Kind: "id", Tag: "IDF", Text: call + " " + grid, Payload: dec.Payload})
		e.noteLocked("STATUS ID " + call)
	}
}

func (e *Engine) onPingLocked(dec frame.Decoded, info frame.Info) {
	if info.Name == "PingAck" {
		e.awaiting = false
		sn, q := 10, dec.Quality
		e.noteLocked(fmt.Sprintf("PINGACK %d %d", sn, q))
		return
	}
	if len(dec.Payload) < 12 {
		return
	}
	caller, target, err := frame.DecodeStationPair(dec.Payload)
	if err != nil {
		return
	}
	e.noteLocked("PENDING")
	e.noteLocked(fmt.Sprintf("PING %s>%s 10 %d", caller, target, dec.Quality))
	if e.state != StateDISC || !e.cfg.Listen || !e.isLocal(target) {
		e.noteLocked("CANCELPENDING")
		return
	}
	e.queueEncLocked(frame.EncodePingAck(10, dec.Quality), false)
	e.noteLocked("PINGREPLY")
}

func (e *Engine) onConnectLocked(dec frame.Decoded, info frame.Info) {
	if strings.HasPrefix(info.Name, "ConReq") {
		e.onConReqLocked(dec, info)
		return
	}
	if strings.HasPrefix(info.Name, "ConAck") {
		e.onConAckLocked(dec, info)
	}
}

func (e *Engine) onConReqLocked(dec frame.Decoded, info frame.Info) {
	if len(dec.Payload) < 12 {
		e.noteLocked("CANCELPENDING")
		return
	}
	caller, target, err := frame.DecodeStationPair(dec.Payload)
	if err != nil {
		e.noteLocked("CANCELPENDING")
		return
	}
	e.noteLocked("PENDING")
	if e.state != StateDISC || !e.cfg.Listen {
		e.noteLocked("CANCELPENDING")
		return
	}
	if !frame.ValidCallsign(caller) || !frame.ValidCallsign(target) || !e.isLocal(target) {
		e.noteLocked("CANCELPENDING")
		return
	}
	pending := frame.SessionID(caller, target)
	reqBW, forced := conReqBW(info.Name)
	neg, ok := e.negotiateBW(reqBW, forced)
	if !ok {
		e.sendControlSIDLocked(0x2E, pending)
		e.noteLocked("REJECTEDBW " + caller)
		return
	}
	e.remote = caller
	e.sessionID = pending
	e.bw = neg
	e.resetGearshiftLocked()
	e.answering = true
	e.calling = false
	ackType := conAckType(neg)
	enc, err := frame.EncodeConAck(ackType, e.sessionID, e.cfg.LeaderMs)
	if err != nil {
		return
	}
	e.queueEncLocked(enc, true)
	e.setStateLocked(StateIRS)
	e.noteLocked("TARGET " + target)
	e.noteLocked(fmt.Sprintf("STATUS ARQ CONNECTION FROM %s: %d HZ", caller, neg))
}

func (e *Engine) onConAckLocked(dec frame.Decoded, info frame.Info) {
	bw := conAckBW(info.Name)
	if e.calling {
		e.awaiting = false
	} else if e.answering && dec.SessionID == e.sessionID {
		e.awaiting = false
	}
	if e.calling {
		if !e.bwCompatible(bw) {
			e.sendIDLocked()
			e.sendControlLocked(0x29, true)
			e.discSent = true
			e.noteLocked("REJECTEDBW " + e.remote)
			return
		}
		e.bw = bw
		e.resetGearshiftLocked()
		e.sessionID = dec.SessionID
		if e.sessionID == 0xFF {
			e.sessionID = frame.SessionID(e.cfg.Callsign, e.remote)
		}
		e.calling = false
		e.confirming = true
		ackType := conAckType(bw)
		enc, err := frame.EncodeConAck(ackType, e.sessionID, leaderFromAck(dec.Payload))
		if err != nil {
			return
		}
		e.queueEncLocked(enc, true)
		return
	}
	if e.answering && dec.SessionID == e.sessionID {
		e.answering = false
		e.connected = true
		e.idleSince = e.now
		e.sendACKLocked(false)
		e.setStateLocked(StateIRS)
		e.noteLocked(fmt.Sprintf("CONNECTED %s %d", e.remote, e.bw))
	}
}

func (e *Engine) onControlLocked(dec frame.Decoded, info frame.Info) {
	if e.connected && dec.SessionID != e.sessionID && !info.SessionFF {
		return
	}
	switch info.Name {
	case "IDLE":
		e.awaiting = false
		e.idleSince = e.now
		if e.state == StateIRS || e.state == StateIDLE {
			if len(e.outbox) > 0 {
				e.setStateLocked(StateISS)
				e.odd = false
				e.lastOdd = -1
				e.sendDataLocked()
				return
			}
			e.sendACKLocked(false)
			e.setStateLocked(StateIDLE)
		}
	case "BREAK":
		e.awaiting = false
		if e.state == StateISS || e.state == StateIDLE {
			e.sendControlLocked(0x24, true)
			e.setStateLocked(StateIRS)
			e.noteLocked("STATUS BREAK received from Protocol State ISS, new state IRS")
		}
	case "DISC":
		sid := e.sessionID
		e.resetLocked(true)
		e.sessionID = sid
		e.sendIDLocked()
		e.sendControlLocked(0x2C, false)
	case "END":
		e.resetLocked(true)
	case "ConRejBusy", "ConRejBW":
		if e.calling && dec.SessionID == e.sessionID {
			remote := e.remote
			e.resetLocked(true)
			if info.Name == "ConRejBusy" {
				e.noteLocked("REJECTEDBUSY " + remote)
			} else {
				e.noteLocked("REJECTEDBW " + remote)
			}
		}
	}
}

func (e *Engine) onACKLocked(dec frame.Decoded) {
	if !e.connected && !e.confirming {
		return
	}
	if dec.SessionID != e.sessionID {
		return
	}
	e.awaiting = false
	e.retries = 0
	e.quality = frame.QualityFromACKNAK(dec.Type)
	if e.confirming {
		e.confirming = false
		e.connected = true
		e.idleSince = e.now
		e.setStateLocked(StateISS)
		e.noteLocked(fmt.Sprintf("CONNECTED %s %d", e.remote, e.bw))
		e.maybeSendLocked()
		return
	}
	if e.state == StateISS {
		if e.lastEnc.Type != 0 && frame.IsData(e.lastEnc.Type) {
			n := len(e.lastEnc.Payload)
			if n > len(e.outbox) {
				n = len(e.outbox)
			}
			e.outbox = e.outbox[n:]
			e.odd = !e.odd
			e.noteLocked(fmt.Sprintf("BUFFER %d", len(e.outbox)))
			e.computeQualityAvgLocked(e.quality)
			e.ackCtr++
			e.nakCtr = 0
			e.gearshiftLocked()
		}
		e.idleSince = e.now
		e.maybeSendLocked()
		return
	}
	if e.state == StateIDLE {
		e.idleSince = e.now
	}
}

func (e *Engine) onNAKLocked(dec frame.Decoded) {
	if dec.SessionID != e.sessionID {
		return
	}
	e.awaiting = false
	e.retries++
	e.quality = frame.QualityFromACKNAK(dec.Type)
	e.computeQualityAvgLocked(e.quality)
	e.nakCtr++
	e.ackCtr = 0
	e.gearshiftLocked()
	if e.retries > e.cfg.MaxRetries {
		e.sendControlLocked(0x29, true)
		e.discSent = true
		return
	}
	if e.lastEnc.Type != 0 && frame.IsData(e.lastEnc.Type) && e.modeShiftedLocked() {
		e.sendDataLocked()
		return
	}
	if len(e.lastTX) > 0 {
		e.pending = append([]int16(nil), e.lastTX...)
		e.awaiting = true
		e.deadline = e.now.Add(e.timeoutFor(e.lastTX))
	}
}

func (e *Engine) onDataLocked(dec frame.Decoded, info frame.Info) {
	if e.state == StateDISC && e.fecMode {
		e.setStateLocked(StateFECRcv)
		if len(dec.Payload) > 0 {
			e.inbox = append(e.inbox, Event{Kind: "data", Tag: "FEC", Payload: dec.Payload})
		}
		e.setStateLocked(StateDISC)
		return
	}
	if !e.connected || dec.SessionID != e.sessionID {
		// Header decoded as data but body may have failed earlier.
		return
	}
	if e.state == StateISS || e.state == StateIDLE {
		// Peer took the channel.
		e.setStateLocked(StateIRS)
	}
	odd := int(dec.Type & 1)
	if e.lastOdd == odd {
		e.sendACKLocked(odd == 1)
		return
	}
	if len(dec.Payload) > 0 {
		e.inbox = append(e.inbox, Event{Kind: "data", Tag: "ARQ", Payload: append([]byte(nil), dec.Payload...)})
	}
	e.lastOdd = odd
	e.idleSince = e.now
	if len(e.outbox) > 0 && e.state == StateIRS {
		e.sendControlLocked(0x23, true) // BREAK
		return
	}
	e.sendACKLocked(odd == 1)
}

// HandleBadFrame is used when a data header was seen but the body failed.
func (e *Engine) HandleBadFrame(session byte) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.handleBadFrameLocked(session)
}

func (e *Engine) handleBadFrameLocked(session byte) {
	if e.connected && session == e.sessionID && (e.state == StateIRS || e.state == StateIDLE) {
		e.sendNAKLocked()
	}
}

func (e *Engine) sendDataLocked() {
	typ := e.dataTypeLocked()
	capn := frame.DataCapacity(typ)
	chunk := e.outbox
	if len(chunk) > capn {
		chunk = chunk[:capn]
	}
	enc, err := frame.EncodeData(typ, e.sessionID, chunk)
	if err != nil {
		return
	}
	e.queueEncLocked(enc, true)
	e.setStateLocked(StateISS)
}

func (e *Engine) sendFECLocked() {
	if len(e.outbox) == 0 {
		e.sendIDLocked()
		e.setStateLocked(StateDISC)
		return
	}
	typ := e.dataTypeLocked()
	capn := frame.DataCapacity(typ)
	chunk := e.outbox
	if len(chunk) > capn {
		chunk = chunk[:capn]
	}
	enc, err := frame.EncodeData(typ, 0xFF, chunk)
	if err != nil {
		return
	}
	e.outbox = e.outbox[len(chunk):]
	e.odd = !e.odd
	e.queueEncLocked(enc, false)
}

func (e *Engine) dataTypeLocked() byte {
	modes := dataModesForBW(e.bw)
	idx := e.modeIdx
	if idx < 0 {
		idx = 0
	}
	if idx >= len(modes) {
		idx = len(modes) - 1
	}
	even := modes[idx]
	if e.odd {
		even |= 1
	}
	return even
}

func dataModesForBW(bw int) []byte {
	switch {
	case bw <= 200:
		return []byte{0x48, 0x42, 0x40, 0x44, 0x46}
	case bw <= 500:
		return []byte{0x48, 0x42, 0x40, 0x50, 0x52, 0x54}
	case bw <= 1000:
		return []byte{0x4C, 0x4A, 0x50, 0x60, 0x62, 0x64}
	default:
		return []byte{0x4C, 0x4A, 0x50, 0x60, 0x70, 0x72, 0x74}
	}
}

func shiftUpThresholds(bw int) []int {
	switch {
	case bw <= 200:
		return []int{82, 84, 84, 85, 0}
	case bw <= 500:
		return []int{80, 84, 84, 75, 79, 0}
	case bw <= 1000:
		return []int{80, 80, 80, 80, 75, 0}
	default:
		return []int{80, 80, 80, 76, 85, 75, 0}
	}
}

func (e *Engine) resetGearshiftLocked() {
	e.modeIdx = 0
	e.ackCtr = 0
	e.nakCtr = 0
	e.avgQuality = 0
	e.modeWorked = [16]int{}
	e.modeTried = [16]int{}
}

func (e *Engine) computeQualityAvgLocked(q int) {
	if e.avgQuality == 0 {
		e.avgQuality = q
		return
	}
	e.avgQuality = int(float64(e.avgQuality)*0.5 + 0.5*float64(q) + 0.5)
}

func (e *Engine) gearshiftLocked() {
	modes := dataModesForBW(e.bw)
	if e.modeIdx < 0 {
		e.modeIdx = 0
	}
	if e.modeIdx >= len(modes) {
		e.modeIdx = len(modes) - 1
	}
	downNAKs := 2
	if e.modeWorked[e.modeIdx] == 0 {
		downNAKs = 1
	}
	if e.ackCtr > 0 {
		e.modeWorked[e.modeIdx]++
	} else if e.nakCtr > 0 {
		// counted by caller
	}
	if e.modeIdx > 0 && e.nakCtr >= downNAKs {
		e.modeIdx--
		e.avgQuality = 0
		e.nakCtr = 0
		e.ackCtr = 0
		e.shiftDn++
		e.noteLocked("STATUS ShiftDown " + frame.Name(modes[e.modeIdx]))
		return
	}
	thresh := shiftUpThresholds(e.bw)
	if e.modeIdx < len(modes)-1 && e.ackCtr >= 2 && e.avgQuality > thresh[e.modeIdx] {
		if len(e.outbox) <= frame.DataCapacity(modes[e.modeIdx]) {
			return
		}
		next := e.modeIdx + 1
		if e.modeTried[next] > 0 && e.modeWorked[next] == 0 && e.ackCtr < 5 {
			return
		}
		e.modeTried[next]++
		e.modeIdx = next
		e.avgQuality = 0
		e.nakCtr = 0
		e.ackCtr = 0
		e.shiftUp++
		e.noteLocked("STATUS ShiftUp " + frame.Name(modes[e.modeIdx]))
	}
}

func (e *Engine) modeShiftedLocked() bool {
	if e.lastEnc.Type == 0 || !frame.IsData(e.lastEnc.Type) {
		return false
	}
	return e.lastEnc.Type&^1 != e.dataTypeLocked()&^1
}

func (e *Engine) sendConReqLocked() {
	typ := conReqType(e.bw, strings.Contains(e.cfg.Bandwidth, "FORCED") || strings.HasSuffix(e.cfg.Bandwidth, "F"))
	enc, err := frame.EncodeConReq(typ, e.cfg.Callsign, e.callTarget)
	if err != nil {
		return
	}
	e.queueEncLocked(enc, true)
}

func (e *Engine) sendIDLocked() {
	enc, err := frame.EncodeID(e.cfg.Callsign, e.cfg.Grid)
	if err != nil {
		return
	}
	e.queueEncLocked(enc, false)
}

func (e *Engine) sendControlLocked(typ byte, await bool) {
	enc, err := frame.EncodeControl(typ, e.sessionID)
	if err != nil {
		return
	}
	e.queueEncLocked(enc, await)
}

func (e *Engine) sendControlSIDLocked(typ, sessionID byte) {
	enc, err := frame.EncodeControl(typ, sessionID)
	if err != nil {
		return
	}
	e.queueEncLocked(enc, false)
}

func (e *Engine) sendACKLocked(odd bool) {
	t := frame.ACKType(e.quality)
	if odd {
		t |= 1
	} else {
		t &^= 1
	}
	e.sendControlLocked(t, false)
}

func (e *Engine) sendNAKLocked() {
	t := frame.NAKType(e.quality)
	e.sendControlLocked(t, false)
}

func (e *Engine) queueEncLocked(enc frame.Encoded, await bool) {
	pcm, err := frame.Modulate(enc, e.cfg.LeaderMs)
	if err != nil {
		return
	}
	// If a burst is already waiting to go out, keep it and append this one
	// only when we are not awaiting a reply. Control replies replace idle.
	if e.pending == nil {
		e.pending = pcm
	} else {
		e.txQueue = append(e.txQueue, pcm)
	}
	e.lastTX = pcm
	e.lastEnc = enc
	e.emitFrameLocked("tx", enc.Type, enc.Payload, 0)
	if await {
		e.awaiting = true
		e.deadline = e.now.Add(e.timeoutFor(pcm))
	}
}

func (e *Engine) emitFrameLocked(dir string, typ byte, payload []byte, quality int) {
	if e.frameHook == nil {
		return
	}
	e.frameHook(dir, typ, append([]byte(nil), payload...), quality)
}

func (e *Engine) timeoutFor(pcm []int16) time.Duration {
	dur := time.Duration(len(pcm)) * time.Second / frame.SampleRate
	return dur + e.cfg.FrameTimeout
}

func (e *Engine) setStateLocked(st string) {
	if e.state == st {
		return
	}
	e.state = st
	e.noteLocked("NEWSTATE " + st)
}

func (e *Engine) noteLocked(msg string) {
	e.inbox = append(e.inbox, Event{Kind: "notify", Text: msg})
}

func (e *Engine) resetLocked(notify bool) {
	was := e.connected || e.calling || e.answering || e.confirming
	remote := e.remote
	e.state = StateDISC
	e.connected = false
	e.calling = false
	e.answering = false
	e.confirming = false
	e.discSent = false
	e.awaiting = false
	e.lastTX = nil
	e.retries = 0
	e.odd = false
	e.lastOdd = -1
	e.resetGearshiftLocked()
	e.outbox = nil
	e.decMu.Lock()
	e.decoder.Reset()
	e.decMu.Unlock()
	if notify {
		e.noteLocked("NEWSTATE DISC")
		if was {
			e.noteLocked("DISCONNECTED")
			if remote != "" {
				e.noteLocked("STATUS ARQ CONNECTION ENDED WITH " + remote)
			}
		}
	}
}

func (e *Engine) isLocal(call string) bool {
	call = canonicalCallsign(call)
	if call == e.cfg.Callsign {
		return true
	}
	for _, a := range e.cfg.Aux {
		if a == call {
			return true
		}
	}
	return false
}

func canonicalCallsign(s string) string {
	if canon, err := frame.CanonicalStationID(s); err == nil {
		return canon
	}
	return strings.ToUpper(strings.TrimSpace(s))
}

func canonicalAux(aux []string) []string {
	if len(aux) == 0 {
		return nil
	}
	out := make([]string, 0, len(aux))
	for _, a := range aux {
		a = canonicalCallsign(a)
		if a != "" {
			out = append(out, a)
		}
	}
	return out
}

func (e *Engine) negotiateBW(req int, forced bool) (int, bool) {
	local := parseBW(e.cfg.Bandwidth)
	localForced := strings.Contains(e.cfg.Bandwidth, "FORCED")
	if localForced {
		if forced && req != local {
			return 0, false
		}
		return local, true
	}
	if forced {
		if req > local {
			return 0, false
		}
		return req, true
	}
	if req < local {
		return req, true
	}
	return local, true
}

func (e *Engine) bwCompatible(bw int) bool {
	local := parseBW(e.cfg.Bandwidth)
	if strings.Contains(e.cfg.Bandwidth, "FORCED") {
		return bw == local
	}
	return bw <= local
}

func parseBW(s string) int {
	s = strings.ToUpper(s)
	switch {
	case strings.Contains(s, "2000"):
		return 2000
	case strings.Contains(s, "1000"):
		return 1000
	case strings.Contains(s, "500"):
		return 500
	case strings.Contains(s, "200"):
		return 200
	default:
		return 2000
	}
}

func conReqType(bw int, forced bool) byte {
	switch bw {
	case 200:
		if forced {
			return 0x35
		}
		return 0x31
	case 500:
		if forced {
			return 0x36
		}
		return 0x32
	case 1000:
		if forced {
			return 0x37
		}
		return 0x33
	default:
		if forced {
			return 0x38
		}
		return 0x34
	}
}

func conAckType(bw int) byte {
	switch bw {
	case 200:
		return 0x39
	case 500:
		return 0x3A
	case 1000:
		return 0x3B
	default:
		return 0x3C
	}
}

func conReqBW(name string) (int, bool) {
	forced := strings.HasSuffix(name, "F")
	switch {
	case strings.Contains(name, "2000"):
		return 2000, forced
	case strings.Contains(name, "1000"):
		return 1000, forced
	case strings.Contains(name, "500"):
		return 500, forced
	case strings.Contains(name, "200"):
		return 200, forced
	default:
		return 2000, forced
	}
}

func conAckBW(name string) int {
	switch {
	case strings.Contains(name, "2000"):
		return 2000
	case strings.Contains(name, "1000"):
		return 1000
	case strings.Contains(name, "500"):
		return 500
	case strings.Contains(name, "200"):
		return 200
	default:
		return 2000
	}
}

func leaderFromAck(payload []byte) int {
	if len(payload) == 0 {
		return frame.DefaultLeaderMs
	}
	ms := int(payload[0]) * 10
	if ms < 100 {
		return frame.DefaultLeaderMs
	}
	return ms
}
