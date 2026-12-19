package frame

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestCatalogHasStandardTypes(t *testing.T) {
	need := []byte{
		0x00, 0x1F, 0x23, 0x24, 0x29, 0x2C, 0x2D, 0x2E,
		0x30, 0x31, 0x34, 0x38, 0x39, 0x3C, 0x3D, 0x3E,
		0x40, 0x42, 0x44, 0x46, 0x48, 0x4A, 0x4C,
		0x50, 0x52, 0x54, 0x60, 0x62, 0x64, 0x70, 0x72, 0x74,
		0x7A, 0x7C, 0xE0, 0xFF,
	}
	for _, typ := range need {
		if _, ok := Lookup(typ); !ok {
			t.Errorf("missing frame type 0x%02X", typ)
		}
	}
	info := MustLookup(0x48)
	if info.Name != "4FSK.200.50S.E" || info.Baud != 50 || info.DataLen != 16 || info.RSLen != 4 {
		t.Fatalf("unexpected 4FSK.200.50S descriptor: %+v", info)
	}
	info = MustLookup(0x7A)
	if info.Baud != 600 || info.DataLen != 600 || info.RSLen != 150 {
		t.Fatalf("unexpected 4FSK.2000.600 descriptor: %+v", info)
	}
}

func TestPacked6AndSessionID(t *testing.T) {
	p, err := Pack6("N0CALL")
	if err != nil {
		t.Fatal(err)
	}
	got, err := Unpack6(p[:])
	if err != nil {
		t.Fatal(err)
	}
	if got != "N0CALL" {
		t.Fatalf("Unpack6 = %q", got)
	}
	id := SessionID("N0CALL", "W1AW")
	if id == 0xFF {
		t.Fatal("session ID must not be 0xFF")
	}
	if SessionID("N0CALL", "W1AW") != id {
		t.Fatal("session ID should be deterministic")
	}
}

