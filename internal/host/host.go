// Package host implements the ARDOP TCP host interface on the command port
// (default 8515) and data port (command port + 1).
package host

import (
	"bufio"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/e14tech/gardop/internal/rig"
)

const (
	DefaultCommandPort = 8515
	VersionString      = "gardop_0.3.0"
)

// Modem is the live ARQ and audio hook. A nil modem leaves the host in
// command-only mode (v0.1 compatibility).
type Modem interface {
	Start(ctx context.Context) error
	Stop() error
	SendID() error
	Ping(target string, repeats int) error
	ARQCall(target string, repeats int) error
	Abort() error
	Disconnect() error
	Enqueue(data []byte)
	PendingOut() int
	SetListen(bool)
	SetCallsign(call, grid string, aux []string)
	SetBandwidth(string)
	SetTimeout(int)
	SetProtocol(string)
	State() string
}

// Config controls the host server.
type Config struct {
	Host        string
	CommandPort int
	Callsign    string
	Grid        string
	Rig         rig.Controller
	Modem       Modem
}

// Server is a drop-in ARDOP TCP host.
type Server struct {
	cfg Config

	mu        sync.Mutex
	cmdLn     net.Listener
	dataLn    net.Listener
	clients   map[net.Conn]struct{}
	cmdConns  map[net.Conn]struct{}
	dataConns map[net.Conn]struct{}
	closed    bool
	wg        sync.WaitGroup
	cancel    context.CancelFunc
	ctx       context.Context

	state       string
	protocol    string
	mycall      string
	myaux       []string
	grid        string
	arqbw       string
	arqtimeout  int
	listen      bool
	cwid        string
	drive       int
	squelch     int
	busydet     int
	debuglog    bool
	codec       bool
	buffer      []byte
	initialized bool
}

// New returns a host server. CommandPort 0 selects an ephemeral port for tests.
func New(cfg Config) *Server {
	if cfg.CommandPort == 0 {
		cfg.CommandPort = DefaultCommandPort
	}
	if cfg.Rig == nil {
		cfg.Rig = &rig.Noop{}
	}
	s := &Server{
		cfg:        cfg,
		clients:    make(map[net.Conn]struct{}),
		cmdConns:   make(map[net.Conn]struct{}),
		dataConns:  make(map[net.Conn]struct{}),
		state:      "DISC",
		protocol:   "ARQ",
		mycall:     strings.ToUpper(cfg.Callsign),
		grid:       strings.ToUpper(cfg.Grid),
		arqbw:      "2000MAX",
		arqtimeout: 120,
		listen:     true,
		cwid:       "FALSE",
		drive:      100,
		squelch:    5,
		busydet:    5,
		codec:      true,
	}
	return s
}

// SetModem attaches a live modem after New and before ListenAndServe.
func (s *Server) SetModem(m Modem) {
	s.mu.Lock()
	s.cfg.Modem = m
	s.mu.Unlock()
}

// CommandAddr returns the bound command listen address.
func (s *Server) CommandAddr() net.Addr {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cmdLn == nil {
		return nil
	}
	return s.cmdLn.Addr()
}

// DataAddr returns the bound data listen address.
func (s *Server) DataAddr() net.Addr {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.dataLn == nil {
		return nil
	}
	return s.dataLn.Addr()
}

// ListenAndServe binds both ports and serves until Close.
func (s *Server) ListenAndServe() error {
	host := s.cfg.Host
	if host == "" {
		host = "0.0.0.0"
	}
	cmdPort := s.cfg.CommandPort
	cmdLn, err := net.Listen("tcp", net.JoinHostPort(host, strconv.Itoa(cmdPort)))
	if err != nil {
		return err
	}
	dataPort := cmdPort + 1
	if tcp, ok := cmdLn.Addr().(*net.TCPAddr); ok && cmdPort == 0 {
		dataPort = tcp.Port + 1
	}
	// If CommandPort was 0, Listen picked an ephemeral port; data is that+1
	// only when we bound a specific port. For port 0 tests, bind data to 0 too
	// and report both addresses.
	dataAddr := net.JoinHostPort(host, strconv.Itoa(dataPort))
	if cmdPort == 0 {
		dataAddr = net.JoinHostPort(host, "0")
	}
	dataLn, err := net.Listen("tcp", dataAddr)
	if err != nil {
		_ = cmdLn.Close()
		return err
	}

	ctx, cancel := context.WithCancel(context.Background())
	s.mu.Lock()
	s.cmdLn = cmdLn
	s.dataLn = dataLn
	s.ctx = ctx
	s.cancel = cancel
	s.mu.Unlock()

	s.wg.Add(2)
	go s.acceptLoop(cmdLn, s.serveCommand)
	go s.acceptLoop(dataLn, s.serveData)
	if s.cfg.Modem != nil {
		if err := s.cfg.Modem.Start(ctx); err != nil {
			cancel()
			_ = cmdLn.Close()
			_ = dataLn.Close()
			return err
		}
	}
	return nil
}

