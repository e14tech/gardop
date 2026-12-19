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
	info = MustLookup(0x74)
	if info.Mod != Mod16QAM || info.Carriers != 8 || info.DataLen != 128 || info.RSLen != 64 {
		t.Fatalf("unexpected 16QAM.2000.100 descriptor: %+v", info)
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
	call, grid, err := DecodeIDPayload(dec.Payload)
	if err != nil {
		t.Fatal(err)
	}
	if call != "N0CALL" || grid != "FN31" {
		t.Fatalf("ID payload %q %q", call, grid)
	}

	req, err := EncodeConReq(0x32, "N0CALL", "W1AW")
	if err != nil {
		t.Fatal(err)
	}
	dec = roundTrip(t, req, nil)
	caller, target, err := DecodeStationPair(dec.Payload)
	if err != nil {
		t.Fatal(err)
	}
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

func Test4FSKCFOTolerance(t *testing.T) {
	sid := SessionID("N0CALL", "W1AW")
	enc, err := EncodeData(0x48, sid, []byte("cfo frame"))
	if err != nil {
		t.Fatal(err)
	}
	for _, hz := range []float64{-200, -150, -100, -50, 50, 100, 150, 200} {
		hz := hz
		t.Run(formatHz(hz), func(t *testing.T) {
			dec := roundTrip(t, enc, func(pcm []int16) []int16 {
				return ApplyFrequencyOffset(pcm, hz)
			})
			if !bytes.Equal(dec.Payload, []byte("cfo frame")) {
				t.Fatalf("CFO %.0f Hz payload %q", hz, dec.Payload)
			}
		})
	}

	ack, err := EncodeControl(ACKType(90), sid)
	if err != nil {
		t.Fatal(err)
	}
	roundTrip(t, ack, func(pcm []int16) []int16 {
		return ApplyFrequencyOffset(pcm, 175)
	})
}

func Test4FSKSampleClockDrift(t *testing.T) {
	sid := SessionID("N0CALL", "W1AW")
	enc, err := EncodeData(0x4C, sid, []byte("clock drift payload!!"))
	if err != nil {
		t.Fatal(err)
	}
	dec := roundTrip(t, enc, func(pcm []int16) []int16 {
		return resamplePPM(pcm, 400)
	})
	if !bytes.Equal(dec.Payload, []byte("clock drift payload!!")) {
		t.Fatalf("drift payload %q", dec.Payload)
	}
}

func TestStreamDecoderChunked500Hz(t *testing.T) {
	enc, err := EncodeData(0x4A, 0x11, []byte("modem duplex payload"))
	if err != nil {
		t.Fatal(err)
	}
	pcm, err := Modulate(enc, DefaultLeaderMs)
	if err != nil {
		t.Fatal(err)
	}
	pcm = append(pcm, make([]int16, 480)...)
	d := NewStreamDecoder()
	var got []Decoded
	for i := 0; i < len(pcm); i += 360 {
		j := i + 360
		if j > len(pcm) {
			j = len(pcm)
		}
		got = append(got, d.Feed(pcm[i:j])...)
	}
	if len(got) != 1 || got[0].Type != 0x4A || !bytes.Equal(got[0].Payload, []byte("modem duplex payload")) {
		t.Fatalf("chunked 500 Hz decode %+v", got)
	}
}

func TestStreamDecoderFindsFrame(t *testing.T) {
	enc, err := EncodeData(0x48, 0x5A, []byte("stream"))
	if err != nil {
		t.Fatal(err)
	}
	pcm, err := Modulate(enc, DefaultLeaderMs)
	if err != nil {
		t.Fatal(err)
	}
	d := NewStreamDecoder()
	var got []Decoded
	chunk := 360
	padded := append(make([]int16, 500), pcm...)
	padded = append(padded, make([]int16, 500)...)
	for i := 0; i < len(padded); i += chunk {
		j := i + chunk
		if j > len(padded) {
			j = len(padded)
		}
		got = append(got, d.Feed(padded[i:j])...)
	}
	if len(got) != 1 || !bytes.Equal(got[0].Payload, []byte("stream")) {
		t.Fatalf("stream decode %+v", got)
	}
}

func formatHz(hz float64) string {
	if hz < 0 {
		return "neg" + itoa(int(-hz))
	}
	return "pos" + itoa(int(hz))
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [8]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

func resamplePPM(samples []int16, ppm float64) []int16 {
	if len(samples) == 0 {
		return samples
	}
	ratio := 1 + ppm/1e6
	n := int(float64(len(samples)) * ratio)
	if n < 1 {
		n = 1
	}
	out := make([]int16, n)
	for i := 0; i < n; i++ {
		src := float64(i) / ratio
		j := int(src)
		frac := src - float64(j)
		if j+1 >= len(samples) {
			out[i] = samples[len(samples)-1]
			continue
		}
		v := float64(samples[j])*(1-frac) + float64(samples[j+1])*frac
		out[i] = int16(v)
	}
	return out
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
