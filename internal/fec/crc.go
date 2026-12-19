package fec

// CRC-16 parameters used by ARDOP (polynomial x^16 + x^12 + x^5 + 1).
// ardopcf implements this with seed 0xFFFF and the reflected constant 0x8810.
const (
	crcSeed = 0xFFFF
	crcPoly = 0x8810
)

// CRC16 computes the ARDOP CRC-16 of data.
func CRC16(data []byte) uint16 {
	reg := crcSeed
	for _, b := range data {
		mask := 0x80
		for i := 0; i < 8; i++ {
			bit := int(b) & mask
			mask >>= 1
			if reg&0x8000 != 0 {
				if bit != 0 {
					reg = 0xFFFF & (1 + (reg << 1))
				} else {
					reg = 0xFFFF & (reg << 1)
				}
				reg ^= crcPoly
			} else {
				if bit != 0 {
					reg = 0xFFFF & (1 + (reg << 1))
				} else {
					reg = 0xFFFF & (reg << 1)
				}
			}
		}
	}
	return uint16(reg)
}

// AppendCRC16FrameType appends a 2-byte ARDOP CRC whose low byte is XOR-ed
// with the frame type, binding the payload to the declared mode.
func AppendCRC16FrameType(data []byte, frameType byte) []byte {
	crc := CRC16(data)
	out := make([]byte, len(data)+2)
	copy(out, data)
	out[len(data)] = byte(crc >> 8)
	out[len(data)+1] = byte(crc) ^ frameType
	return out
}

// CheckCRC16FrameType reports whether the last two bytes of data are a valid
// ARDOP frame-type-keyed CRC for the preceding bytes.
func CheckCRC16FrameType(data []byte, frameType byte) bool {
	if len(data) < 2 {
		return false
	}
	payload := data[:len(data)-2]
	crc := CRC16(payload)
	return data[len(data)-2] == byte(crc>>8) && data[len(data)-1] == byte(crc)^frameType
}

// CRC8 computes the ARDOP CRC-8 used to derive an 8-bit session ID from the
// concatenated calling and target callsigns. Polynomial x^8+x^7+x^3+x^2+1.
func CRC8(data []byte) byte {
	const poly = 0xC6
	reg := 0xFF
	for _, b := range data {
		val := int(b)
		for i := 7; i >= 0; i-- {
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