// Close shuts down listeners and client connections.
func (s *Server) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	if s.cancel != nil {
		s.cancel()
	}
	cmdLn, dataLn := s.cmdLn, s.dataLn
	clients := make([]net.Conn, 0, len(s.clients))
	for c := range s.clients {
		clients = append(clients, c)
	}
	s.mu.Unlock()

	if cmdLn != nil {
		_ = cmdLn.Close()
	}
	if dataLn != nil {
		_ = dataLn.Close()
	}
	for _, c := range clients {
		_ = c.Close()
	}
	if s.cfg.Modem != nil {
		_ = s.cfg.Modem.Stop()
	}
	if s.cfg.Rig != nil {
		_ = s.cfg.Rig.SetPTT(context.Background(), false)
	}
	done := make(chan struct{})
	go func() {
		s.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
	}
	return nil
}

func (s *Server) acceptLoop(ln net.Listener, serve func(net.Conn)) {
	defer s.wg.Done()
	for {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			_ = conn.Close()
			return
		}
		s.clients[conn] = struct{}{}
		s.mu.Unlock()
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			defer func() {
				s.mu.Lock()
				delete(s.clients, conn)
				s.mu.Unlock()
				_ = conn.Close()
			}()
			serve(conn)
		}()
	}
}

func (s *Server) serveCommand(conn net.Conn) {
	s.mu.Lock()
	s.cmdConns[conn] = struct{}{}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.cmdConns, conn)
		s.mu.Unlock()
	}()
	rd := bufio.NewReader(conn)
	for {
		line, err := rd.ReadString('\r')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		if strings.TrimSpace(line) == "" {
			continue
		}
		replies, closeAfter := s.handleCommand(line)
		for _, reply := range replies {
			if _, err := io.WriteString(conn, reply+"\r"); err != nil {
				return
			}
		}
		if closeAfter {
			go func() { _ = s.Close() }()
			return
		}
	}
}

func (s *Server) serveData(conn net.Conn) {
	s.mu.Lock()
	s.dataConns[conn] = struct{}{}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.dataConns, conn)
		s.mu.Unlock()
	}()
	for {
		var hdr [2]byte
		if _, err := io.ReadFull(conn, hdr[:]); err != nil {
			return
		}
		n := int(binary.BigEndian.Uint16(hdr[:]))
		if n < 0 || n > 65535 {
			return
		}
		buf := make([]byte, n)
		if n > 0 {
			if _, err := io.ReadFull(conn, buf); err != nil {
				return
			}
		}
		payload := buf
		if len(payload) >= 3 {
			tag := string(payload[:3])
			if tag == "ARQ" || tag == "FEC" || tag == "ERR" || tag == "IDF" {
				payload = payload[3:]
			}
		}
		s.mu.Lock()
		s.buffer = append(s.buffer, payload...)
		nbuf := len(s.buffer)
		modem := s.cfg.Modem
		s.mu.Unlock()
		if modem != nil {
			modem.Enqueue(payload)
			nbuf = modem.PendingOut()
			s.mu.Lock()
			s.buffer = s.buffer[:0]
			s.mu.Unlock()
		}
		s.broadcast(fmt.Sprintf("BUFFER %d", nbuf))
	}
}

