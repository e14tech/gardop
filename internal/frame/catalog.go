// Package frame implements the ARDOP 1 frame catalog, 12 kHz 4FSK and
// multi-carrier PSK/QAM modem, payload codecs, and 16-bit PCM WAV I/O.
package frame

import "fmt"

const (
	SampleRate      = 12000
	CenterHz        = 1500
	LeaderToneLow   = 1475
	LeaderToneHigh  = 1525
	DefaultLeaderMs = 240
)

// Modulation identifies the on-air modulation of a frame body.
type Modulation string

const (
	ModNone  Modulation = ""
	Mod4FSK  Modulation = "4FSK"
	Mod4PSK  Modulation = "4PSK"
	Mod8PSK  Modulation = "8PSK"
	Mod16QAM Modulation = "16QAM"
)

// Kind classifies a frame for the host and ARQ layers.
type Kind int

const (
	KindUnknown Kind = iota
	KindDataACK
	KindDataNAK
	KindControl
	KindConnect
	KindID
	KindPing
	KindData
)

// Info describes one ARDOP frame type.
type Info struct {
	Type       byte
	Name       string
	Kind       Kind
	Mod        Modulation
	Carriers   int
	Baud       int
	DataLen    int // payload bytes per carrier (or total for control payloads)
	RSLen      int // RS parity bytes per carrier
	Bandwidth  int // nominal occupied bandwidth in Hz
	Odd        bool
	SessionFF  bool // unconnected frames force session ID 0xFF
	QualThresh int
}

// Catalog is the complete ARDOP 1 / ardopcf frame-type table.
var Catalog [256]Info

