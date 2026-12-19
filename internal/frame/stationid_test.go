package frame

import (
	"encoding/hex"
	"testing"
)

func TestPackUnpackStationID(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"KE0CPH", "KE0CPH"},
		{"N0CALL", "N0CALL"},
		{"W1AW", "W1AW"},
		{"n0call", "N0CALL"},
		{"N0CALL-0", "N0CALL"},
		{"N0CALL-1", "N0CALL-1"},
		{"N0CALL-7", "N0CALL-7"},
		{"N0CALL-9", "N0CALL-9"},
		{"N0CALL-10", "N0CALL-10"},
		{"N0CALL-15", "N0CALL-15"},
		{"N0CALL-A", "N0CALL-A"},
		{"N0CALL-Z", "N0CALL-Z"},
		{"VA3TEST-12", "VA3TEST-12"},
		{"VA3TEST", "VA3TEST"},
		{"AA", "AA"},
		{"aa-15", "AA-15"},
	}
	for _, tc := range cases {
		packed, err := PackStationID(tc.in)
		if err != nil {
			t.Fatalf("PackStationID(%q): %v", tc.in, err)
		}
		got, err := UnpackStationID(packed[:])
		if err != nil {
			t.Fatalf("UnpackStationID(%q): %v", tc.in, err)
		}
		if got != tc.want {
			t.Fatalf("round-trip %q = %q, want %q", tc.in, got, tc.want)
		}
		canon, err := CanonicalStationID(tc.in)
		if err != nil {
			t.Fatalf("CanonicalStationID(%q): %v", tc.in, err)
		}
		if canon != tc.want {
			t.Fatalf("CanonicalStationID(%q) = %q, want %q", tc.in, canon, tc.want)
		}
	}
}

func TestPackStationIDArdopcfVectors(t *testing.T) {
	// Wire bytes from ardopcf test_StationId.c / CompressCallsign().
	vectors := []struct {
		id, hex string
	}{
		{"A1A", "851840000010"},
		{"A1A-1", "851840000011"},
		{"N0CALL", "b908e1b2c010"},
		{"N0CALL-0", "b908e1b2c010"},
		{"N0CALL-A", "b908e1b2c021"},
		{"N0CALL-Z", "b908e1b2c03a"},
	}
	for _, tc := range vectors {
		packed, err := PackStationID(tc.id)
		if err != nil {
			t.Fatalf("PackStationID(%q): %v", tc.id, err)
		}
		got := hex.EncodeToString(packed[:])
		if got != tc.hex {
			t.Fatalf("PackStationID(%q) = %s, want %s", tc.id, got, tc.hex)
		}
		raw, err := hex.DecodeString(tc.hex)
		if err != nil {
			t.Fatal(err)
		}
		unpacked, err := UnpackStationID(raw)
		if err != nil {
			t.Fatalf("UnpackStationID(%s): %v", tc.hex, err)
		}
		want, err := CanonicalStationID(tc.id)
		if err != nil {
			t.Fatal(err)
		}
		if unpacked != want {
			t.Fatalf("UnpackStationID(%s) = %q, want %q", tc.hex, unpacked, want)
		}
	}
}

func TestPackStationIDDiffersFromPack6(t *testing.T) {
	station, err := PackStationID("N0CALL")
	if err != nil {
		t.Fatal(err)
	}
	grid, err := Pack6("N0CALL")
	if err != nil {
		t.Fatal(err)
	}
	if station == grid {
		t.Fatal("station ID packing must use SSID byte, not raw Pack6 padding")
	}
	plain, err := Unpack6(station[:])
	if err != nil {
		t.Fatal(err)
	}
	if plain != "N0CALL 0" {
		t.Fatalf("raw Unpack6 of packed station ID = %q, want %q", plain, "N0CALL 0")
	}
}

func TestPackStationIDInvalid(t *testing.T) {
	invalid := []string{
		"",
		"X",
		"CAFECAFE",
		"N0 CALL",
		"N0CALL-16",
		"N0CALL--1",
		"N0CALL-1A",
		"N0CALL-AB",
		"N0CALL-!",
		"!!!",
		"A-1-A",
		"N0CALL-01",
	}
	for _, s := range invalid {
		if _, err := PackStationID(s); err == nil {
			t.Errorf("PackStationID(%q) succeeded, want error", s)
		}
		if ValidCallsign(s) {
			t.Errorf("ValidCallsign(%q) = true, want false", s)
		}
	}
}