func (s *Server) handleCommand(line string) ([]string, bool) {
	cmd, arg, _ := strings.Cut(strings.TrimSpace(line), " ")
	cmd = strings.ToUpper(cmd)
	arg = strings.TrimSpace(arg)

	switch cmd {
	case "INITIALIZE":
		s.mu.Lock()
		s.buffer = nil
		s.initialized = true
		s.state = "DISC"
		s.mu.Unlock()
		return []string{"INITIALIZE"}, false
	case "VERSION":
		return []string{"VERSION " + VersionString}, false
	case "MYCALL":
		replies := s.getSetString("MYCALL", arg, &s.mycall, true)
		s.syncModemIdentity()
		return replies, false
	case "MYAUX":
		s.mu.Lock()
		if arg == "" {
			reply := "MYAUX " + strings.Join(s.myaux, ",")
			s.mu.Unlock()
			return []string{reply}, false
		}
		parts := strings.Split(arg, ",")
		s.myaux = s.myaux[:0]
		for _, p := range parts {
			p = strings.ToUpper(strings.TrimSpace(p))
			if p != "" {
				s.myaux = append(s.myaux, p)
			}
		}
		reply := "MYAUX now " + strings.Join(s.myaux, ",")
		s.mu.Unlock()
		s.syncModemIdentity()
		return []string{reply}, false
	case "GRIDSQUARE":
		replies := s.getSetString("GRIDSQUARE", arg, &s.grid, true)
		s.syncModemIdentity()
		return replies, false
	case "ARQBW":
		replies := s.handleARQBW(arg)
		s.mu.Lock()
		bw := s.arqbw
		s.mu.Unlock()
		if s.cfg.Modem != nil && arg != "" {
			s.cfg.Modem.SetBandwidth(bw)
		}
		return replies, false
	case "ARQTIMEOUT":
		replies := s.handleARQTimeout(arg)
		s.mu.Lock()
		to := s.arqtimeout
		s.mu.Unlock()
		if s.cfg.Modem != nil && arg != "" {
			s.cfg.Modem.SetTimeout(to)
		}
		return replies, false
	case "PROTOCOLMODE":
		replies := s.handleProtocol(arg)
		s.mu.Lock()
		proto := s.protocol
		s.mu.Unlock()
		if s.cfg.Modem != nil && arg != "" {
			s.cfg.Modem.SetProtocol(proto)
		}
		return replies, false
	case "LISTEN":
		replies := s.handleBool("LISTEN", arg, &s.listen)
		s.mu.Lock()
		listen := s.listen
		s.mu.Unlock()
		if s.cfg.Modem != nil && arg != "" {
			s.cfg.Modem.SetListen(listen)
		}
		return replies, false
	case "ARQCALL":
		return s.handleARQCall(arg), false
	case "PING":
		return s.handlePing(arg), false
	case "SENDID":
		s.mu.Lock()
		mycall := s.mycall
		s.mu.Unlock()
		if mycall == "" {
			return []string{"FAULT MYCALL not set"}, false
		}
		if s.cfg.Modem != nil {
			_ = s.cfg.Modem.SendID()
		}
		return []string{"SENDID"}, false
	case "ABORT", "DD":
		s.mu.Lock()
		s.buffer = nil
		s.state = "DISC"
		s.mu.Unlock()
		if s.cfg.Modem != nil {
			_ = s.cfg.Modem.Abort()
		}
		_ = s.cfg.Rig.SetPTT(context.Background(), false)
		return []string{"ABORT", "NEWSTATE DISC", "DISCONNECTED"}, false
	case "CLOSE":
		return []string{"CLOSE"}, true
	case "STATE":
		s.mu.Lock()
		st := s.state
		modem := s.cfg.Modem
		s.mu.Unlock()
		if modem != nil {
			st = modem.State()
		}
		return []string{"STATE " + st}, false
	case "BUFFER":
		s.mu.Lock()
		n := len(s.buffer)
		modem := s.cfg.Modem
		s.mu.Unlock()
		if modem != nil {
			n = modem.PendingOut()
		}
		return []string{fmt.Sprintf("BUFFER %d", n)}, false
	case "CWID":
		return s.handleCWID(arg), false
	case "DRIVELEVEL":
		return s.handleInt("DRIVELEVEL", arg, &s.drive, 0, 100), false
	case "SQUELCH":
		return s.handleInt("SQUELCH", arg, &s.squelch, 1, 10), false
	case "BUSYDET":
		return s.handleInt("BUSYDET", arg, &s.busydet, 0, 9), false
	case "DEBUGLOG":
		return s.handleBool("DEBUGLOG", arg, &s.debuglog), false
	case "CODEC":
		replies := s.handleCodec(arg)
		return replies, false
	case "DISCONNECT":
		s.mu.Lock()
		st := s.state
		s.mu.Unlock()
		if st == "DISC" || st == "OFFLINE" {
			return []string{"DISCONNECT IGNORED"}, false
		}
		if s.cfg.Modem != nil {
			_ = s.cfg.Modem.Disconnect()
			return []string{"DISCONNECT NOW TRUE"}, false
		}
		s.setState("DISC")
		return []string{"DISCONNECT NOW TRUE", "NEWSTATE DISC", "DISCONNECTED"}, false
	default:
		return []string{"FAULT Syntax Err: " + cmd}, false
	}
}

