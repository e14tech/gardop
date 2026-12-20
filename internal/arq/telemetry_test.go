package arq

import (
	"bufio"
	"bytes"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/e14tech/gardop/internal/frame"
	"github.com/e14tech/gardop/internal/status"
)

type ndjsonBuf struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (s *ndjsonBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.Write(p)
}

func (s *ndjsonBuf) lines() [][]byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	sc := bufio.NewScanner(bytes.NewReader(s.buf.Bytes()))
	var out [][]byte
	for sc.Scan() {
		out = append(out, append([]byte(nil), sc.Bytes()...))
	}
	return out
}

func TestEngineTelemetryAndFrameHook(t *testing.T) {
	out := &ndjsonBuf{}
	hub, err := status.Listen(out, "")
	if err != nil {
		t.Fatal(err)
	}
	defer hub.Close()

	e := New(Config{Callsign: "KE0CPH", Grid: "DM79", Bandwidth: "500MAX", Listen: true})
	mon := status.NewMonitor(hub, modemSource{e}, 0)
	mon.Start()
	defer mon.Stop()

	var frames []string
	e.SetFrameHook(func(dir string, typ byte, payload []byte, quality int) {
		name := frame.Name(typ)
		frames = append(frames, dir+":"+name)
		mon.Frame(dir, name, status.FrameDetail(name, payload, quality), 0)
	})
	if err := e.Call("W1AW", 2); err != nil {
		t.Fatal(err)
	}
	info := e.TelemetryInfo()
	if info.Callsign != "KE0CPH" || info.Remote != "W1AW" {
		t.Fatalf("telemetry %+v", info)
	}
	deadline := time.Now().Add(time.Second)
	var sawTX bool
	for time.Now().Before(deadline) {
		for _, line := range out.lines() {
			var ev map[string]any
			if err := json.Unmarshal(line, &ev); err != nil {
				t.Fatal(err)
			}
			if ev["type"] == "frame" && ev["dir"] == "tx" {
				sawTX = true
			}
		}
		if sawTX {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !sawTX {
		t.Fatalf("no tx frame in %q frames=%v", out.lines(), frames)
	}
	foundConReq := false
	for _, f := range frames {
		if f == "tx:ConReq500M" || f == "tx:IDFrame" {
			foundConReq = true
		}
	}
	if !foundConReq {
		t.Fatalf("hook frames %v", frames)
	}
}

type modemSource struct{ e *Engine }

func (m modemSource) TelemetrySnapshot() status.Snapshot {
	info := m.e.TelemetryInfo()
	return status.Snapshot{
		State:   info.State,
		MyCall:  info.Callsign,
		Remote:  info.Remote,
		Mode:    info.Mode,
		Quality: info.Quality,
	}
}
