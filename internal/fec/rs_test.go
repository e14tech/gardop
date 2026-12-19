package fec

import (
	"bytes"
	"errors"
	"math/rand"
	"testing"
)

func TestGFFieldSanity(t *testing.T) {
	if gfMul(0, 7) != 0 || gfMul(7, 0) != 0 {
		t.Fatal("multiply by zero")
	}
	if gfMul(1, 0x53) != 0x53 {
		t.Fatal("multiply by one")
	}
	for a := 1; a < 256; a++ {
		if gfMul(byte(a), gfInv(byte(a))) != 1 {
			t.Fatalf("inverse failed for %d", a)
		}
	}
	// α^8 = α^4 + α^3 + α^2 + 1 for poly 0x11D
	if gfExp[8] != 0x1D {
		t.Fatalf("gfExp[8] = 0x%02X, want 0x1D", gfExp[8])
	}
}

func TestRSRoundTripAllARDOPParityLengths(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	for _, rslen := range ARDOPParityLengths {
		data := make([]byte, 16+rslen) // keep well under 255
		rng.Read(data)
		cw, err := EncodeRS(data, rslen)
		if err != nil {
			t.Fatalf("rslen %d encode: %v", rslen, err)
		}
		if len(cw) != len(data)+rslen {
			t.Fatalf("rslen %d: codeword length %d", rslen, len(cw))
		}
		got, ncorr, err := DecodeRS(cw, rslen)
		if err != nil {
			t.Fatalf("rslen %d decode clean: %v", rslen, err)
		}
		if ncorr != 0 {
			t.Fatalf("rslen %d: clean decode reported %d corrections", rslen, ncorr)
		}
		if !bytes.Equal(got, data) {
			t.Fatalf("rslen %d: clean round-trip mismatch", rslen)
		}
	}
}

func TestRSCorrectsUpToT(t *testing.T) {
	rng := rand.New(rand.NewSource(42))
	for _, rslen := range ARDOPParityLengths {
		tCap := rslen / 2
		dataLen := 12
		if rslen >= 32 {
			dataLen = 32
		}
		data := make([]byte, dataLen)
		rng.Read(data)
		cw, err := EncodeRS(data, rslen)
		if err != nil {
			t.Fatal(err)
		}

		// Edge offsets: first byte, last data byte, first parity, last parity.
		edgeSets := [][]int{
			{0},
			{dataLen - 1},
			{dataLen},
			{len(cw) - 1},
		}
		if tCap >= 2 {
			edgeSets = append(edgeSets, []int{0, len(cw) - 1})
		}
		if tCap >= 4 {
			edgeSets = append(edgeSets, []int{0, 1, len(cw) - 2, len(cw) - 1})
		}

		for _, offs := range edgeSets {
			if len(offs) > tCap {
				continue
			}
			corrupt := append([]byte(nil), cw...)
			for _, off := range offs {
				corrupt[off] ^= byte(1 + rng.Intn(255))
			}
			got, ncorr, err := DecodeRS(corrupt, rslen)
			if err != nil {
				t.Fatalf("rslen %d edge %v: %v", rslen, offs, err)
			}
			if ncorr != len(offs) {
				t.Fatalf("rslen %d edge %v: corrected %d, want %d", rslen, offs, ncorr, len(offs))
			}
			if !bytes.Equal(got, data) {
				t.Fatalf("rslen %d edge %v: payload mismatch", rslen, offs)
			}
		}

		// Random offsets, exactly t errors, several trials.
		for trial := 0; trial < 8; trial++ {
			corrupt := append([]byte(nil), cw...)
			perm := rng.Perm(len(cw))
			for i := 0; i < tCap; i++ {
				corrupt[perm[i]] ^= byte(1 + rng.Intn(255))
			}
			got, ncorr, err := DecodeRS(corrupt, rslen)
			if err != nil {
				t.Fatalf("rslen %d trial %d: %v", rslen, trial, err)
			}
			if ncorr != tCap {
				t.Fatalf("rslen %d trial %d: corrected %d, want %d", rslen, trial, ncorr, tCap)
			}
			if !bytes.Equal(got, data) {
				t.Fatalf("rslen %d trial %d: payload mismatch", rslen, trial)
			}
		}
	}
}

func TestRSReportsErrorsBeyondT(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	for _, rslen := range []int{2, 4, 8, 16, 32} {
		tCap := rslen / 2
		data := make([]byte, 20)
		rng.Read(data)
		cw, err := EncodeRS(data, rslen)
		if err != nil {
			t.Fatal(err)
		}
		corrupt := append([]byte(nil), cw...)
		perm := rng.Perm(len(cw))
		for i := 0; i < tCap+1; i++ {
			corrupt[perm[i]] ^= byte(1 + rng.Intn(255))
		}
		_, _, err = DecodeRS(corrupt, rslen)
		if !errors.Is(err, ErrTooManyErrors) {
			t.Fatalf("rslen %d: expected ErrTooManyErrors, got %v", rslen, err)
		}
	}
}

func TestRSRejectsInvalidLengths(t *testing.T) {
	if _, err := EncodeRS([]byte{1, 2, 3}, 0); err == nil {
		t.Fatal("expected error for rslen 0")
	}
	if _, _, err := DecodeRS([]byte{1}, 4); err == nil {
		t.Fatal("expected error for short codeword")
	}
}

func TestRSEmptyishShortMessages(t *testing.T) {
	// ARDOP ID/ConReq/Ping use 12 data bytes + 4 parity.
	data := []byte("N0CALL  FN31")
	if len(data) != 12 {
		t.Fatalf("fixture length %d", len(data))
	}
	cw, err := EncodeRS(data, 4)
	if err != nil {
		t.Fatal(err)
	}
	cw[0] ^= 0xFF
	cw[11] ^= 0x55
	got, ncorr, err := DecodeRS(cw, 4)
	if err != nil {
		t.Fatal(err)
	}
	if ncorr != 2 {
		t.Fatalf("corrected %d, want 2", ncorr)
	}
	if !bytes.Equal(got, data) {
		t.Fatal("payload mismatch")
	}
}
