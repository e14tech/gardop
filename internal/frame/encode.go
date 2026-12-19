package frame

import (
	"fmt"

	"github.com/e14tech/gardop/internal/fec"
)

// Encoded is a fully packed ARDOP frame ready for modulation.
type Encoded struct {
	Type      byte
	SessionID byte
	Bytes     []byte // 2-byte header plus body
	Payload   []byte // recovered host payload, if any
}

// EncodeControl packs a short control frame (BREAK, IDLE, DISC, END, rejects, ACK/NAK).
func EncodeControl(frameType, sessionID byte) (Encoded, error) {
	info, ok := Lookup(frameType)
	if !ok {
		return Encoded{}, fmt.Errorf("frame: unknown type 0x%02X", frameType)
	}
	if info.Kind != KindControl && info.Kind != KindDataACK && info.Kind != KindDataNAK {
		return Encoded{}, fmt.Errorf("frame: type %s is not a short control frame", info.Name)
	}
	if info.SessionFF {
		sessionID = 0xFF
	}
	return Encoded{
		Type:      frameType,
		SessionID: sessionID,
		Bytes:     []byte{frameType, frameType ^ sessionID},
	}, nil
}

// EncodeConAck packs a connect-ack with received leader length in milliseconds.
func EncodeConAck(frameType, sessionID byte, leaderMs int) (Encoded, error) {
	info, ok := Lookup(frameType)
	if !ok || info.Name[:6] != "ConAck" {
		return Encoded{}, fmt.Errorf("frame: type 0x%02X is not a ConAck", frameType)
	}
	timing := leaderMs / 10
	if timing < 0 || leaderMs > 2550 {
		timing = 0
	}
	if timing > 255 {
		timing = 255
	}
	b := byte(timing)
	return Encoded{
		Type:      frameType,
		SessionID: sessionID,
		Bytes:     []byte{frameType, frameType ^ sessionID, b, b, b},
	}, nil
}

// EncodePingAck packs S/N and quality into a PingAck body.
func EncodePingAck(snDB, quality int) Encoded {
	var body byte
	if snDB >= 21 {
		body = 0xF8
	} else {
		body = byte(((snDB + 10) & 0x1F) << 3)
	}
	q := (quality - 30) / 10
	if q < 0 {
		q = 0
	}
	body += byte(q & 7)
	return Encoded{
		Type:      0x3D,
		SessionID: 0xFF,
		Bytes:     []byte{0x3D, 0x3D ^ 0xFF, body, body, body},
	}
}

// EncodeID packs an IDFrame with callsign and optional gridsquare.
func EncodeID(call, grid string) (Encoded, error) {
	pa, err := PackStationID(call)
	if err != nil {
		return Encoded{}, err
	}
	pb, err := Pack6(grid)
	if err != nil {
		return Encoded{}, err
	}
	return encodePackedPair(0x30, pa, pb)
}

// EncodeConReq packs a connect request. frameType must be a ConReq type.
func EncodeConReq(frameType byte, caller, target string) (Encoded, error) {
	info, ok := Lookup(frameType)
	if !ok || info.Kind != KindConnect || info.DataLen != 12 {
		return Encoded{}, fmt.Errorf("frame: type 0x%02X is not a ConReq", frameType)
	}
	return encodeStationPair(frameType, caller, target)
}

// EncodePing packs a Ping frame.
func EncodePing(caller, target string) (Encoded, error) {
	return encodeStationPair(0x3E, caller, target)
}

func encodeStationPair(frameType byte, caller, target string) (Encoded, error) {
	pa, err := PackStationID(caller)
	if err != nil {
		return Encoded{}, err
	}
	pb, err := PackStationID(target)
	if err != nil {
		return Encoded{}, err
	}
	return encodePackedPair(frameType, pa, pb)
}

func encodePackedPair(frameType byte, a, b [packed6Size]byte) (Encoded, error) {
	body := make([]byte, 12)
	copy(body[0:6], a[:])
	copy(body[6:12], b[:])
	coded, err := fec.EncodeRS(body, 4)
	if err != nil {
		return Encoded{}, err
	}
	out := make([]byte, 2+len(coded))
	out[0] = frameType
	out[1] = frameType ^ 0xFF
	copy(out[2:], coded)
	return Encoded{Type: frameType, SessionID: 0xFF, Bytes: out, Payload: body}, nil
}

// DecodeStationPair unpacks the two 6-byte fields of a ConReq or Ping payload.
func DecodeStationPair(payload []byte) (caller, target string, err error) {
	if len(payload) < 12 {
		return "", "", fmt.Errorf("frame: station pair needs 12 bytes")
	}
	caller, err = UnpackStationID(payload[0:6])
	if err != nil {
		return "", "", err
	}
	target, err = UnpackStationID(payload[6:12])
	if err != nil {
		return "", "", err
	}
	return caller, target, nil
}

// DecodeIDPayload unpacks an IDFrame callsign and gridsquare.
func DecodeIDPayload(payload []byte) (call, grid string, err error) {
	if len(payload) < 12 {
		return "", "", fmt.Errorf("frame: ID payload needs 12 bytes")
	}
	call, err = UnpackStationID(payload[0:6])
	if err != nil {
		return "", "", err
	}
	grid, err = Unpack6(payload[6:12])
	if err != nil {
		return "", "", err
	}
	return call, grid, nil
}

