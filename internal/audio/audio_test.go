package audio

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/e14tech/gardop/internal/frame"
)

func TestMatchDeviceIndexAndSubstring(t *testing.T) {
	devs := []DeviceInfo{
		{Index: 0, Name: "USB Audio Codec", Capture: true},
		{Index: 1, Name: "Built-in Microphone", Capture: true},
		{Index: 2, Name: "USB Audio Codec", Playback: true},
	}
	got, err := MatchDevice(devs, "1", true)
	if err != nil || got.Name != "Built-in Microphone" {
		t.Fatalf("index match %+v %v", got, err)
	}
	got, err = MatchDevice(devs, "usb", true)
	if err != nil || got.Index != 0 {
		t.Fatalf("substring match %+v %v", got, err)
	}
	got, err = MatchDevice(devs, "codec", false)
	if err != nil || !got.Playback {
		t.Fatalf("playback match %+v %v", got, err)
	}
	if _, err := MatchDevice(devs, "nope", true); err == nil {
		t.Fatal("expected missing device error")
	}
}

func TestClampPeriodMs(t *testing.T) {
	if ClampPeriodMs(0) != DefaultPeriodMs {
		t.Fatal("default period")
	}
	if ClampPeriodMs(5) != MinPeriodMs || ClampPeriodMs(80) != MaxPeriodMs {
		t.Fatal("period clamp")
	}
}

func TestMemoryPipeLoopback(t *testing.T) {
	a, b := Pipe()
	defer a.Close()
	defer b.Close()
	want := []int16{1, 2, 3, -4, 1000}
	if _, err := a.Write(want); err != nil {
		t.Fatal(err)
	}
	got := make([]int16, len(want))
	if _, err := b.Read(got); err != nil {
		t.Fatal(err)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("sample %d: %d != %d", i, got[i], want[i])
		}
	}
	if err := a.Drain(); err != nil {
		t.Fatal(err)
	}
}

func TestNoSoundReadWriteDrain(t *testing.T) {
	s := NewNoSoundStream(20)
	defer s.Close()
	buf := make([]int16, 240)
	done := make(chan struct{})
	go func() {
		n, err := s.Read(buf)
		if err != nil || n != len(buf) {
			t.Errorf("read %d %v", n, err)
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("nosound read timeout")
	}
	if _, err := s.Write([]int16{9, 8, 7}); err != nil {
		t.Fatal(err)
	}
	if err := s.Drain(); err != nil {
		t.Fatal(err)
	}
}

func TestWAVBackendRoundTrip(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "in.wav")
	out := filepath.Join(dir, "out.wav")
	src := []int16{10, 20, 30, 40}
	if err := frame.WriteWAVFile(in, src); err != nil {
		t.Fatal(err)
	}
	st, err := OpenWAV(in, out)
	if err != nil {
		t.Fatal(err)
	}
	got := make([]int16, 4)
	if _, err := st.Read(got); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Write(src); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	pcm, err := frame.ReadWAVFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if len(pcm) != 4 || pcm[2] != 30 {
		t.Fatalf("wav tx %v", pcm)
	}
}

func TestNoSoundList(t *testing.T) {
	devs, err := (&NoSound{}).List()
	if err != nil || len(devs) != 1 || devs[0].Name != "nosound" {
		t.Fatalf("list %+v %v", devs, err)
	}
}