func (s *Server) getSetString(name, arg string, field *string, upper bool) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if arg == "" {
		return []string{name + " " + *field}
	}
	if upper {
		arg = strings.ToUpper(arg)
	}
	*field = arg
	return []string{name + " now " + arg}
}

func (s *Server) handleARQBW(arg string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if arg == "" {
		return []string{"ARQBW " + s.arqbw}
	}
	arg = strings.ToUpper(arg)
	switch arg {
	case "200MAX", "500MAX", "1000MAX", "2000MAX", "200FORCED", "500FORCED", "1000FORCED", "2000FORCED",
		"200", "500", "1000", "2000":
		if !strings.HasSuffix(arg, "MAX") && !strings.HasSuffix(arg, "FORCED") {
			arg += "MAX"
		}
		s.arqbw = arg
		return []string{"ARQBW now " + s.arqbw}
	default:
		return []string{"FAULT Syntax Err: ARQBW " + arg}
	}
}

func (s *Server) handleARQTimeout(arg string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if arg == "" {
		return []string{fmt.Sprintf("ARQTIMEOUT %d", s.arqtimeout)}
	}
	n, err := strconv.Atoi(arg)
	if err != nil || n < 30 || n > 240 {
		return []string{"FAULT Syntax Err: ARQTIMEOUT " + arg}
	}
	s.arqtimeout = n
	return []string{fmt.Sprintf("ARQTIMEOUT now %d", n)}
}

func (s *Server) handleProtocol(arg string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if arg == "" {
		return []string{"PROTOCOLMODE " + s.protocol}
	}
	arg = strings.ToUpper(arg)
	if arg != "ARQ" && arg != "FEC" && arg != "RXO" {
		return []string{"FAULT Syntax Err: PROTOCOLMODE " + arg}
	}
	s.protocol = arg
	s.state = "DISC"
	return []string{"PROTOCOLMODE now " + arg}
}

func (s *Server) handleBool(name, arg string, field *bool) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if arg == "" {
		return []string{fmt.Sprintf("%s %s", name, boolWord(*field))}
	}
	v, ok := parseBool(arg)
	if !ok {
		return []string{"FAULT Syntax Err: " + name + " " + arg}
	}
	*field = v
	return []string{fmt.Sprintf("%s now %s", name, boolWord(v))}
}

func (s *Server) handleInt(name, arg string, field *int, lo, hi int) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if arg == "" {
		return []string{fmt.Sprintf("%s %d", name, *field)}
	}
	n, err := strconv.Atoi(arg)
	if err != nil || n < lo || n > hi {
		return []string{"FAULT Syntax Err: " + name + " " + arg}
	}
	*field = n
	return []string{fmt.Sprintf("%s now %d", name, n)}
}

func (s *Server) handleCWID(arg string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if arg == "" {
		return []string{"CWID " + s.cwid}
	}
	arg = strings.ToUpper(arg)
	if arg != "TRUE" && arg != "FALSE" && arg != "ONOFF" {
		return []string{"FAULT Syntax Err: CWID " + arg}
	}
	s.cwid = arg
	return []string{"CWID now " + arg}
}

func (s *Server) handleCodec(arg string) []string {
	s.mu.Lock()
	if arg == "" {
		v := s.codec
		s.mu.Unlock()
		return []string{"CODEC " + boolWord(v)}
	}
	v, ok := parseBool(arg)
	if !ok {
		s.mu.Unlock()
		return []string{"FAULT Syntax Err: CODEC " + arg}
	}
	s.codec = v
	if v {
		s.state = "DISC"
	} else {
		s.state = "OFFLINE"
	}
	st := s.state
	s.mu.Unlock()
	if s.cfg.Modem != nil {
		if v {
			_ = s.cfg.Modem.Start(context.Background())
		} else {
			_ = s.cfg.Modem.Stop()
		}
	}
	return []string{"CODEC now " + boolWord(v), "NEWSTATE " + st}
}

