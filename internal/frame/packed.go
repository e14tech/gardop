package frame

import (
	"fmt"
	"strconv"
	"strings"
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
	return pack6Exact(work)
}

// Unpack6 expands a 6-byte ARDOP SIXBIT field and trims trailing spaces.
func Unpack6(b []byte) (string, error) {
	chars, err := unpack6Chars(b)
	if err != nil {
		return "", err
	}
	return strings.TrimRight(string(chars[:]), " "), nil
}

// PackStationID compresses a callsign and optional SSID into 6 bytes using the
// ardopcf StationId layout: 7-character space-padded base callsign plus a
// 1-character SSID with no hyphen.
func PackStationID(s string) ([packed6Size]byte, error) {
	var out [packed6Size]byte
	call, ssidByte, err := parseStationID(s)
	if err != nil {
		return out, err
	}
	return pack6Exact(fmt.Sprintf("%-7.7s%c", call, ssidByte))
}

// UnpackStationID expands a 6-byte station ID into the canonical callsign
// string used by ardopcf. SSID 0 is omitted; numeric SSIDs 1-15 and letter
// SSIDs A-Z are appended as "-N" or "-L".
func UnpackStationID(b []byte) (string, error) {
	chars, err := unpack6Chars(b)
	if err != nil {
		return "", err
	}
	raw := string(chars[:])
	call := strings.TrimRight(raw[:7], " ")
	if call == "" {
		return "", fmt.Errorf("frame: empty station callsign")
	}
	if strings.Contains(call, " ") {
		return "", fmt.Errorf("frame: station callsign contains interior spaces: %q", call)
	}
	if len(call) < 2 || len(call) > 7 {
		return "", fmt.Errorf("frame: station callsign length %d is outside 2-7", len(call))
	}
	return formatStationID(call, raw[7])
}

// CanonicalStationID returns the ardopcf canonical form of a station ID.
func CanonicalStationID(s string) (string, error) {
	packed, err := PackStationID(s)
	if err != nil {
		return "", err
	}
	return UnpackStationID(packed[:])
}

func pack6Exact(work string) ([packed6Size]byte, error) {
	var out [packed6Size]byte
	if len(work) != 8 {
		return out, fmt.Errorf("frame: packed field needs 8 characters")
	}
	if err := compressFour(work[0:4], out[0:3]); err != nil {
		return out, err
	}
	if err := compressFour(work[4:8], out[3:6]); err != nil {
		return out, err
	}
	return out, nil
}

func unpack6Chars(b []byte) ([8]byte, error) {
	var chars [8]byte
	if len(b) < packed6Size {
		return chars, fmt.Errorf("frame: packed field needs 6 bytes")
	}
	decompressFour(b[0:3], chars[0:4])
	decompressFour(b[3:6], chars[4:8])
	return chars, nil
}

func parseStationID(s string) (string, byte, error) {
	s = strings.ToUpper(strings.TrimSpace(s))
	if s == "" {
		return "", 0, fmt.Errorf("frame: empty station ID")
	}
	call, ssid, found := strings.Cut(s, "-")
	if len(call) < 2 || len(call) > 7 {
		return "", 0, fmt.Errorf("frame: station callsign %q must be 2-7 characters", call)
	}
	if strings.Contains(call, " ") {
		return "", 0, fmt.Errorf("frame: station callsign contains spaces: %q", call)
	}
	for i := 0; i < len(call); i++ {
		c := call[i]
		if (c < 'A' || c > 'Z') && (c < '0' || c > '9') {
			return "", 0, fmt.Errorf("frame: station callsign %q has invalid characters", call)
		}
	}
	ssidByte, err := packSSID(ssid, found)
	if err != nil {
		return "", 0, err
	}
	return call, ssidByte, nil
}

func packSSID(ssid string, present bool) (byte, error) {
	if !present || ssid == "" || ssid == "0" {
		return '0', nil
	}
	if len(ssid) == 1 {
		c := ssid[0]
		if c >= '1' && c <= '9' {
			return c, nil
		}
		if c >= 'A' && c <= 'Z' {
			return c, nil
		}
	}
	if n, err := strconv.Atoi(ssid); err == nil && n >= 10 && n <= 15 && ssid == strconv.Itoa(n) {
		return byte('0' + n), nil
	}
	return 0, fmt.Errorf("frame: invalid station SSID %q", ssid)
}

func formatStationID(call string, ssidByte byte) (string, error) {
	switch {
	case ssidByte == '0':
		return call, nil
	case ssidByte >= '1' && ssidByte <= '9', ssidByte >= ':' && ssidByte <= '?':
		return fmt.Sprintf("%s-%d", call, int(ssidByte-'0')), nil
	case ssidByte >= 'A' && ssidByte <= 'Z':
		return fmt.Sprintf("%s-%c", call, ssidByte), nil
	default:
		return "", fmt.Errorf("frame: invalid station SSID byte %q", ssidByte)
	}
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
// callsigns. Inputs are canonicalized to the ardopcf StationId strings
// (SSID 0 omitted) before the CRC-8 hash. 0xFF is remapped to 0 because
// 0xFF is reserved for unconnected frames.
func SessionID(caller, target string) byte {
	id := crc8Session(sessionCallsign(caller) + sessionCallsign(target))
	if id == 0xFF {
		return 0
	}
	return id
}

func sessionCallsign(s string) string {
	if canon, err := CanonicalStationID(s); err == nil {
		return canon
	}
	return strings.ToUpper(strings.TrimSpace(s))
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

// ValidCallsign reports whether s is a packable ARDOP station ID.
func ValidCallsign(s string) bool {
	_, err := PackStationID(s)
	return err == nil
}