func init() {
	for i := 0; i < 32; i++ {
		Catalog[i] = Info{
			Type: byte(i), Name: "DataNAK", Kind: KindDataNAK,
			Mod: Mod4FSK, Carriers: 1, Baud: 50, Bandwidth: 200,
			Odd: i&1 != 0, QualThresh: 40,
		}
	}
	for i := 0xE0; i <= 0xFF; i++ {
		Catalog[i] = Info{
			Type: byte(i), Name: "DataACK", Kind: KindDataACK,
			Mod: Mod4FSK, Carriers: 1, Baud: 50, Bandwidth: 200,
			Odd: i&1 != 0, QualThresh: 40,
		}
	}

	set := func(t byte, name string, kind Kind, mod Modulation, car, baud, data, rs, bw, q int, sessFF bool) {
		Catalog[t] = Info{
			Type: t, Name: name, Kind: kind, Mod: mod, Carriers: car, Baud: baud,
			DataLen: data, RSLen: rs, Bandwidth: bw, Odd: t&1 != 0,
			SessionFF: sessFF, QualThresh: q,
		}
	}

	set(0x23, "BREAK", KindControl, Mod4FSK, 1, 50, 0, 0, 200, 60, false)
	set(0x24, "IDLE", KindControl, Mod4FSK, 1, 50, 0, 0, 200, 60, false)
	set(0x29, "DISC", KindControl, Mod4FSK, 1, 50, 0, 0, 200, 60, false)
	set(0x2C, "END", KindControl, Mod4FSK, 1, 50, 0, 0, 200, 60, false)
	set(0x2D, "ConRejBusy", KindControl, Mod4FSK, 1, 50, 0, 0, 200, 60, false)
	set(0x2E, "ConRejBW", KindControl, Mod4FSK, 1, 50, 0, 0, 200, 60, false)

	set(0x30, "IDFrame", KindID, Mod4FSK, 1, 50, 12, 4, 200, 50, true)
	set(0x31, "ConReq200M", KindConnect, Mod4FSK, 1, 50, 12, 4, 200, 50, true)
	set(0x32, "ConReq500M", KindConnect, Mod4FSK, 1, 50, 12, 4, 200, 50, true)
	set(0x33, "ConReq1000M", KindConnect, Mod4FSK, 1, 50, 12, 4, 200, 50, true)
	set(0x34, "ConReq2000M", KindConnect, Mod4FSK, 1, 50, 12, 4, 200, 50, true)
	set(0x35, "ConReq200F", KindConnect, Mod4FSK, 1, 50, 12, 4, 200, 50, true)
	set(0x36, "ConReq500F", KindConnect, Mod4FSK, 1, 50, 12, 4, 200, 50, true)
	set(0x37, "ConReq1000F", KindConnect, Mod4FSK, 1, 50, 12, 4, 200, 50, true)
	set(0x38, "ConReq2000F", KindConnect, Mod4FSK, 1, 50, 12, 4, 200, 50, true)
	set(0x39, "ConAck200", KindConnect, Mod4FSK, 1, 50, 3, 0, 200, 50, false)
	set(0x3A, "ConAck500", KindConnect, Mod4FSK, 1, 50, 3, 0, 200, 50, false)
	set(0x3B, "ConAck1000", KindConnect, Mod4FSK, 1, 50, 3, 0, 200, 50, false)
	set(0x3C, "ConAck2000", KindConnect, Mod4FSK, 1, 50, 3, 0, 200, 50, false)
	set(0x3D, "PingAck", KindPing, Mod4FSK, 1, 50, 3, 0, 200, 50, true)
	set(0x3E, "Ping", KindPing, Mod4FSK, 1, 50, 12, 4, 200, 50, true)

	data := func(even byte, name string, mod Modulation, car, baud, dataLen, rs, bw int) {
		set(even, name+".E", KindData, mod, car, baud, dataLen, rs, bw, 30, false)
		set(even+1, name+".O", KindData, mod, car, baud, dataLen, rs, bw, 30, false)
	}

	data(0x40, "4PSK.200.100", Mod4PSK, 1, 100, 64, 32, 200)
	data(0x42, "4PSK.200.100S", Mod4PSK, 1, 100, 16, 8, 200)
	data(0x44, "8PSK.200.100", Mod8PSK, 1, 100, 108, 36, 200)
	data(0x46, "16QAM.200.100", Mod16QAM, 1, 100, 128, 64, 200)
	data(0x48, "4FSK.200.50S", Mod4FSK, 1, 50, 16, 4, 200)
	data(0x4A, "4FSK.500.100", Mod4FSK, 1, 100, 64, 16, 500)
	data(0x4C, "4FSK.500.100S", Mod4FSK, 1, 100, 32, 8, 500)

	data(0x50, "4PSK.500.100", Mod4PSK, 2, 100, 64, 32, 500)
	data(0x52, "8PSK.500.100", Mod8PSK, 2, 100, 108, 36, 500)
	data(0x54, "16QAM.500.100", Mod16QAM, 2, 100, 128, 64, 500)

	data(0x60, "4PSK.1000.100", Mod4PSK, 4, 100, 64, 32, 1000)
	data(0x62, "8PSK.1000.100", Mod8PSK, 4, 100, 108, 36, 1000)
	data(0x64, "16QAM.1000.100", Mod16QAM, 4, 100, 128, 64, 1000)

	data(0x70, "4PSK.2000.100", Mod4PSK, 8, 100, 64, 32, 2000)
	data(0x72, "8PSK.2000.100", Mod8PSK, 8, 100, 108, 36, 2000)
	data(0x74, "16QAM.2000.100", Mod16QAM, 8, 100, 128, 64, 2000)

	data(0x7A, "4FSK.2000.600", Mod4FSK, 1, 600, 600, 150, 2000)
	data(0x7C, "4FSK.2000.600S", Mod4FSK, 1, 600, 200, 50, 2000)
}

// Lookup returns the catalog entry for a frame type.
func Lookup(t byte) (Info, bool) {
	info := Catalog[t]
	if info.Name == "" {
		return Info{}, false
	}
	return info, true
}

// MustLookup returns the catalog entry or panics if the type is unused.
func MustLookup(t byte) Info {
	info, ok := Lookup(t)
	if !ok {
		panic(fmt.Sprintf("frame: unknown type 0x%02X", t))
	}
	return info
}

// Name returns the ARDOP frame name, including DataACK/DataNAK ranges.
func Name(t byte) string {
	if info, ok := Lookup(t); ok {
		return info.Name
	}
	return fmt.Sprintf("Unknown.0x%02X", t)
}

