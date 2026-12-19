package arq

import (
	"bytes"
	"testing"
	"time"

	"github.com/e14tech/gardop/internal/frame"
)

type impairFunc func(from string, pcm []int16) []int16

func pair() (*Engine, *Engine) {
	a := New(Config{Callsign: "N0CALL", Grid: "FN31", Bandwidth: "500MAX", Listen: true, FrameTimeout: 2 * time.Second, MaxRetries: 8})
	b := New(Config{Callsign: "W1AW", Grid: "FN42", Bandwidth: "500MAX", Listen: true, FrameTimeout: 2 * time.Second, MaxRetries: 8})
	now := time.Unix(1_700_000_000, 0)
	a.SetNow(now)
	b.SetNow(now)
	return a, b
}

func pump(t *testing.T, a, b *Engine, now time.Time, steps int, impair impairFunc) time.Time {
	t.Helper()
	pad := make([]int16, 480)
	for i := 0; i < steps; i++ {
		a.Poll(now)
		b.Poll(now)
		moved := false
		if pcm := a.TakeTX(); len(pcm) > 0 {
			moved = true
			out := append(append([]int16(nil), pcm...), pad...)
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
			out := append(append([]int16(nil), pcm...), pad...)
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
	}
	return now
}

func collectData(e *Engine) []byte {
	var out []byte
	for _, ev := range e.DrainEvents() {
		if ev.Kind == "data" {
			out = append(out, ev.Payload...)
		}
	}
	return out
}

func collectNotes(e *Engine) []string {
	var out []string
	for _, ev := range e.DrainEvents() {
		if ev.Kind == "notify" {
			out = append(out, ev.Text)
		}
	}
	return out
}

func waitConnected(t *testing.T, a, b *Engine, now time.Time) time.Time {
	t.Helper()
	for i := 0; i < 80; i++ {
		now = pump(t, a, b, now, 1, nil)
		if a.State() != StateDISC && b.State() != StateDISC {
			return now
		}
	}
	t.Fatalf("connect timeout A=%s B=%s notesA=%v notesB=%v", a.State(), b.State(), collectNotes(a), collectNotes(b))
	return now
}

func TestARQLoopbackConnectTransferBreakDisconnect(t *testing.T) {
	a, b := pair()
	now := time.Unix(1_700_000_000, 0)
	if err := a.Call("W1AW", 5); err != nil {
		t.Fatal(err)
	}
	now = waitConnected(t, a, b, now)

	payloadA := bytes.Repeat([]byte("gardop-A-"), 12) // multi-frame at 500 Hz short/long
	a.Queue(payloadA)
	var gotB []byte
	for i := 0; i < 200 && !bytes.Equal(gotB, payloadA); i++ {
		now = pump(t, a, b, now, 1, nil)
		gotB = append(gotB, collectData(b)...)
	}
	if !bytes.Equal(gotB, payloadA) {
		t.Fatalf("B received %q want %q", gotB, payloadA)
	}

	payloadB := []byte("reply-from-W1AW-break-turnaround")
	b.Queue(payloadB)
	var gotA []byte
	for i := 0; i < 200 && !bytes.Equal(gotA, payloadB); i++ {
		now = pump(t, a, b, now, 1, nil)
		gotA = append(gotA, collectData(a)...)
	}
	if !bytes.Equal(gotA, payloadB) {
		t.Fatalf("A received %q want %q states A=%s B=%s", gotA, payloadB, a.State(), b.State())
	}

	a.Disconnect()
	for i := 0; i < 80; i++ {
		now = pump(t, a, b, now, 1, nil)
		if a.State() == StateDISC && b.State() == StateDISC {
			return
		}
	}
	t.Fatalf("disconnect timeout A=%s B=%s", a.State(), b.State())
}

func TestARQPacketLossRetry(t *testing.T) {
	a, b := pair()
	now := time.Unix(1_700_000_000, 0)
	if err := a.Call("W1AW", 5); err != nil {
		t.Fatal(err)
	}
	now = waitConnected(t, a, b, now)

	dropped := 0
	impair := func(from string, pcm []int16) []int16 {
		if from == "A" && dropped == 0 && len(pcm) > 8000 {
			dropped++
			return nil // drop the first long data burst
		}
		return pcm
	}
	payload := []byte("retry-after-loss!!")
	a.Queue(payload)
	var got []byte
	for i := 0; i < 250 && !bytes.Equal(got, payload); i++ {
		now = pump(t, a, b, now, 1, impair)
		got = append(got, collectData(b)...)
	}
	if dropped == 0 {
		t.Fatal("expected to drop a data frame")
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("payload after retry %q", got)
	}
}

func TestARQNAKRetryOnCorruptBody(t *testing.T) {
	a, b := pair()
	now := time.Unix(1_700_000_000, 0)
	if err := a.Call("W1AW", 5); err != nil {
		t.Fatal(err)
	}
	now = waitConnected(t, a, b, now)

	naks := 0
	impair := func(from string, pcm []int16) []int16 {
		if from == "A" && naks == 0 && len(pcm) > 8000 {
			naks++
			out := append([]int16(nil), pcm...)
			// Keep leader+header, wipe the 4FSK body so IRS must NAK.
			start := frame.DefaultLeaderMs*frame.SampleRate/1000 + 10*240
			for i := start; i < len(out)-480; i++ {
				out[i] = 0
			}
			return out
		}
		return pcm
	}
	payload := []byte("nak-retry-payload")
	a.Queue(payload)
	var got []byte
	for i := 0; i < 250 && !bytes.Equal(got, payload); i++ {
		now = pump(t, a, b, now, 1, impair)
		got = append(got, collectData(b)...)
	}
	if naks == 0 {
		t.Fatal("expected to corrupt a data body")
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("payload after NAK retry %q", got)
	}
}

func TestARQLoopbackCFO(t *testing.T) {
	a, b := pair()
	now := time.Unix(1_700_000_000, 0)
	impair := func(from string, pcm []int16) []int16 {
		return frame.ApplyFrequencyOffset(pcm, 80)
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
		t.Fatalf("CFO connect failed A=%s B=%s", a.State(), b.State())
	}
	payload := []byte("cfo-arq-payload")
	a.Queue(payload)
	var got []byte
	for i := 0; i < 200 && !bytes.Equal(got, payload); i++ {
		now = pump(t, a, b, now, 1, impair)
		got = append(got, collectData(b)...)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("CFO payload %q", got)
	}
}

func TestCallsignValidationRejectsBadTarget(t *testing.T) {
	a := New(Config{Callsign: "N0CALL", Listen: true})
	if err := a.Call("!!!", 3); err == nil {
		t.Fatal("expected invalid callsign error")
	}
}

func TestPingAckLoopback(t *testing.T) {
	a, b := pair()
	now := time.Unix(1_700_000_000, 0)
	if err := a.Ping("W1AW", 1); err != nil {
		t.Fatal(err)
	}
	var notes []string
	for i := 0; i < 40; i++ {
		now = pump(t, a, b, now, 1, nil)
		notes = append(notes, collectNotes(a)...)
		for _, n := range notes {
			if len(n) >= 7 && n[:7] == "PINGACK" {
				return
			}
		}
	}
	t.Fatalf("no PINGACK, notes=%v", notes)
}
