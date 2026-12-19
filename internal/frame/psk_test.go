package frame

import (
	"bytes"
	"testing"
)

func TestPSKConstellationRoundTrip(t *testing.T) {
	payloads := map[Modulation][]byte{
		Mod4PSK:  bytes.Repeat([]byte{0xA5, 0x3C, 0xF0, 0x11}, 8),
		Mod8PSK:  bytes.Repeat([]byte{0x96, 0x5A, 0xC3}, 12),
		Mod16QAM: bytes.Repeat([]byte{0xDE, 0xAD, 0xBE, 0xEF}, 8),
	}
	for mod, src := range payloads {
		syms := calcPSKSymbols(mod, src)
		got := decodePSKSymbols(mod, syms)
		if !bytes.Equal(got, src) {
			t.Fatalf("%s constellation round-trip mismatch", mod)
		}
	}
}

func pskDataTypes() []byte {
	return []byte{
		0x40, 0x42, 0x44, 0x46,
		0x50, 0x52, 0x54,
		0x60, 0x62, 0x64,
		0x70, 0x72, 0x74,
	}
}

func TestPSKQAMFrameTypeRoundTrip(t *testing.T) {
	sid := SessionID("N0CALL", "W1AW")
	for _, typ := range pskDataTypes() {
		typ := typ
		t.Run(Name(typ), func(t *testing.T) {
			info := MustLookup(typ)
			n := info.DataLen * info.Carriers
			if n > 48 {
				n = 48
			}
			payload := bytes.Repeat([]byte("gardop-psk-"), 8)[:n]
			enc, err := EncodeData(typ, sid, payload)
			if err != nil {
				t.Fatal(err)
			}
			if EncodedBodyLen(typ) != info.Carriers*(info.DataLen+3+info.RSLen) {
				t.Fatalf("encoded body length mismatch")
			}
			dec := roundTrip(t, enc, nil)
			if !bytes.Equal(dec.Payload, payload) {
				t.Fatalf("payload %q want %q", dec.Payload, payload)
			}
		})
	}
}

func TestPSKOddFrameRoundTrip(t *testing.T) {
	sid := SessionID("N0CALL", "W1AW")
	enc, err := EncodeData(0x41, sid, []byte("odd 4psk frame"))
	if err != nil {
		t.Fatal(err)
	}
	dec := roundTrip(t, enc, nil)
	if !bytes.Equal(dec.Payload, []byte("odd 4psk frame")) {
		t.Fatalf("odd payload %q", dec.Payload)
	}
}

func TestPSKCatalogDescriptors(t *testing.T) {
	cases := []struct {
		typ           byte
		mod           Modulation
		car, data, rs int
		bw            int
	}{
		{0x40, Mod4PSK, 1, 64, 32, 200},
		{0x42, Mod4PSK, 1, 16, 8, 200},
		{0x44, Mod8PSK, 1, 108, 36, 200},
		{0x46, Mod16QAM, 1, 128, 64, 200},
		{0x50, Mod4PSK, 2, 64, 32, 500},
		{0x52, Mod8PSK, 2, 108, 36, 500},
		{0x54, Mod16QAM, 2, 128, 64, 500},
		{0x60, Mod4PSK, 4, 64, 32, 1000},
		{0x62, Mod8PSK, 4, 108, 36, 1000},
		{0x64, Mod16QAM, 4, 128, 64, 1000},
		{0x70, Mod4PSK, 8, 64, 32, 2000},
		{0x72, Mod8PSK, 8, 108, 36, 2000},
		{0x74, Mod16QAM, 8, 128, 64, 2000},
	}
	for _, tc := range cases {
		info := MustLookup(tc.typ)
		if info.Mod != tc.mod || info.Carriers != tc.car || info.DataLen != tc.data || info.RSLen != tc.rs || info.Baud != 100 || info.Bandwidth != tc.bw {
			t.Fatalf("0x%02X descriptor %+v", tc.typ, info)
		}
		if PSKBodySymbols(tc.typ) < 100 {
			t.Fatalf("0x%02X body symbols %d", tc.typ, PSKBodySymbols(tc.typ))
		}
	}
	if got := PSKCarrierHz(8); len(got) != 8 || got[0] != 800 || got[7] != 2200 {
		t.Fatalf("8-carrier plan %v", got)
	}
}

