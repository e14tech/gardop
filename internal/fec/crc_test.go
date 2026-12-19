package fec

import (
	"bytes"
	"testing"
)

func TestCRC16KnownVectors(t *testing.T) {
	// Vectors reproduced from the ARDOP GenCRC16 algorithm.
	if got := CRC16([]byte("123456789")); got != 0x0E59 {
		t.Fatalf("CRC16(123456789) = 0x%04X, want 0x0E59", got)
	}
	if got := CRC16([]byte("ARDOP frame payload")); got != 0x4C24 {
		t.Fatalf("CRC16(ARDOP frame payload) = 0x%04X, want 0x4C24", got)
	}
}

func TestCRC16FrameTypeRoundTrip(t *testing.T) {
	payload := []byte{0x05, 'h', 'e', 'l', 'l', 'o'}
	framed := AppendCRC16FrameType(payload, 0x48)
	if !CheckCRC16FrameType(framed, 0x48) {
		t.Fatal("expected CRC to validate for matching frame type")
	}
	if CheckCRC16FrameType(framed, 0x49) {
		t.Fatal("CRC should fail when the frame type key is wrong")
	}
	framed[2] ^= 0x01
	if CheckCRC16FrameType(framed, 0x48) {
		t.Fatal("CRC should fail after a payload bit flip")
	}
}

func TestCRC8SessionMaterial(t *testing.T) {
	a := CRC8([]byte("N0CALLW1AW"))
	b := CRC8([]byte("N0CALLW1AW"))
	if a != b {
		t.Fatal("CRC8 should be deterministic")
	}
	if CRC8([]byte("N0CALLW1AW")) == CRC8([]byte("W1AWN0CALL")) {
		t.Fatal("CRC8 should depend on callsign order")
	}
}

func TestAppendCRCDoesNotMutateInput(t *testing.T) {
	in := []byte{1, 2, 3}
	orig := append([]byte(nil), in...)
	_ = AppendCRC16FrameType(in, 0x40)
	if !bytes.Equal(in, orig) {
		t.Fatal("AppendCRC16FrameType mutated its input")
	}
}