func TestWAVRoundTrip(t *testing.T) {
	samples := []int16{0, 1000, -1000, 32767, -32768, 42}
	dir := t.TempDir()
	path := filepath.Join(dir, "tone.wav")
	if err := WriteWAVFile(path, samples); err != nil {
		t.Fatal(err)
	}
	got, err := ReadWAVFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(samples) {
		t.Fatalf("len %d want %d", len(got), len(samples))
	}
	for i := range samples {
		if got[i] != samples[i] {
			t.Fatalf("sample %d: %d != %d", i, got[i], samples[i])
		}
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
}

func roundTrip(t *testing.T, enc Encoded, impair func([]int16) []int16) Decoded {
	t.Helper()
	pcm, err := Modulate(enc, DefaultLeaderMs)
	if err != nil {
		t.Fatal(err)
	}
	if impair != nil {
		pcm = impair(pcm)
	}
	// Pad so the correlator has room.
	buf := make([]int16, 400)
	buf = append(buf, pcm...)
	buf = append(buf, make([]int16, 400)...)
	dec, err := Demodulate(buf)
	if err != nil {
		t.Fatalf("demodulate %s: %v", Name(enc.Type), err)
	}
	if dec.Type != enc.Type {
		t.Fatalf("type 0x%02X want 0x%02X", dec.Type, enc.Type)
	}
	if dec.SessionID != enc.SessionID {
		t.Fatalf("session 0x%02X want 0x%02X", dec.SessionID, enc.SessionID)
	}
	return dec
}

func TestControlAndConnectRoundTrip(t *testing.T) {
	sid := SessionID("N0CALL", "W1AW")

	ack, err := EncodeControl(ACKType(90), sid)
	if err != nil {
		t.Fatal(err)
	}
	roundTrip(t, ack, nil)

	nak, err := EncodeControl(NAKType(50), sid)
	if err != nil {
		t.Fatal(err)
	}
	roundTrip(t, nak, nil)

	for _, typ := range []byte{0x23, 0x24, 0x29, 0x2C} {
		enc, err := EncodeControl(typ, sid)
		if err != nil {
			t.Fatal(err)
		}
		roundTrip(t, enc, nil)
	}

	conack, err := EncodeConAck(0x39, sid, 240)
	if err != nil {
		t.Fatal(err)
	}
	dec := roundTrip(t, conack, nil)
	if len(dec.Payload) < 1 || dec.Payload[0] != 24 {
		t.Fatalf("ConAck timing payload %v", dec.Payload)
	}

	id, err := EncodeID("N0CALL", "FN31")
	if err != nil {
		t.Fatal(err)
	}
	dec = roundTrip(t, id, nil)
	call, _ := Unpack6(dec.Payload[0:6])
	grid, _ := Unpack6(dec.Payload[6:12])
	if call != "N0CALL" || grid != "FN31" {
		t.Fatalf("ID payload %q %q", call, grid)
	}

	req, err := EncodeConReq(0x32, "N0CALL", "W1AW")
	if err != nil {
		t.Fatal(err)
	}
	dec = roundTrip(t, req, nil)
	caller, _ := Unpack6(dec.Payload[0:6])
	target, _ := Unpack6(dec.Payload[6:12])
	if caller != "N0CALL" || target != "W1AW" {
		t.Fatalf("ConReq %q %q", caller, target)
	}

	ping, err := EncodePing("N0CALL", "W1AW")
	if err != nil {
		t.Fatal(err)
	}
	roundTrip(t, ping, nil)

	pa := EncodePingAck(10, 80)
	roundTrip(t, pa, nil)
}

func Test4FSKDataRoundTrip(t *testing.T) {
	sid := SessionID("N0CALL", "W1AW")
	cases := []struct {
		typ     byte
		payload []byte
	}{
		{0x48, []byte("hello 4fsk 50")},
		{0x4C, []byte("short 100 baud frame payload!!")},
		{0x4A, bytes.Repeat([]byte("A"), 40)},
		{0x7C, bytes.Repeat([]byte("B"), 80)},
	}
	for _, tc := range cases {
		enc, err := EncodeData(tc.typ, sid, tc.payload)
		if err != nil {
			t.Fatalf("encode 0x%02X: %v", tc.typ, err)
		}
		dec := roundTrip(t, enc, nil)
		if !bytes.Equal(dec.Payload, tc.payload) {
			t.Fatalf("0x%02X payload %q want %q", tc.typ, dec.Payload, tc.payload)
		}
	}
}

func Test4FSKRoundTripAWGNAndOffset(t *testing.T) {
	sid := SessionID("N0CALL", "W1AW")
	enc, err := EncodeData(0x48, sid, []byte("noise and offset"))
	if err != nil {
		t.Fatal(err)
	}
	dec := roundTrip(t, enc, func(pcm []int16) []int16 {
		pcm = ApplyFrequencyOffset(pcm, 8)
		return AddAWGN(pcm, 350, 99)
	})
	if !bytes.Equal(dec.Payload, []byte("noise and offset")) {
		t.Fatalf("impaired payload %q", dec.Payload)
	}

	id, err := EncodeID("W1AW", "FN31")
	if err != nil {
		t.Fatal(err)
	}
	roundTrip(t, id, func(pcm []int16) []int16 {
		pcm = ApplyFrequencyOffset(pcm, -6)
		return AddAWGN(pcm, 300, 7)
	})
}

func TestWAVModemRoundTrip(t *testing.T) {
	enc, err := EncodeData(0x4C, 0x5A, []byte("wav loop"))
	if err != nil {
		t.Fatal(err)
	}
	pcm, err := Modulate(enc, DefaultLeaderMs)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "frame.wav")
	if err := WriteWAVFile(path, pcm); err != nil {
		t.Fatal(err)
	}
	got, err := ReadWAVFile(path)
	if err != nil {
		t.Fatal(err)
	}
	dec, err := Demodulate(got)
	if err != nil {
		t.Fatal(err)
	}
	if dec.Type != 0x4C || !bytes.Equal(dec.Payload, []byte("wav loop")) {
		t.Fatalf("wav decode type=0x%02X payload=%q", dec.Type, dec.Payload)
	}
}
