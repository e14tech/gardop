package status

import (
	"bufio"
	"bytes"
	"encoding/json"
	"math"
	"net"
	"sync"
	"testing"
	"time"
)

type syncBuf struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.Write(p)
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.String()
}

func TestNDJSONSerialization(t *testing.T) {
	st := StatusEvent{
		Type: "status", State: "DISC", PTT: false, Busy: false,
		MyCall: "KE0CPH", Remote: "", Mode: "", SNRdB: 0.0, Quality: 0,
		RXLevel: 0.0, TXBps: 0, RXBps: 0, TS: 1766210000000,
	}
	line, err := MarshalLine(st)
	if err != nil {
		t.Fatal(err)
	}
	if line[len(line)-1] != '\n' {
		t.Fatalf("status line missing newline: %q", line)
	}
	var got map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(line), &got); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"type", "state", "ptt", "busy", "mycall", "remote", "mode", "snr_db", "quality", "rx_level", "tx_bps", "rx_bps", "ts"} {
		if _, ok := got[key]; !ok {
			t.Errorf("status missing %s in %s", key, line)
		}
	}
	if got["type"] != "status" || got["state"] != "DISC" || got["mycall"] != "KE0CPH" {
		t.Fatalf("status fields %v", got)
	}

	fr := FrameEvent{Type: "frame", Dir: "rx", Frame: "CONREQ", Detail: "KE0CPH -> W1AW", TS: 1766210000123}
	line, err = MarshalLine(fr)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(bytes.TrimSpace(line), &got); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"type", "dir", "frame", "detail", "ts"} {
		if _, ok := got[key]; !ok {
			t.Errorf("frame missing %s in %s", key, line)
		}
	}
	if got["dir"] != "rx" || got["frame"] != "CONREQ" {
		t.Fatalf("frame fields %v", got)
	}

	fft := FFTEvent{Type: "fft", MinHz: 300, MaxHz: 2800, Bins: []float64{-72.4, -68.1}, TS: 1766210000200}
	line, err = MarshalLine(fft)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(bytes.TrimSpace(line), &got); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"type", "min_hz", "max_hz", "bins", "ts"} {
		if _, ok := got[key]; !ok {
			t.Errorf("fft missing %s in %s", key, line)
		}
	}
}

func TestFFTBinFrequencyMapping(t *testing.T) {
	if WaterfallBinCount() < 210 || WaterfallBinCount() > 216 {
		t.Fatalf("waterfall bin count %d, want ~213", WaterfallBinCount())
	}
	if math.Abs(BinHz-11.71875) > 1e-9 {
		t.Fatalf("bin spacing %g", BinHz)
	}
	if BinFrequency(128) != 1500 {
		t.Fatalf("bin 128 frequency %g, want 1500", BinFrequency(128))
	}
	wantIdx := ToneWaterfallIndex(1500)
	if WaterfallFirstBin()+wantIdx != 128 {
		t.Fatalf("1500 Hz waterfall index %d maps to FFT bin %d", wantIdx, WaterfallFirstBin()+wantIdx)
	}

	samples := make([]int16, FFTSize)
	for i := 0; i < FFTSize; i++ {
		samples[i] = int16(30000 * math.Sin(2*math.Pi*1500*float64(i)/float64(SampleRate)))
	}
	bins := WaterfallBins(samples)
	if len(bins) != WaterfallBinCount() {
		t.Fatalf("bins %d want %d", len(bins), WaterfallBinCount())
	}
	peak := PeakIndex(bins)
	if peak != wantIdx {
		t.Fatalf("1500 Hz peak at waterfall bin %d (%.4f Hz), want %d (1500 Hz); peak=%.1f dB",
			peak, BinFrequency(WaterfallFirstBin()+peak), wantIdx, bins[peak])
	}
	if bins[peak] < -3 {
		t.Fatalf("1500 Hz peak %.1f dBFS too low", bins[peak])
	}
	for _, db := range bins {
		if db < fftFloorDB || db > fftCeilDB {
			t.Fatalf("bin %.1f outside [-100, 0]", db)
		}
		if math.Abs(db*10-math.Round(db*10)) > 1e-9 {
			t.Fatalf("bin %.4f not rounded to 1 decimal", db)
		}
	}
}