// IsData reports whether t is a data frame (even or odd).
func IsData(t byte) bool {
	info, ok := Lookup(t)
	return ok && info.Kind == KindData
}

// Is4FSK reports whether the frame body (if any) is 4FSK.
func Is4FSK(t byte) bool {
	info, ok := Lookup(t)
	return ok && info.Mod == Mod4FSK
}

// IsPSK reports whether the frame body is 4PSK, 8PSK, or 16QAM.
func IsPSK(t byte) bool {
	info, ok := Lookup(t)
	return ok && (info.Mod == Mod4PSK || info.Mod == Mod8PSK || info.Mod == Mod16QAM)
}

// BitsPerSymbol returns the payload bits carried by one PSK/QAM symbol.
func BitsPerSymbol(mod Modulation) int {
	switch mod {
	case Mod4PSK:
		return 2
	case Mod8PSK:
		return 3
	case Mod16QAM:
		return 4
	default:
		return 0
	}
}

// PSKCarrierHz returns the ARDOP 100-baud carrier plan for 1, 2, 4, or 8 carriers.
func PSKCarrierHz(n int) []float64 {
	switch n {
	case 1:
		return []float64{1500}
	case 2:
		return []float64{1400, 1600}
	case 4:
		return []float64{1200, 1400, 1600, 1800}
	case 8:
		return []float64{800, 1000, 1200, 1400, 1600, 1800, 2000, 2200}
	default:
		return nil
	}
}

// PSKBodySymbols is the number of 100-baud symbols in a PSK/QAM body,
// including the leading phase-0 reference symbol on each carrier.
func PSKBodySymbols(t byte) int {
	info, ok := Lookup(t)
	if !ok || BitsPerSymbol(info.Mod) == 0 {
		return 0
	}
	per := info.DataLen + 3 + info.RSLen
	return 1 + per*8/BitsPerSymbol(info.Mod)
}

// DataCapacity returns the maximum host payload bytes for a data frame.
func DataCapacity(t byte) int {
	info, ok := Lookup(t)
	if !ok || info.Kind != KindData {
		return 0
	}
	return info.DataLen * info.Carriers
}

// EncodedBodyLen returns the number of encoded body bytes after the 2-byte header.
func EncodedBodyLen(t byte) int {
	info, ok := Lookup(t)
	if !ok {
		return 0
	}
	switch info.Kind {
	case KindDataACK, KindDataNAK, KindControl:
		return 0
	case KindConnect:
		if info.DataLen == 3 {
			return 3 // ConAck / PingAck repeated timing or quality
		}
		return info.DataLen + info.RSLen
	case KindID, KindPing:
		return info.DataLen + info.RSLen
	case KindData:
		if info.Baud == 600 {
			blocks := 1
			if info.DataLen == 600 {
				blocks = 3
			}
			per := info.DataLen/blocks + 3 + info.RSLen/blocks
			return per * blocks
		}
		return info.Carriers * (info.DataLen + 3 + info.RSLen)
	}
	return 0
}

// TypeParity is the ARDOP frame-type parity symbol: XOR of the four dibits, seeded with 1.
func TypeParity(t byte) byte {
	sum := byte(1)
	mask := byte(0xC0)
	for k := 0; k < 4; k++ {
		sum ^= (mask & t) >> (2 * (3 - k))
		mask >>= 2
	}
	return sum & 0x3
}

// ACKType encodes a DataACK with quality 0-100 into the 0xE0-0xFF range.
func ACKType(quality int) byte {
	if quality > 100 {
		quality = 100
	}
	scaled := quality/2 - 19
	if scaled < 0 {
		scaled = 0
	}
	if scaled > 31 {
		scaled = 31
	}
	return byte(0xE0 + scaled)
}

// NAKType encodes a DataNAK with quality 0-100 into the 0x00-0x1F range.
func NAKType(quality int) byte {
	scaled := quality/2 - 19
	if scaled < 0 {
		scaled = 0
	}
	if scaled > 31 {
		scaled = 31
	}
	return byte(scaled)
}

// QualityFromACKNAK recovers the reported quality (38-100) from an ACK/NAK type.
func QualityFromACKNAK(t byte) int {
	return 38 + 2*int(t&0x1F)
}
