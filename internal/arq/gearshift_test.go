package arq

import (
	"bytes"
	"testing"
	"time"

	"github.com/e14tech/gardop/internal/frame"
)

func pairBW(bw string) (*Engine, *Engine) {
	a := New(Config{Callsign: "N0CALL", Grid: "FN31", Bandwidth: bw, Listen: true, FrameTimeout: 2 * time.Second, MaxRetries: 10})
	b := New(Config{Callsign: "W1AW", Grid: "FN42", Bandwidth: bw, Listen: true, FrameTimeout: 2 * time.Second, MaxRetries: 10})
	now := time.Unix(1_700_000_000, 0)
	a.SetNow(now)
	b.SetNow(now)
	return a, b
}

func collectTXTypes(t *testing.T, pcm []int16) []byte {
	t.Helper()
	if len(pcm) == 0 {
		return nil
	}
	padded := append(append([]int16(nil), pcm...), make([]int16, 480)...)
	var types []byte
	for _, dec := range frame.DemodulateAll(padded) {
		types = append(types, dec.Type)
	}
	return types
}

func TestDataModeLaddersRespectARQBW(t *testing.T) {
	cases := map[int][]byte{
		200:  {0x48, 0x42, 0x40, 0x44, 0x46},
		500:  {0x48, 0x42, 0x40, 0x50, 0x52, 0x54},
		1000: {0x4C, 0x4A, 0x50, 0x60, 0x62, 0x64},
		2000: {0x4C, 0x4A, 0x50, 0x60, 0x70, 0x72, 0x74},
	}
	for bw, want := range cases {
		got := DataModes(bw)
		if !bytes.Equal(got, want) {
			t.Fatalf("bw %d ladder %x want %x", bw, got, want)
		}
		for _, typ := range got {
			info := frame.MustLookup(typ)
			if info.Bandwidth > bw {
				t.Fatalf("mode %s bandwidth %d exceeds ARQBW %d", info.Name, info.Bandwidth, bw)
			}
		}
	}
}

func TestARQStartsOnRobust4FSK(t *testing.T) {
	a, b := pairBW("2000MAX")
	now := time.Unix(1_700_000_000, 0)
	if err := a.Call("W1AW", 5); err != nil {
		t.Fatal(err)
	}
	now = waitConnected(t, a, b, now)
	a.Queue([]byte("start-robust"))
	var firstData byte
	for i := 0; i < 40 && firstData == 0; i++ {
		a.Poll(now)
		b.Poll(now)
		if pcm := a.TakeTX(); len(pcm) > 0 {
			for _, typ := range collectTXTypes(t, pcm) {
				if frame.IsData(typ) {
					firstData = typ
				}
			}
			b.FeedPCM(append(pcm, make([]int16, 480)...))
			now = now.Add(time.Duration(len(pcm))*time.Second/frame.SampleRate + 20*time.Millisecond)
		}
		if pcm := b.TakeTX(); len(pcm) > 0 {
			a.FeedPCM(append(pcm, make([]int16, 480)...))
			now = now.Add(time.Duration(len(pcm))*time.Second/frame.SampleRate + 20*time.Millisecond)
		}
		a.SetNow(now)
		b.SetNow(now)
	}
	if firstData&^1 != 0x4C {
		t.Fatalf("first data frame 0x%02X, want 4FSK.500.100S", firstData)
	}
}

func TestARQShiftUpOnCleanAcks(t *testing.T) {
	a, b := pairBW("500MAX")
	now := time.Unix(1_700_000_000, 0)
	if err := a.Call("W1AW", 5); err != nil {
		t.Fatal(err)
	}
	now = waitConnected(t, a, b, now)

	payload := bytes.Repeat([]byte("shift-up-"), 160)
	a.Queue(payload)
	seen := map[byte]bool{}
	var got []byte
	for i := 0; i < 400 && !bytes.Equal(got, payload); i++ {
		now = pumpRecord(t, a, b, now, seen, nil)
		got = append(got, collectData(b)...)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("shift-up transfer got %d bytes want %d seen=%v", len(got), len(payload), seen)
	}
	if !seen[0x48] {
		t.Fatalf("expected to start on 4FSK, saw %v", seen)
	}
	if !seen[0x42] && !seen[0x40] && !seen[0x50] {
		t.Fatalf("expected shift-up into 4PSK, saw %v", seen)
	}
	if !seen[0x52] && !seen[0x54] {
		t.Fatalf("expected shift-up into 8PSK or 16QAM, saw %v", seen)
	}
}

