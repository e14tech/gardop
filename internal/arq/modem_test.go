package arq

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/e14tech/gardop/internal/audio"
	"github.com/e14tech/gardop/internal/rig"
)

type memHost struct {
	mu    sync.Mutex
	notes []string
	data  []byte
}

func (m *memHost) Notify(msg string) {
	m.mu.Lock()
	m.notes = append(m.notes, msg)
	m.mu.Unlock()
}
func (m *memHost) Deliver(tag string, payload []byte) {
	if tag == "ARQ" || tag == "FEC" {
		m.mu.Lock()
		m.data = append(m.data, payload...)
		m.mu.Unlock()
	}
}
func (m *memHost) payload() []byte {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]byte(nil), m.data...)
}
func (m *memHost) snapshot() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.notes...)
}

func TestModemDuplexTransfer(t *testing.T) {
	aAudio, bAudio := audio.DuplexPipe()
	defer aAudio.Close()
	defer bAudio.Close()
	ah, bh := &memHost{}, &memHost{}
	a := NewModem(ModemConfig{
		Engine:   Config{Callsign: "N0CALL", Grid: "FN31", Bandwidth: "500MAX", Listen: true},
		Audio:    aAudio,
		Rig:      &rig.Noop{},
		Host:     ah,
		TXDelay:  time.Millisecond,
		AGCBlank: time.Millisecond,
	})
	b := NewModem(ModemConfig{
		Engine:   Config{Callsign: "W1AW", Grid: "FN42", Bandwidth: "500MAX", Listen: true},
		Audio:    bAudio,
		Rig:      &rig.Noop{},
		Host:     bh,
		TXDelay:  time.Millisecond,
		AGCBlank: time.Millisecond,
	})
	if err := a.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := b.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer a.Stop()
	defer b.Stop()

	if err := a.ARQCall("W1AW", 4); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if a.State() != StateDISC && b.State() != StateDISC {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if a.State() == StateDISC || b.State() == StateDISC {
		t.Fatalf("connect failed A=%s B=%s notesA=%v notesB=%v", a.State(), b.State(), ah.snapshot(), bh.snapshot())
	}
	payload := []byte("modem duplex payload")
	a.Enqueue(payload)
	deadline = time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if string(bh.payload()) == string(payload) {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("no payload A=%s B=%s got=%q notesB=%v", a.State(), b.State(), bh.payload(), bh.snapshot())
}