func TestUnpackStationIDInvalid(t *testing.T) {
	if _, err := UnpackStationID([]byte{1, 2, 3}); err == nil {
		t.Fatal("short buffer should fail")
	}

	empty, err := Pack6("")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := UnpackStationID(empty[:]); err == nil {
		t.Fatal("empty callsign should fail")
	}

	interior, err := pack6Exact("N0 CALL0")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := UnpackStationID(interior[:]); err == nil {
		t.Fatal("interior spaces should fail")
	}

	badSSID, err := pack6Exact("N0CALL @")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := UnpackStationID(badSSID[:]); err == nil {
		t.Fatal("invalid SSID byte should fail")
	}

	shortCall, err := pack6Exact("X      0")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := UnpackStationID(shortCall[:]); err == nil {
		t.Fatal("1-character callsign should fail")
	}
}

func TestSessionIDUsesCanonicalCallsigns(t *testing.T) {
	if SessionID("N0CALL-0", "W1AW") != SessionID("N0CALL", "W1AW") {
		t.Fatal("SSID 0 must hash as the bare callsign")
	}
	if SessionID("n0call-7", "w1aw-a") != SessionID("N0CALL-7", "W1AW-A") {
		t.Fatal("session ID should ignore input case")
	}
	if SessionID("N0CALL-7", "W1AW") == SessionID("N0CALL", "W1AW") {
		t.Fatal("numeric SSID must change the session ID")
	}
}

func TestCallsignFrameRoundTripSSIDs(t *testing.T) {
	ids := [][2]string{
		{"N0CALL", "W1AW"},
		{"KE0CPH-7", "W1AW-12"},
		{"VA3TEST-12", "N0CALL-A"},
		{"W1AW-A", "KE0CPH"},
	}
	for _, pair := range ids {
		caller, target := pair[0], pair[1]
		wantCaller, err := CanonicalStationID(caller)
		if err != nil {
			t.Fatal(err)
		}
		wantTarget, err := CanonicalStationID(target)
		if err != nil {
			t.Fatal(err)
		}

		id, err := EncodeID(caller, "FN31")
		if err != nil {
			t.Fatalf("EncodeID(%q): %v", caller, err)
		}
		dec := roundTrip(t, id, nil)
		gotCall, grid, err := DecodeIDPayload(dec.Payload)
		if err != nil {
			t.Fatal(err)
		}
		if gotCall != wantCaller || grid != "FN31" {
			t.Fatalf("IDFrame %q/%q, want %q/FN31", gotCall, grid, wantCaller)
		}

		req, err := EncodeConReq(0x32, caller, target)
		if err != nil {
			t.Fatalf("EncodeConReq(%q,%q): %v", caller, target, err)
		}
		dec = roundTrip(t, req, nil)
		gotCaller, gotTarget, err := DecodeStationPair(dec.Payload)
		if err != nil {
			t.Fatal(err)
		}
		if gotCaller != wantCaller || gotTarget != wantTarget {
			t.Fatalf("ConReq %q>%q, want %q>%q", gotCaller, gotTarget, wantCaller, wantTarget)
		}

		ping, err := EncodePing(caller, target)
		if err != nil {
			t.Fatalf("EncodePing(%q,%q): %v", caller, target, err)
		}
		dec = roundTrip(t, ping, nil)
		gotCaller, gotTarget, err = DecodeStationPair(dec.Payload)
		if err != nil {
			t.Fatal(err)
		}
		if gotCaller != wantCaller || gotTarget != wantTarget {
			t.Fatalf("Ping %q>%q, want %q>%q", gotCaller, gotTarget, wantCaller, wantTarget)
		}
	}
}

func TestConRejUsesPendingSessionID(t *testing.T) {
	sid := SessionID("N0CALL-7", "W1AW-12")
	if sid == 0xFF {
		t.Fatal("pending session ID must not be 0xFF")
	}
	for _, typ := range []byte{0x2D, 0x2E} {
		info := MustLookup(typ)
		if info.SessionFF {
			t.Fatalf("%s still forces session ID 0xFF", info.Name)
		}
		enc, err := EncodeControl(typ, sid)
		if err != nil {
			t.Fatal(err)
		}
		if enc.SessionID != sid {
			t.Fatalf("%s session 0x%02X, want pending 0x%02X", info.Name, enc.SessionID, sid)
		}
		if enc.Bytes[1] != typ^sid {
			t.Fatalf("%s header XOR used 0x%02X, want 0x%02X", info.Name, enc.Bytes[1], typ^sid)
		}
		dec := roundTrip(t, enc, nil)
		if dec.SessionID != sid {
			t.Fatalf("decoded %s session 0x%02X, want 0x%02X", info.Name, dec.SessionID, sid)
		}
	}

	ff, err := EncodeControl(0x2D, 0xFF)
	if err != nil {
		t.Fatal(err)
	}
	if ff.SessionID != 0xFF {
		t.Fatalf("explicit 0xFF should still be encodable, got 0x%02X", ff.SessionID)
	}
}
