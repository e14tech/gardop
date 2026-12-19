package frame

// StreamDecoder accumulates 12 kHz PCM and emits every complete ARDOP frame
// that can be located. It is the live-audio counterpart of DemodulateAll.
type StreamDecoder struct {
	buf     []int16
	maxKeep int
}

// NewStreamDecoder returns a decoder that retains a few seconds of audio
// while searching for leaders.
func NewStreamDecoder() *StreamDecoder {
	return &StreamDecoder{maxKeep: SampleRate * 8}
}

// Feed appends samples and returns any newly decoded frames.
func (d *StreamDecoder) Feed(samples []int16) []Decoded {
	ok, _ := d.FeedFrames(samples)
	return ok
}

// FeedFrames returns successfully decoded frames and frames whose header
// locked but whose body failed CRC/RS so the ARQ layer can NAK.
func (d *StreamDecoder) FeedFrames(samples []int16) (ok, failed []Decoded) {
	if len(samples) == 0 {
		return nil, nil
	}
	d.buf = append(d.buf, samples...)
	for {
		if len(d.buf) < 240*8 {
			break
		}
		start, freqOff, found := findLeader(d.buf)
		if !found {
			d.trimIdle()
			break
		}
		if start+12*240+10*240 > len(d.buf) {
			d.keepFrom(start)
			break
		}
		_, ft, sid, _, _, headerOK := locateHeader(d.buf, start, freqOff)
		if !headerOK {
			if start+50*240+10*240 > len(d.buf) {
				d.keepFrom(start)
				break
			}
			d.drop(start + 240)
			continue
		}
		need := start + FrameLen(ft, DefaultLeaderMs)
		if len(d.buf) < need {
			d.keepFrom(start)
			break
		}
		info, known := Lookup(ft)
		if !known {
			d.drop(need)
			continue
		}
		if EncodedBodyLen(ft) > 0 && info.Mod != Mod4FSK && info.Mod != Mod4PSK && info.Mod != Mod8PSK && info.Mod != Mod16QAM {
			d.drop(need)
			continue
		}
		dec, err := demodulateAt(d.buf, start, freqOff)
		if err != nil {
			if dec.Type != 0 {
				failed = append(failed, dec)
			}
			d.drop(need)
			continue
		}
		if dec.Type != ft || dec.SessionID != sid {
			d.drop(start + 240)
			continue
		}
		ok = append(ok, dec)
		d.drop(need)
	}
	if len(d.buf) > d.maxKeep {
		d.buf = append([]int16(nil), d.buf[len(d.buf)-d.maxKeep/2:]...)
	}
	return ok, failed
}

// Reset drops any buffered audio.
func (d *StreamDecoder) Reset() {
	d.buf = d.buf[:0]
}

func (d *StreamDecoder) trimIdle() {
	keep := 12 * 240
	if len(d.buf) > keep {
		d.buf = append([]int16(nil), d.buf[len(d.buf)-keep:]...)
	}
}

func (d *StreamDecoder) keepFrom(start int) {
	if start > 0 {
		d.buf = append([]int16(nil), d.buf[start:]...)
	}
}

func (d *StreamDecoder) drop(n int) {
	if n <= 0 {
		n = 240
	}
	if n >= len(d.buf) {
		d.buf = d.buf[:0]
		return
	}
	d.buf = append([]int16(nil), d.buf[n:]...)
}