func TestARQShiftUp2000MAXReachesQAM(t *testing.T) {
	a, b := pairBW("2000MAX")
	now := time.Unix(1_700_000_000, 0)
	if err := a.Call("W1AW", 5); err != nil {
		t.Fatal(err)
	}
	now = waitConnected(t, a, b, now)
	payload := bytes.Repeat([]byte("qam-up-"), 400)
	a.Queue(payload)
	seen := map[byte]bool{}
	var got []byte
	for i := 0; i < 500 && !bytes.Equal(got, payload); i++ {
		now = pumpRecord(t, a, b, now, seen, nil)
		got = append(got, collectData(b)...)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("2000MAX transfer got %d want %d seen=%v", len(got), len(payload), seen)
	}
	if !seen[0x4C] {
		t.Fatalf("expected 2000MAX start on 4FSK.500.100S, saw %v", seen)
	}
	if !seen[0x70] && !seen[0x72] && !seen[0x74] {
		t.Fatalf("expected 2000 Hz PSK/QAM after shift-up, saw %v", seen)
	}
}

func TestARQShiftDownOnNAK(t *testing.T) {
	a, b := pairBW("500MAX")
	now := time.Unix(1_700_000_000, 0)
	if err := a.Call("W1AW", 5); err != nil {
		t.Fatal(err)
	}
	now = waitConnected(t, a, b, now)

	payload := bytes.Repeat([]byte("shift-dn-"), 60)
	a.Queue(payload)
	naks := 0
	var got []byte
	impair := func(from string, pcm []int16) []int16 {
		if from != "A" || naks >= 2 {
			return pcm
		}
		for _, typ := range collectTXTypes(t, pcm) {
			if frame.IsData(typ) && a.modeIdx >= 2 {
				out := append([]int16(nil), pcm...)
				start := frame.DefaultLeaderMs*frame.SampleRate/1000 + 10*240
				for j := start; j < len(out); j++ {
					out[j] = 0
				}
				naks++
				return out
			}
		}
		return pcm
	}
	for i := 0; i < 500 && !bytes.Equal(got, payload); i++ {
		now = pump(t, a, b, now, 1, impair)
		got = append(got, collectData(b)...)
	}
	if naks < 2 {
		t.Fatalf("expected NAKs to force a downshift, naks=%d mode=%d", naks, a.modeIdx)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("payload after downshift got %d want %d", len(got), len(payload))
	}
}

func TestARQLoopbackSNRSweep(t *testing.T) {
	for _, sigma := range []float64{0, 200, 450} {
		sigma := sigma
		t.Run(itoaSigma(sigma), func(t *testing.T) {
			a, b := pairBW("500MAX")
			now := time.Unix(1_700_000_000, 0)
			impair := func(from string, pcm []int16) []int16 {
				if sigma == 0 {
					return pcm
				}
				return frame.AddAWGN(pcm, sigma, 17)
			}
			if err := a.Call("W1AW", 5); err != nil {
				t.Fatal(err)
			}
			for i := 0; i < 80; i++ {
				now = pump(t, a, b, now, 1, impair)
				if a.State() != StateDISC && b.State() != StateDISC {
					break
				}
			}
			if a.State() == StateDISC || b.State() == StateDISC {
				t.Fatalf("SNR %.0f connect failed", sigma)
			}
			payload := []byte("snr-sweep-payload-bytes")
			a.Queue(payload)
			var got []byte
			for i := 0; i < 300 && !bytes.Equal(got, payload); i++ {
				now = pump(t, a, b, now, 1, impair)
				got = append(got, collectData(b)...)
			}
			if !bytes.Equal(got, payload) {
				t.Fatalf("SNR %.0f payload %q", sigma, got)
			}
		})
	}
}

