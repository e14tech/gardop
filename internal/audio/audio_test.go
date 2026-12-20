package audio

import (
	"encoding/json"
	"path/filepath"
	"strings"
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

func TestMatchDeviceDefault(t *testing.T) {
	devs := []DeviceInfo{
		{Index: 0, Name: "Built-in Microphone", Capture: true},
		{Index: 1, Name: "USB Audio CODEC", Capture: true, IsDefault: true},
		{Index: 2, Name: "Built-in Output", Playback: true, IsDefault: true},
		{Index: 3, Name: "USB Audio CODEC", Playback: true},
	}
	for _, sel := range []string{"", "default", "DEFAULT", " Default "} {
		got, err := MatchDevice(devs, sel, true)
		if err != nil || got.Name != "USB Audio CODEC" || !got.IsDefault {
			t.Fatalf("capture default %q: %+v %v", sel, got, err)
		}
		got, err = MatchDevice(devs, sel, false)
		if err != nil || got.Name != "Built-in Output" || !got.IsDefault {
			t.Fatalf("playback default %q: %+v %v", sel, got, err)
		}
	}
	if !UseDefaultDevice("") || !UseDefaultDevice("default") || UseDefaultDevice("USB") {
		t.Fatal("UseDefaultDevice")
	}
}

func TestMatchDeviceDefaultFallbackWithoutFlag(t *testing.T) {
	devs := []DeviceInfo{
		{Index: 0, Name: "First Capture", Capture: true},
		{Index: 1, Name: "Second Capture", Capture: true},
	}
	got, err := MatchDevice(devs, "default", true)
	if err != nil || got.Name != "First Capture" {
		t.Fatalf("fallback default %+v %v", got, err)
	}
}

func TestMatchDeviceExactNameThenSubstring(t *testing.T) {
	devs := []DeviceInfo{
		{Index: 0, Name: "USB", Capture: true},
		{Index: 1, Name: "USB Audio CODEC", Capture: true},
		{Index: 2, Name: "PCM2901", Capture: true},
	}
	got, err := MatchDevice(devs, "usb audio codec", true)
	if err != nil || got.Index != 1 {
		t.Fatalf("case-insensitive exact %+v %v", got, err)
	}
	got, err = MatchDevice(devs, "USB", true)
	if err != nil || got.Index != 0 || got.Name != "USB" {
		t.Fatalf("exact preferred over substring %+v %v", got, err)
	}
	got, err = MatchDevice(devs, "pcm2901", true)
	if err != nil || got.Name != "PCM2901" {
		t.Fatalf("exact PCM2901 %+v %v", got, err)
	}
	got, err = MatchDevice(devs, "pcm", true)
	if err != nil || got.Index != 2 {
		t.Fatalf("unique substring %+v %v", got, err)
	}
}

func TestMatchDeviceReorderedIndices(t *testing.T) {
	before := []DeviceInfo{
		{Index: 0, Name: "Built-in Microphone", Capture: true, IsDefault: true},
		{Index: 1, Name: "USB Audio CODEC", Capture: true},
	}
	after := []DeviceInfo{
		{Index: 0, Name: "USB Audio CODEC", Capture: true},
		{Index: 1, Name: "Built-in Microphone", Capture: true, IsDefault: true},
	}
	got, err := MatchDevice(before, "USB Audio CODEC", true)
	if err != nil || got.Index != 1 {
		t.Fatalf("name before reorder %+v %v", got, err)
	}
	got, err = MatchDevice(after, "USB Audio CODEC", true)
	if err != nil || got.Index != 0 {
		t.Fatalf("name after reorder %+v %v", got, err)
	}
	got, err = MatchDevice(before, "1", true)
	if err != nil || got.Name != "USB Audio CODEC" {
		t.Fatalf("index before reorder %+v %v", got, err)
	}
	got, err = MatchDevice(after, "1", true)
	if err != nil || got.Name != "Built-in Microphone" {
		t.Fatalf("index after reorder %+v %v", got, err)
	}
}

func TestMatchDeviceMissingAndAmbiguous(t *testing.T) {
	devs := []DeviceInfo{
		{Index: 0, Name: "USB Audio CODEC", Capture: true},
		{Index: 1, Name: "USB PnP Sound Device", Capture: true},
		{Index: 2, Name: "Built-in Microphone", Capture: true, IsDefault: true},
	}
	_, err := MatchDevice(devs, "PCM2901", true)
	if err == nil {
		t.Fatal("expected missing/unplugged device error")
	}
	msg := err.Error()
	if !strings.Contains(msg, "PCM2901") || !strings.Contains(msg, "USB Audio CODEC") || !strings.Contains(msg, "Built-in Microphone") {
		t.Fatalf("missing device error should list available devices: %v", err)
	}

	_, err = MatchDevice(devs, "USB", true)
	if err == nil {
		t.Fatal("expected ambiguous substring error")
	}
	msg = err.Error()
	if !strings.Contains(msg, "ambiguous") || !strings.Contains(msg, "USB Audio CODEC") || !strings.Contains(msg, "USB PnP Sound Device") {
		t.Fatalf("ambiguous error should list matches: %v", err)
	}

	_, err = MatchDevice(devs, "9", true)
	if err == nil || !strings.Contains(err.Error(), "available") {
		t.Fatalf("missing index should list devices: %v", err)
	}

	dup := []DeviceInfo{
		{Index: 0, Name: "USB Audio CODEC", Playback: true},
		{Index: 1, Name: "USB Audio CODEC", Playback: true},
	}
	_, err = MatchDevice(dup, "USB Audio CODEC", false)
	if err == nil || !strings.Contains(err.Error(), "ambiguous") {
		t.Fatalf("duplicate exact names should be ambiguous: %v", err)
	}
}

func TestListingFromDevicesJSON(t *testing.T) {
	devs := []DeviceInfo{
		{Index: 0, Name: "USB Audio CODEC", Capture: true, IsDefault: true},
		{Index: 1, Name: "Built-in Microphone", Capture: true},
		{Index: 2, Name: "USB Audio CODEC", Playback: true, IsDefault: true},
		{Index: 3, Name: "Built-in Output", Playback: true},
	}
	listing := ListingFromDevices(devs)
	if len(listing.Capture) != 2 || listing.Capture[0].Index != 0 || listing.Capture[1].Index != 1 {
		t.Fatalf("capture listing %+v", listing.Capture)
	}
	if !listing.Capture[0].IsDefault || listing.Capture[1].IsDefault {
		t.Fatalf("capture default flags %+v", listing.Capture)
	}
	if len(listing.Playback) != 2 || listing.Playback[0].Index != 0 || listing.Playback[1].Index != 1 {
		t.Fatalf("playback listing should be 0-based %+v", listing.Playback)
	}
	if listing.Playback[0].Name != "USB Audio CODEC" || !listing.Playback[0].IsDefault {
		t.Fatalf("playback default %+v", listing.Playback[0])
	}

	raw, err := MarshalDeviceListing(devs)
	if err != nil {
		t.Fatal(err)
	}
	var decoded DeviceListing
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Capture[0].Name != "USB Audio CODEC" || decoded.Playback[1].Name != "Built-in Output" {
		t.Fatalf("json round trip %+v", decoded)
	}

	empty, err := MarshalDeviceListing(nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(empty), `"capture": []`) || !strings.Contains(string(empty), `"playback": []`) {
		t.Fatalf("empty listing should use empty arrays: %s", empty)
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
	if err != nil || len(devs) != 1 || devs[0].Name != "nosound" || !devs[0].IsDefault {
		t.Fatalf("list %+v %v", devs, err)
	}
}
