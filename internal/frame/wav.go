package frame

import (
	"encoding/binary"
	"fmt"
	"io"
	"os"
)

// WriteWAV writes 16-bit PCM mono samples at 12 kHz.
func WriteWAV(w io.Writer, samples []int16) error {
	dataBytes := len(samples) * 2
	hdr := make([]byte, 44)
	copy(hdr[0:4], "RIFF")
	binary.LittleEndian.PutUint32(hdr[4:8], uint32(36+dataBytes))
	copy(hdr[8:12], "WAVE")
	copy(hdr[12:16], "fmt ")
	binary.LittleEndian.PutUint32(hdr[16:20], 16)
	binary.LittleEndian.PutUint16(hdr[20:22], 1) // PCM
	binary.LittleEndian.PutUint16(hdr[22:24], 1) // mono
	binary.LittleEndian.PutUint32(hdr[24:28], SampleRate)
	binary.LittleEndian.PutUint32(hdr[28:32], SampleRate*2)
	binary.LittleEndian.PutUint16(hdr[32:34], 2)
	binary.LittleEndian.PutUint16(hdr[34:36], 16)
	copy(hdr[36:40], "data")
	binary.LittleEndian.PutUint32(hdr[40:44], uint32(dataBytes))
	if _, err := w.Write(hdr); err != nil {
		return err
	}
	buf := make([]byte, dataBytes)
	for i, s := range samples {
		binary.LittleEndian.PutUint16(buf[i*2:], uint16(s))
	}
	_, err := w.Write(buf)
	return err
}

// ReadWAV reads a 16-bit PCM mono WAV. Extra chunks are skipped.
func ReadWAV(r io.Reader) ([]int16, int, error) {
	hdr := make([]byte, 12)
	if _, err := io.ReadFull(r, hdr); err != nil {
		return nil, 0, err
	}
	if string(hdr[0:4]) != "RIFF" || string(hdr[8:12]) != "WAVE" {
		return nil, 0, fmt.Errorf("wav: not a RIFF/WAVE file")
	}
	var (
		sampleRate int
		channels   int
		bits       int
		format     int
		data       []byte
	)
	for {
		chunk := make([]byte, 8)
		if _, err := io.ReadFull(r, chunk); err != nil {
			if err == io.EOF {
				break
			}
			return nil, 0, err
		}
		id := string(chunk[0:4])
		size := int(binary.LittleEndian.Uint32(chunk[4:8]))
		body := make([]byte, size)
		if _, err := io.ReadFull(r, body); err != nil {
			return nil, 0, err
		}
		if size%2 == 1 {
			var pad [1]byte
			_, _ = io.ReadFull(r, pad[:])
		}
		switch id {
		case "fmt ":
			if len(body) < 16 {
				return nil, 0, fmt.Errorf("wav: short fmt chunk")
			}
			format = int(binary.LittleEndian.Uint16(body[0:2]))
			channels = int(binary.LittleEndian.Uint16(body[2:4]))
			sampleRate = int(binary.LittleEndian.Uint32(body[4:8]))
			bits = int(binary.LittleEndian.Uint16(body[14:16]))
		case "data":
			data = body
		}
		if data != nil && sampleRate != 0 {
			break
		}
	}
	if format != 1 || channels != 1 || bits != 16 {
		return nil, 0, fmt.Errorf("wav: need 16-bit PCM mono, got format=%d ch=%d bits=%d", format, channels, bits)
	}
	if sampleRate != SampleRate {
		return nil, 0, fmt.Errorf("wav: sample rate %d Hz, want %d", sampleRate, SampleRate)
	}
	if len(data)%2 != 0 {
		data = data[:len(data)-1]
	}
	samples := make([]int16, len(data)/2)
	for i := range samples {
		samples[i] = int16(binary.LittleEndian.Uint16(data[i*2:]))
	}
	return samples, sampleRate, nil
}

// WriteWAVFile writes samples to path.
func WriteWAVFile(path string, samples []int16) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return WriteWAV(f, samples)
}

// ReadWAVFile reads samples from path.
func ReadWAVFile(path string) ([]int16, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	samples, _, err := ReadWAV(f)
	return samples, err
}
