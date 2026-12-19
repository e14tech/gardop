package fec

import (
	"encoding/hex"
	"testing"
)

func TestRSParityMatchesARDOPReference(t *testing.T) {
	data := make([]byte, 12)
	for i := 0; i < 12; i++ {
		data[i] = byte(i*17 + 3)
	}
	want := map[int]string{
		2:  "77ad",
		4:  "e86e3a93",
		8:  "465e48b86205428d",
		16: "2445ff55fa18ed1d6614659c460e9475",
		32: "482f3af356bbcf214e7f1d8734885cd5150c59f8c3112b62f81ab54a8c05bd73",
		36: "29f0a8b93689d222045ecd0c8735370f6b77feec492bc70312c3e135ef11cf71898fa0ac",
		48: "ea00c983c1c52cc10d50fca97b2c1dc5b9d13894dac3cd2d56302c1d1a3ccc7fa3c790593cfeeef901462b5d0faa4e7e",
		50: "04fb23abff273a802d1365706efde2a046e18d4ac4b05771e782dab9351af5d860dcb78a4707d1fc8f69a508e0dcbe6bf5e1",
		64: "af12646247c9cd527ebe211ae03ae56fb4e6c22f799704c58b615258561ee538c081d4f283f30c7ea234be9d28b042e4d52cb969f274d370cbe66533d32e4249",
	}
	for rslen, hexWant := range want {
		cw, err := EncodeRS(data, rslen)
		if err != nil {
			t.Fatalf("rslen %d: %v", rslen, err)
		}
		got := hex.EncodeToString(cw[12:])
		if got != hexWant {
			t.Errorf("rslen %d parity\n got %s\nwant %s", rslen, got, hexWant)
		}
	}
}