func TestPSKRoundTripAWGNAndOffset(t *testing.T) {
	sid := SessionID("N0CALL", "W1AW")
	enc, err := EncodeData(0x42, sid, []byte("psk noise"))
	if err != nil {
		t.Fatal(err)
	}
	dec := roundTrip(t, enc, func(pcm []int16) []int16 {
		pcm = ApplyFrequencyOffset(pcm, 6)
		return AddAWGN(pcm, 280, 21)
	})
	if !bytes.Equal(dec.Payload, []byte("psk noise")) {
		t.Fatalf("impaired PSK payload %q", dec.Payload)
	}
}

func TestPSKCFOTolerance(t *testing.T) {
	sid := SessionID("N0CALL", "W1AW")
	enc, err := EncodeData(0x40, sid, []byte("psk cfo"))
	if err != nil {
		t.Fatal(err)
	}
	for _, hz := range []float64{-40, -20, 20, 40} {
		hz := hz
		t.Run(formatHz(hz), func(t *testing.T) {
			dec := roundTrip(t, enc, func(pcm []int16) []int16 {
				return ApplyFrequencyOffset(pcm, hz)
			})
			if !bytes.Equal(dec.Payload, []byte("psk cfo")) {
				t.Fatalf("CFO %.0f Hz payload %q", hz, dec.Payload)
			}
		})
	}
}

func TestPSKWAVRoundTrip(t *testing.T) {
	for _, typ := range []byte{0x42, 0x44, 0x46, 0x54, 0x74} {
		enc, err := EncodeData(typ, 0x5A, []byte("wav psk"))
		if err != nil {
			t.Fatal(err)
		}
		pcm, err := Modulate(enc, DefaultLeaderMs)
		if err != nil {
			t.Fatal(err)
		}
		path := t.TempDir() + "/" + Name(typ) + ".wav"
		if err := WriteWAVFile(path, pcm); err != nil {
			t.Fatal(err)
		}
		got, err := ReadWAVFile(path)
		if err != nil {
			t.Fatal(err)
		}
		dec, err := Demodulate(got)
		if err != nil {
			t.Fatalf("%s: %v", Name(typ), err)
		}
		if dec.Type != typ || !bytes.Equal(dec.Payload, []byte("wav psk")) {
			t.Fatalf("%s wav decode type=0x%02X payload=%q", Name(typ), dec.Type, dec.Payload)
		}
	}
}

func TestPSKStreamDecoder(t *testing.T) {
	enc, err := EncodeData(0x50, 0x11, []byte("stream psk 500"))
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
	if len(got) != 1 || got[0].Type != 0x50 || !bytes.Equal(got[0].Payload, []byte("stream psk 500")) {
		t.Fatalf("chunked PSK decode %+v", got)
	}
}

func TestPSKFECCarrierRoundTrip(t *testing.T) {
	sid := SessionID("N0CALL", "W1AW")
	enc, err := EncodeData(0x40, sid, []byte("fec carrier payload"))
	if err != nil {
		t.Fatal(err)
	}
	got, err := DecodeBody(0x40, enc.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, []byte("fec carrier payload")) {
		t.Fatalf("FEC payload %q", got)
	}
	// Flip a few body bytes; RS should still recover.
	corrupt := append([]byte(nil), enc.Bytes...)
	corrupt[5] ^= 0xFF
	corrupt[9] ^= 0x7E
	got, err = DecodeBody(0x40, corrupt)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, []byte("fec carrier payload")) {
		t.Fatalf("corrected payload %q", got)
	}
}