// EncodeData packs a 4FSK or PSK/QAM data frame. Each carrier (or 600-baud
// block) is independently length-prefixed, CRC-16 keyed by frame type, and
// Reed-Solomon protected, matching the ardopcf wire format.
func EncodeData(frameType, sessionID byte, payload []byte) (Encoded, error) {
	info, ok := Lookup(frameType)
	if !ok || info.Kind != KindData {
		return Encoded{}, fmt.Errorf("frame: type 0x%02X is not a data frame", frameType)
	}
	capBytes := DataCapacity(frameType)
	if len(payload) > capBytes {
		return Encoded{}, fmt.Errorf("frame: payload %d exceeds %s capacity %d", len(payload), info.Name, capBytes)
	}

	var body []byte
	if info.Baud == 600 {
		blocks := 1
		dataLen := info.DataLen
		rsLen := info.RSLen
		if info.DataLen == 600 {
			blocks = 3
			dataLen = 200
			rsLen = 50
		}
		off := 0
		for i := 0; i < blocks; i++ {
			chunk := payload[off:]
			if len(chunk) > dataLen {
				chunk = chunk[:dataLen]
			}
			blk, err := encodeCarrier(frameType, dataLen, rsLen, chunk)
			if err != nil {
				return Encoded{}, err
			}
			body = append(body, blk...)
			off += len(chunk)
			if off > len(payload) {
				off = len(payload)
			}
		}
	} else {
		off := 0
		for c := 0; c < info.Carriers; c++ {
			chunk := payload[off:]
			if len(chunk) > info.DataLen {
				chunk = chunk[:info.DataLen]
			}
			blk, err := encodeCarrier(frameType, info.DataLen, info.RSLen, chunk)
			if err != nil {
				return Encoded{}, err
			}
			body = append(body, blk...)
			off += len(chunk)
			if off > len(payload) {
				off = len(payload)
			}
		}
	}

	out := make([]byte, 2+len(body))
	out[0] = frameType
	out[1] = frameType ^ sessionID
	copy(out[2:], body)
	return Encoded{Type: frameType, SessionID: sessionID, Bytes: out, Payload: append([]byte(nil), payload...)}, nil
}

func encodeCarrier(frameType byte, dataLen, rsLen int, chunk []byte) ([]byte, error) {
	raw := make([]byte, dataLen+1)
	raw[0] = byte(len(chunk))
	copy(raw[1:], chunk)
	withCRC := fec.AppendCRC16FrameType(raw, frameType)
	return fec.EncodeRS(withCRC, rsLen)
}

// DecodeBody recovers the host payload (or packed control bytes) from encoded frame bytes.
func DecodeBody(frameType byte, encoded []byte) ([]byte, error) {
	info, ok := Lookup(frameType)
	if !ok {
		return nil, fmt.Errorf("frame: unknown type 0x%02X", frameType)
	}
	if len(encoded) < 2 {
		return nil, fmt.Errorf("frame: encoded frame too short")
	}
	body := encoded[2:]
	switch info.Kind {
	case KindDataACK, KindDataNAK, KindControl:
		return nil, nil
	case KindConnect, KindPing:
		if info.RSLen == 0 {
			if len(body) < info.DataLen {
				return nil, fmt.Errorf("frame: short %s body", info.Name)
			}
			return append([]byte(nil), body[:info.DataLen]...), nil
		}
		fallthrough
	case KindID:
		if len(body) < info.DataLen+info.RSLen {
			return nil, fmt.Errorf("frame: short %s body", info.Name)
		}
		data, _, err := fec.DecodeRS(body[:info.DataLen+info.RSLen], info.RSLen)
		return data, err
	case KindData:
		return decodeDataBody(info, body)
	}
	return nil, fmt.Errorf("frame: unhandled type %s", info.Name)
}

func decodeDataBody(info Info, body []byte) ([]byte, error) {
	var payload []byte
	if info.Baud == 600 {
		blocks := 1
		dataLen := info.DataLen
		rsLen := info.RSLen
		if info.DataLen == 600 {
			blocks = 3
			dataLen = 200
			rsLen = 50
		}
		need := blocks * (dataLen + 3 + rsLen)
		if len(body) < need {
			return nil, fmt.Errorf("frame: short 600-baud body")
		}
		for i := 0; i < blocks; i++ {
			off := i * (dataLen + 3 + rsLen)
			chunk, err := decodeCarrier(info.Type, dataLen, rsLen, body[off:off+dataLen+3+rsLen])
			if err != nil {
				return nil, err
			}
			payload = append(payload, chunk...)
		}
		return payload, nil
	}
	need := info.Carriers * (info.DataLen + 3 + info.RSLen)
	if len(body) < need {
		return nil, fmt.Errorf("frame: short data body")
	}
	for c := 0; c < info.Carriers; c++ {
		off := c * (info.DataLen + 3 + info.RSLen)
		chunk, err := decodeCarrier(info.Type, info.DataLen, info.RSLen, body[off:off+info.DataLen+3+info.RSLen])
		if err != nil {
			return nil, err
		}
		payload = append(payload, chunk...)
	}
	return payload, nil
}

func decodeCarrier(frameType byte, dataLen, rsLen int, block []byte) ([]byte, error) {
	corrected, _, err := fec.DecodeRS(block, rsLen)
	if err != nil {
		return nil, err
	}
	if !fec.CheckCRC16FrameType(corrected, frameType) {
		return nil, fmt.Errorf("frame: CRC mismatch for type 0x%02X", frameType)
	}
	n := int(corrected[0])
	if n > dataLen {
		return nil, fmt.Errorf("frame: byte count %d exceeds %d", n, dataLen)
	}
	return append([]byte(nil), corrected[1:1+n]...), nil
}
