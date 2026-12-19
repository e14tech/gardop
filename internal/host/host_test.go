package host

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"
)

func startTestServer(t *testing.T) *Server {
	t.Helper()
	s := New(Config{Host: "127.0.0.1", CommandPort: 0, Callsign: "N0CALL", Grid: "FN31"})
	// CommandPort 0 is rewritten to 8515 by New; bind ephemeral explicitly.
	s.cfg.CommandPort = 0
	if err := s.ListenAndServe(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	deadline := time.Now().Add(2 * time.Second)
	for s.CommandAddr() == nil && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if s.CommandAddr() == nil {
		t.Fatal("server did not bind")
	}
	return s
}

func dialCmd(t *testing.T, s *Server) (net.Conn, *bufio.Reader) {
	t.Helper()
	conn, err := net.DialTimeout("tcp", s.CommandAddr().String(), 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn, bufio.NewReader(conn)
}

func sendCmd(t *testing.T, conn net.Conn, rd *bufio.Reader, cmd string) string {
	t.Helper()
	if _, err := io.WriteString(conn, cmd+"\r"); err != nil {
		t.Fatal(err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	line, err := rd.ReadString('\r')
	if err != nil {
		t.Fatalf("read reply to %q: %v", cmd, err)
	}
	return strings.TrimRight(line, "\r")
}

func TestWL2KStyleInitSequence(t *testing.T) {
	s := startTestServer(t)
	conn, rd := dialCmd(t, s)

	if got := sendCmd(t, conn, rd, "INITIALIZE"); got != "INITIALIZE" {
		t.Fatalf("INITIALIZE reply %q", got)
	}
	if got := sendCmd(t, conn, rd, "STATE"); got != "STATE DISC" {
		t.Fatalf("STATE reply %q", got)
	}
	if got := sendCmd(t, conn, rd, "PROTOCOLMODE ARQ"); got != "PROTOCOLMODE now ARQ" {
		t.Fatalf("PROTOCOLMODE reply %q", got)
	}
	if got := sendCmd(t, conn, rd, "ARQTIMEOUT 90"); got != "ARQTIMEOUT now 90" {
		t.Fatalf("ARQTIMEOUT reply %q", got)
	}
	if got := sendCmd(t, conn, rd, "LISTEN FALSE"); got != "LISTEN now FALSE" {
		t.Fatalf("LISTEN reply %q", got)
	}
	if got := sendCmd(t, conn, rd, "MYCALL N0CALL"); got != "MYCALL now N0CALL" {
		t.Fatalf("MYCALL reply %q", got)
	}
	if got := sendCmd(t, conn, rd, "GRIDSQUARE FN31"); got != "GRIDSQUARE now FN31" {
		t.Fatalf("GRIDSQUARE reply %q", got)
	}
	if got := sendCmd(t, conn, rd, "VERSION"); !strings.HasPrefix(got, "VERSION ") {
		t.Fatalf("VERSION reply %q", got)
	}
	if got := sendCmd(t, conn, rd, "ARQBW 500MAX"); got != "ARQBW now 500MAX" {
		t.Fatalf("ARQBW reply %q", got)
	}
	if got := sendCmd(t, conn, rd, "BUFFER"); got != "BUFFER 0" {
		t.Fatalf("BUFFER reply %q", got)
	}
}

func TestCoreCommandCoverage(t *testing.T) {
	s := startTestServer(t)
	conn, rd := dialCmd(t, s)
	_ = sendCmd(t, conn, rd, "INITIALIZE")
	_ = sendCmd(t, conn, rd, "MYCALL N0CALL")

	cases := []struct {
		cmd, wantPrefix string
	}{
		{"MYAUX W1AW", "MYAUX now W1AW"},
		{"CWID FALSE", "CWID now FALSE"},
		{"DRIVELEVEL 80", "DRIVELEVEL now 80"},
		{"SQUELCH 4", "SQUELCH now 4"},
		{"BUSYDET 3", "BUSYDET now 3"},
		{"DEBUGLOG TRUE", "DEBUGLOG now TRUE"},
		{"CODEC TRUE", "CODEC now TRUE"},
		{"PING W1AW 1", "PING W1AW 1"},
		{"SENDID", "SENDID"},
		{"ARQCALL W1AW 2", "ARQCALL W1AW 2"},
	}
	for _, tc := range cases {
		got := sendCmd(t, conn, rd, tc.cmd)
		if got != tc.wantPrefix {
			t.Errorf("%s -> %q, want %q", tc.cmd, got, tc.wantPrefix)
		}
		if tc.cmd == "CODEC TRUE" {
			// NEWSTATE follows
			_ = conn.SetReadDeadline(time.Now().Add(time.Second))
			_, _ = rd.ReadString('\r')
		}
		if strings.HasPrefix(tc.cmd, "ARQCALL") {
			_ = conn.SetReadDeadline(time.Now().Add(time.Second))
			extra, err := rd.ReadString('\r')
			if err != nil {
				t.Fatal(err)
			}
			if strings.TrimRight(extra, "\r") != "PENDING" {
				t.Fatalf("ARQCALL extra %q", extra)
			}
		}
	}

	got := sendCmd(t, conn, rd, "ABORT")
	if got != "ABORT" {
		t.Fatalf("ABORT reply %q", got)
	}
}

func TestDataPortLengthPrefixAndBuffer(t *testing.T) {
	s := startTestServer(t)
	cmd, rd := dialCmd(t, s)
	_ = sendCmd(t, cmd, rd, "INITIALIZE")

	data, err := net.DialTimeout("tcp", s.DataAddr().String(), 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer data.Close()

	payload := []byte("hello ardop")
	var frame []byte
	var hdr [2]byte
	binary.BigEndian.PutUint16(hdr[:], uint16(len(payload)))
	frame = append(frame, hdr[:]...)
	frame = append(frame, payload...)
	if _, err := data.Write(frame); err != nil {
		t.Fatal(err)
	}

	_ = cmd.SetReadDeadline(time.Now().Add(2 * time.Second))
	line, err := rd.ReadString('\r')
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimRight(line, "\r") != fmt.Sprintf("BUFFER %d", len(payload)) {
		t.Fatalf("async BUFFER %q", line)
	}
	if got := sendCmd(t, cmd, rd, "BUFFER"); got != fmt.Sprintf("BUFFER %d", len(payload)) {
		t.Fatalf("BUFFER query %q", got)
	}
}

func TestConcurrentShutdown(t *testing.T) {
	s := startTestServer(t)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			conn, err := net.DialTimeout("tcp", s.CommandAddr().String(), 2*time.Second)
			if err != nil {
				return
			}
			defer conn.Close()
			_, _ = io.WriteString(conn, "VERSION\r")
			buf := make([]byte, 64)
			_ = conn.SetReadDeadline(time.Now().Add(time.Second))
			_, _ = conn.Read(buf)
		}()
	}
	time.Sleep(50 * time.Millisecond)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
}

func TestCommandPortDefaultConstant(t *testing.T) {
	if DefaultCommandPort != 8515 {
		t.Fatalf("default command port %d", DefaultCommandPort)
	}
}
