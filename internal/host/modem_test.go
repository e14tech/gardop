package host

import (
	"bufio"
	"encoding/binary"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/e14tech/gardop/internal/arq"
	"github.com/e14tech/gardop/internal/audio"
	"github.com/e14tech/gardop/internal/rig"
)

func TestHostARQLoopbackDataPort(t *testing.T) {
	aAudio, bAudio := audio.DuplexPipe()
	defer aAudio.Close()
	defer bAudio.Close()

	a := startModemServer(t, "N0CALL", aAudio)
	b := startModemServer(t, "W1AW", bAudio)

	ac, ard := dialCmd(t, a)
	bc, brd := dialCmd(t, b)
	_ = sendCmd(t, ac, ard, "INITIALIZE")
	_ = sendCmd(t, bc, brd, "INITIALIZE")
	_ = sendCmd(t, ac, ard, "MYCALL N0CALL")
	_ = sendCmd(t, bc, brd, "MYCALL W1AW")
	_ = sendCmd(t, ac, ard, "LISTEN TRUE")
	_ = sendCmd(t, bc, brd, "LISTEN TRUE")
	_ = sendCmd(t, ac, ard, "ARQBW 500MAX")
	_ = sendCmd(t, bc, brd, "ARQBW 500MAX")

	if got := sendCmd(t, ac, ard, "ARQCALL W1AW 4"); got != "ARQCALL W1AW 4" {
		t.Fatalf("ARQCALL %q", got)
	}
	_ = ac.SetReadDeadline(time.Now().Add(time.Second))
	extra, err := ard.ReadString('\r')
	if err != nil || strings.TrimRight(extra, "\r") != "PENDING" {
		t.Fatalf("PENDING %q %v", extra, err)
	}

	if !waitNotify(t, ac, ard, "CONNECTED", 30*time.Second) {
		t.Fatal("caller did not receive CONNECTED")
	}
	if !waitNotify(t, bc, brd, "CONNECTED", 15*time.Second) {
		t.Fatal("answerer did not receive CONNECTED")
	}

	adata, err := net.DialTimeout("tcp", a.DataAddr().String(), 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer adata.Close()
	bdata, err := net.DialTimeout("tcp", b.DataAddr().String(), 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer bdata.Close()

	payload := []byte("B2F payload over gardop ARQ")
	writeData(t, adata, payload)
	stopDrain := drainCmd(ac, ard)
	defer stopDrain()
	stopDrainB := drainCmd(bc, brd)
	defer stopDrainB()
	var got []byte
	deadline := time.Now().Add(40 * time.Second)
	for time.Now().Before(deadline) && string(got) != string(payload) {
		got = append(got, readTagged(t, bdata, time.Until(deadline))...)
	}
	if string(got) != string(payload) {
		t.Fatalf("answerer data %q", got)
	}
	stopDrain()
	stopDrainB()

	if _, err := ac.Write([]byte("DISCONNECT\r")); err != nil {
		t.Fatal(err)
	}
	if !waitNotify(t, ac, ard, "DISCONNECT", 15*time.Second) {
		t.Fatal("DISCONNECT reply missing")
	}
}

func startModemServer(t *testing.T, call string, stream audio.Stream) *Server {
	t.Helper()
	s := New(Config{Host: "127.0.0.1", CommandPort: 0, Callsign: call, Grid: "FN31", Rig: &rig.Noop{}})
	s.cfg.CommandPort = 0
	modem := arq.NewModem(arq.ModemConfig{
		Engine: arq.Config{
			Callsign:  call,
			Grid:      "FN31",
			Listen:    true,
			Bandwidth: "500MAX",
		},
		Audio:    stream,
		Rig:      &rig.Noop{},
		Host:     s,
		TXDelay:  time.Millisecond,
		AGCBlank: time.Millisecond,
	})
	s.SetModem(modem)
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

func waitNotify(t *testing.T, conn net.Conn, rd *bufio.Reader, prefix string, d time.Duration) bool {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(d))
	defer conn.SetReadDeadline(time.Time{})
	for {
		line, err := rd.ReadString('\r')
		if err != nil {
			return false
		}
		if strings.HasPrefix(strings.TrimRight(line, "\r"), prefix) {
			return true
		}
	}
}

func writeData(t *testing.T, conn net.Conn, payload []byte) {
	t.Helper()
	var hdr [2]byte
	binary.BigEndian.PutUint16(hdr[:], uint16(len(payload)))
	if _, err := conn.Write(append(hdr[:], payload...)); err != nil {
		t.Fatal(err)
	}
}

func drainCmd(conn net.Conn, rd *bufio.Reader) func() {
	done := make(chan struct{})
	var once sync.Once
	go func() {
		for {
			_ = conn.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
			_, err := rd.ReadString('\r')
			select {
			case <-done:
				_ = conn.SetReadDeadline(time.Time{})
				return
			default:
			}
			if err != nil {
				if ne, ok := err.(net.Error); ok && ne.Timeout() {
					continue
				}
				return
			}
		}
	}()
	return func() {
		once.Do(func() {
			close(done)
			time.Sleep(150 * time.Millisecond)
			_ = conn.SetReadDeadline(time.Time{})
		})
	}
}

func readTagged(t *testing.T, conn net.Conn, d time.Duration) []byte {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(d))
	var hdr [2]byte
	if _, err := io.ReadFull(conn, hdr[:]); err != nil {
		t.Fatalf("data header: %v", err)
	}
	n := int(binary.BigEndian.Uint16(hdr[:]))
	buf := make([]byte, n)
	if _, err := io.ReadFull(conn, buf); err != nil {
		t.Fatalf("data body: %v", err)
	}
	if len(buf) >= 3 {
		return buf[3:]
	}
	return buf
}