func (s *Server) handleARQCall(arg string) []string {
	fields := strings.Fields(arg)
	if len(fields) < 1 {
		return []string{"FAULT Syntax Err: ARQCALL"}
	}
	s.mu.Lock()
	mycall := s.mycall
	proto := s.protocol
	s.mu.Unlock()
	if mycall == "" {
		return []string{"FAULT MYCALL not set"}
	}
	if proto != "ARQ" {
		return []string{"FAULT Not from mode " + proto}
	}
	target := strings.ToUpper(fields[0])
	repeats := 5
	if len(fields) > 1 {
		if n, err := strconv.Atoi(fields[1]); err == nil {
			repeats = n
		}
	}
	if s.cfg.Modem != nil {
		_ = s.cfg.Modem.ARQCall(target, repeats)
	}
	return []string{fmt.Sprintf("ARQCALL %s %d", target, repeats), "PENDING"}
}

func (s *Server) handlePing(arg string) []string {
	fields := strings.Fields(arg)
	if len(fields) < 1 {
		return []string{"FAULT Syntax Err: PING"}
	}
	s.mu.Lock()
	mycall := s.mycall
	s.mu.Unlock()
	if mycall == "" {
		return []string{"FAULT MYCALL not set"}
	}
	target := strings.ToUpper(fields[0])
	repeats := 1
	if len(fields) > 1 {
		if n, err := strconv.Atoi(fields[1]); err == nil {
			repeats = n
		}
	}
	if s.cfg.Modem != nil {
		_ = s.cfg.Modem.Ping(target, repeats)
	}
	return []string{fmt.Sprintf("PING %s %d", target, repeats)}
}

func (s *Server) setState(st string) {
	s.mu.Lock()
	s.state = st
	s.mu.Unlock()
}

func (s *Server) broadcast(msg string) {
	s.mu.Lock()
	clients := make([]net.Conn, 0, len(s.cmdConns))
	for c := range s.cmdConns {
		clients = append(clients, c)
	}
	s.mu.Unlock()
	for _, c := range clients {
		_ = c.SetWriteDeadline(time.Now().Add(10 * time.Second))
		_, _ = io.WriteString(c, msg+"\r")
		_ = c.SetWriteDeadline(time.Time{})
	}
}

// Notify sends an asynchronous host message to every connected command client.
func (s *Server) Notify(msg string) {
	if strings.HasPrefix(msg, "NEWSTATE ") {
		s.setState(strings.TrimPrefix(msg, "NEWSTATE "))
	}
	s.broadcast(msg)
}

// Deliver writes a tagged payload to every connected data client.
func (s *Server) Deliver(tag string, payload []byte) {
	if tag == "" {
		tag = "ARQ"
	}
	body := append([]byte(tag), payload...)
	var hdr [2]byte
	binary.BigEndian.PutUint16(hdr[:], uint16(len(body)))
	frame := append(hdr[:], body...)
	s.mu.Lock()
	conns := make([]net.Conn, 0, len(s.dataConns))
	for c := range s.dataConns {
		conns = append(conns, c)
	}
	s.mu.Unlock()
	for _, c := range conns {
		_ = c.SetWriteDeadline(time.Now().Add(2 * time.Second))
		_, _ = c.Write(frame)
	}
}

func (s *Server) syncModemIdentity() {
	if s.cfg.Modem == nil {
		return
	}
	s.mu.Lock()
	call, grid := s.mycall, s.grid
	aux := append([]string(nil), s.myaux...)
	s.mu.Unlock()
	s.cfg.Modem.SetCallsign(call, grid, aux)
}

// SetPTT updates the rig and notifies the host.
func (s *Server) SetPTT(on bool) error {
	if err := s.cfg.Rig.SetPTT(context.Background(), on); err != nil {
		return err
	}
	s.broadcast("PTT " + boolWord(on))
	return nil
}

func boolWord(v bool) string {
	if v {
		return "TRUE"
	}
	return "FALSE"
}

func parseBool(s string) (bool, bool) {
	switch strings.ToUpper(strings.TrimSpace(s)) {
	case "TRUE", "1", "ON", "YES":
		return true, true
	case "FALSE", "0", "OFF", "NO":
		return false, true
	default:
		return false, false
	}
}