func TestARQLoopbackFadingAndImpulse(t *testing.T) {
	a, b := pairBW("500MAX")
	now := time.Unix(1_700_000_000, 0)
	impair := func(from string, pcm []int16) []int16 {
		pcm = frame.ApplyFading(pcm, 0.35, 1800, 9)
		pcm = frame.AddImpulseNoise(pcm, 900, 4000, 11)
		return frame.AddAWGN(pcm, 180, 13)
	}
	if err := a.Call("W1AW", 5); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 100; i++ {
		now = pump(t, a, b, now, 1, impair)
		if a.State() != StateDISC && b.State() != StateDISC {
			break
		}
	}
	if a.State() == StateDISC || b.State() == StateDISC {
		t.Fatalf("fading connect failed A=%s B=%s", a.State(), b.State())
	}
	payload := []byte("qsb-qrn-payload")
	a.Queue(payload)
	var got []byte
	for i := 0; i < 350 && !bytes.Equal(got, payload); i++ {
		now = pump(t, a, b, now, 1, impair)
		got = append(got, collectData(b)...)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("fading payload %q", got)
	}
}

func TestARQForcedBandwidthLadder(t *testing.T) {
	a, b := pairBW("200FORCED")
	now := time.Unix(1_700_000_000, 0)
	if err := a.Call("W1AW", 5); err != nil {
		t.Fatal(err)
	}
	now = waitConnected(t, a, b, now)
	if a.bw != 200 || b.bw != 200 {
		t.Fatalf("forced bw A=%d B=%d", a.bw, b.bw)
	}
	payload := bytes.Repeat([]byte("bw200-"), 20)
	a.Queue(payload)
	seen := map[byte]bool{}
	var got []byte
	for i := 0; i < 400 && !bytes.Equal(got, payload); i++ {
		now = pumpRecord(t, a, b, now, seen, nil)
		got = append(got, collectData(b)...)
	}
	for typ := range seen {
		info := frame.MustLookup(typ)
		if info.Bandwidth > 200 {
			t.Fatalf("200FORCED sent %s", info.Name)
		}
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("200FORCED payload mismatch seen=%v", seen)
	}
	if seen[0x50] || seen[0x60] || seen[0x70] {
		t.Fatalf("200FORCED climbed past 200 Hz: %v", seen)
	}
}

func pumpRecord(t *testing.T, a, b *Engine, now time.Time, seen map[byte]bool, impair impairFunc) time.Time {
	t.Helper()
	a.Poll(now)
	b.Poll(now)
	moved := false
	if pcm := a.TakeTX(); len(pcm) > 0 {
		moved = true
		for _, typ := range collectTXTypes(t, pcm) {
			if frame.IsData(typ) {
				seen[typ&^1] = true
			}
		}
		out := append(append([]int16(nil), pcm...), make([]int16, 480)...)
		if impair != nil {
			out = impair("A", out)
		}
		if len(out) > 0 {
			b.FeedPCM(out)
		}
		now = now.Add(time.Duration(len(pcm))*time.Second/frame.SampleRate + 20*time.Millisecond)
	}
	if pcm := b.TakeTX(); len(pcm) > 0 {
		moved = true
		out := append(append([]int16(nil), pcm...), make([]int16, 480)...)
		if impair != nil {
			out = impair("B", out)
		}
		if len(out) > 0 {
			a.FeedPCM(out)
		}
		now = now.Add(time.Duration(len(pcm))*time.Second/frame.SampleRate + 20*time.Millisecond)
	}
	if !moved {
		now = now.Add(50 * time.Millisecond)
	}
	a.SetNow(now)
	b.SetNow(now)
	return now
}

func itoaSigma(sigma float64) string {
	if sigma == 0 {
		return "clean"
	}
	if sigma < 300 {
		return "awgn200"
	}
	return "awgn450"
}