func TestNonBlockingBroadcaster(t *testing.T) {
	hub, err := Listen(nil, "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer hub.Close()

	slow, err := net.DialTimeout("tcp", hub.Addr().String(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer slow.Close()

	fast, err := net.DialTimeout("tcp", hub.Addr().String(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer fast.Close()
	_ = fast.SetReadDeadline(time.Now().Add(2 * time.Second))

	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		hub.mu.Lock()
		n := len(hub.clients)
		hub.mu.Unlock()
		if n >= 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	payload := FFTEvent{Type: "fft", MinHz: 300, MaxHz: 2800, Bins: make([]float64, WaterfallBinCount()), TS: 1}
	start := time.Now()
	for i := 0; i < 400; i++ {
		hub.Emit(payload)
	}
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Fatalf("broadcast blocked for %s with a slow client", elapsed)
	}

	rd := bufio.NewReader(fast)
	line, err := rd.ReadBytes('\n')
	if err != nil {
		t.Fatalf("fast client read: %v", err)
	}
	var ev map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(line), &ev); err != nil {
		t.Fatal(err)
	}
	if ev["type"] != "fft" {
		t.Fatalf("fast client got %s", line)
	}
}

func TestSlowStdoutDoesNotBlockEmit(t *testing.T) {
	block := make(chan struct{})
	started := make(chan struct{})
	w := &blockWriter{started: started, block: block}
	hub, err := Listen(w, "")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		close(block)
		hub.Close()
	}()

	hub.Emit(StatusEvent{Type: "status", State: "DISC", TS: 1})
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("stdout writer did not start")
	}
	start := time.Now()
	for i := 0; i < 50; i++ {
		hub.Emit(StatusEvent{Type: "status", State: "DISC", TS: int64(i)})
	}
	if time.Since(start) > 200*time.Millisecond {
		t.Fatalf("emit blocked on slow stdout")
	}
}

type blockWriter struct {
	started chan struct{}
	block   chan struct{}
	once    sync.Once
}

func (b *blockWriter) Write(p []byte) (int, error) {
	b.once.Do(func() { close(b.started) })
	<-b.block
	return len(p), nil
}

type staticSrc struct{ snap Snapshot }

func (s staticSrc) TelemetrySnapshot() Snapshot { return s.snap }

func TestStatusFrameFFTEmission(t *testing.T) {
	out := &syncBuf{}
	hub, err := Listen(out, "")
	if err != nil {
		t.Fatal(err)
	}
	defer hub.Close()

	src := staticSrc{snap: Snapshot{State: "DISC", MyCall: "KE0CPH", Quality: 0}}
	mon := NewMonitor(hub, src, 50)
	mon.Start()
	defer mon.Stop()

	samples := make([]int16, FFTSize)
	for i := 0; i < FFTSize; i++ {
		samples[i] = int16(12000 * math.Sin(2*math.Pi*1500*float64(i)/float64(SampleRate)))
	}
	mon.FeedRX(samples)
	mon.SetPTT(true)
	mon.Frame("rx", "ConReq500M", "KE0CPH -> W1AW", 0)
	mon.Frame("tx", "ConAck500", "quality 80", 0)

	deadline := time.Now().Add(2 * time.Second)
	var sawStatus, sawFrame, sawFFT bool
	for time.Now().Before(deadline) {
		sc := bufio.NewScanner(bytes.NewReader([]byte(out.String())))
		sawStatus, sawFrame, sawFFT = false, false, false
		for sc.Scan() {
			var ev map[string]any
			if err := json.Unmarshal(sc.Bytes(), &ev); err != nil {
				t.Fatalf("ndjson %q: %v", sc.Text(), err)
			}
			switch ev["type"] {
			case "status":
				sawStatus = true
				if ev["mycall"] != "KE0CPH" {
					t.Fatalf("status mycall %v", ev["mycall"])
				}
			case "frame":
				sawFrame = true
			case "fft":
				sawFFT = true
				bins, _ := ev["bins"].([]any)
				if len(bins) != WaterfallBinCount() {
					t.Fatalf("fft bins %d", len(bins))
				}
				if ev["min_hz"] != float64(300) || ev["max_hz"] != float64(2800) {
					t.Fatalf("fft span %v-%v", ev["min_hz"], ev["max_hz"])
				}
			}
		}
		if sawStatus && sawFrame && sawFFT {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("missing events status=%v frame=%v fft=%v output=%q", sawStatus, sawFrame, sawFFT, out.String())
}

func TestFFTDisabled(t *testing.T) {
	out := &syncBuf{}
	hub, err := Listen(out, "")
	if err != nil {
		t.Fatal(err)
	}
	defer hub.Close()
	mon := NewMonitor(hub, staticSrc{snap: Snapshot{State: "DISC", MyCall: "N0CALL"}}, 0)
	mon.Start()
	defer mon.Stop()
	time.Sleep(150 * time.Millisecond)
	sc := bufio.NewScanner(bytes.NewReader([]byte(out.String())))
	for sc.Scan() {
		var ev map[string]any
		if err := json.Unmarshal(sc.Bytes(), &ev); err != nil {
			t.Fatal(err)
		}
		if ev["type"] == "fft" {
			t.Fatalf("fft emitted with fft-hz 0: %s", sc.Text())
		}
	}
}

func TestFrameDetailConnect(t *testing.T) {
	if got := FrameDetail("IDLE", nil, 0); got != "" {
		t.Fatalf("IDLE detail %q", got)
	}
	if got := FrameDetail("4FSK.500.100", []byte("abcd"), 70); got != "4 bytes" {
		t.Fatalf("data detail %q", got)
	}
}
