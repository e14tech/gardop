package frame

import (
	"fmt"
	"strings"
	"unicode"
)

const packed6Size = 6

// Pack6 compresses up to 8 ASCII characters into 6 bytes using ARDOP DEC SIXBIT.
func Pack6(s string) ([packed6Size]byte, error) {
	var out [packed6Size]byte
	s = strings.ToUpper(strings.TrimSpace(s))
	if len(s) > 8 {
		return out, fmt.Errorf("frame: packed field longer than 8 characters: %q", s)
	}
	work := fmt.Sprintf("%-8s", s)
	if err := compressFour(work[0:4], out[0:3]); err != nil {
		return out, err
	}
	if err := compressFour(work[4:8], out[3:6]); err != nil {
		return out, err
	}
	return out, nil
}

// Unpack6 expands a 6-byte ARDOP SIXBIT field and trims trailing spaces.
func Unpack6(b []byte) (string, error) {
	if len(b) < packed6Size {
		return "", fmt.Errorf("frame: packed field needs 6 bytes")
	}
	var chars [8]byte
	decompressFour(b[0:3], chars[0:4])
	decompressFour(b[3:6], chars[4:8])
	return strings.TrimRight(string(chars[:]), " "), nil
}

func compressFour(in string, out []byte) error {
	var pack uint32
	for i := 0; i < 4; i++ {
		b := in[i]
		switch {
		case b >= 32 && b <= '_':
			b = b - 32
		case b >= 'a' && b <= 'z':
			b = b - ('a' - 'A') - 32
		default:
			return fmt.Errorf("frame: character %q is not SIXBIT-encodable", in[i])
		}
		pack = (pack << 6) | uint32(b&0x3F)
	}
	out[2] = byte(pack)
	out[1] = byte(pack >> 8)
	out[0] = byte(pack >> 16)
	return nil
}

func decompressFour(in []byte, out []byte) {
	unpack := uint32(in[0])<<16 | uint32(in[1])<<8 | uint32(in[2])
	for i := 3; i >= 0; i-- {
		out[i] = byte(unpack&0x3F) + 32
		unpack >>= 6
	}
}

// SessionID derives the 8-bit ARDOP session ID from the calling and target
// callsigns. 0xFF is remapped to 0 because 0xFF is reserved for unconnected frames.
func SessionID(caller, target string) byte {
	id := crc8Session(strings.ToUpper(caller) + strings.ToUpper(target))
	if id == 0xFF {
		return 0
	}
	return id
}

func crc8Session(s string) byte {
	const poly = 0xC6
	reg := 0xFF
	for i := 0; i < len(s); i++ {
		val := int(s[i])
		for bitn := 7; bitn >= 0; bitn-- {
			bit := val&0x80 != 0
			val <<= 1
			if reg&0x80 == 0x80 {
				if bit {
					reg = 0xFF & (1 + (reg << 1))
				} else {
					reg = 0xFF & (reg << 1)
				}
				reg ^= poly
			} else {
				if bit {
					reg = 0xFF & (1 + (reg << 1))
				} else {
					reg = 0xFF & (reg << 1)
				}
			}
		}
	}
	return byte(reg)
}

// ValidCallsign reports whether s looks like an ARDOP station ID.
func ValidCallsign(s string) bool {
	s = strings.ToUpper(strings.TrimSpace(s))
	if s == "" {
		return false
	}
	call, ssid, found := strings.Cut(s, "-")
	if len(call) < 2 || len(call) > 7 {
		return false
	}
	for _, r := range call {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			return false
		}
	}
	if !found {
		return true
	}
	if len(ssid) == 0 || len(ssid) > 2 {
		return false
	}
	for _, r := range ssid {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			return false
		}
	}
	return true
}
