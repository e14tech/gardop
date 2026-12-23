package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/e14tech/gardop/internal/arq"
	"github.com/e14tech/gardop/internal/audio"
	"github.com/e14tech/gardop/internal/frame"
	"github.com/e14tech/gardop/internal/host"
	"github.com/e14tech/gardop/internal/rig"
	"github.com/e14tech/gardop/internal/status"
)

const version = "0.4.0"

func main() {
	port := flag.Int("port", host.DefaultCommandPort, "TCP command port (data port is port+1)")
	rigKind := flag.String("rig", "none", "radio control: none|rigctld|flrig|xmlrpc")
	rigAddr := flag.String("rig-addr", "", "rigctld or flrig address (defaults 127.0.0.1:4532 / 127.0.0.1:12345)")
	call := flag.String("call", "", "station callsign")
	grid := flag.String("grid", "", "Maidenhead gridsquare")
	rxDevice := flag.String("rx-device", "", "capture device: default, index, or name (exact, then unique substring)")
	txDevice := flag.String("tx-device", "", "playback device: default, index, or name (exact, then unique substring)")
	listAudio := flag.Bool("list-audio", false, "list capture and playback devices and exit")
	listAudioJSON := flag.Bool("list-audio-json", false, "list capture and playback devices as JSON and exit")
	audioBackend := flag.String("audio", "auto", "audio backend: auto|malgo|nosound|wav")
	txDelayMs := flag.Int("tx-delay-ms", 100, "PTT lead-in delay in milliseconds before the leader")
	encodeWAV := flag.String("encode-wav", "", "write a 12 kHz ARDOP test frame to this WAV path")
	decodeWAV := flag.String("decode-wav", "", "decode an ARDOP frame from this WAV path")
	frameType := flag.String("frame", "4FSK.200.50S", "frame type name or hex for -encode-wav")
	payload := flag.String("payload", "gardop", "payload text for -encode-wav data frames")
	showVersion := flag.Bool("version", false, "print version and license summary, then exit")
	showLicenses := flag.Bool("licenses", false, "print license summary and full license texts, then exit")
	statusJSON := flag.Bool("status-json", false, "emit NDJSON telemetry on stdout (logs stay on stderr)")
	statusAddr := flag.String("status-addr", "", "optional TCP address for NDJSON monitor clients (e.g. 127.0.0.1:8517)")
	fftHz := flag.Float64("fft-hz", status.DefaultFFTHz, "waterfall FFT emission rate in Hz (0 disables FFT lines)")
	flag.Parse()

	if *showVersion {
		printVersion(os.Stdout)
		return
	}

	if *showLicenses {
		printLicenses(os.Stdout)
		return
	}

	if *listAudioJSON {
		if err := printAudioDevicesJSON(); err != nil {
			fmt.Fprintf(os.Stderr, "list-audio-json: %v\n", err)
			os.Exit(1)
		}
		return
	}

	if *listAudio {
		if err := printAudioDevices(); err != nil {
			fmt.Fprintf(os.Stderr, "list-audio: %v\n", err)
			os.Exit(1)
		}
		return
	}

	if *encodeWAV != "" {
		if err := runEncodeWAV(*encodeWAV, *frameType, *payload, *call, *grid); err != nil {
			fmt.Fprintf(os.Stderr, "encode-wav: %v\n", err)
			os.Exit(1)
		}
		return
	}
	if *decodeWAV != "" {
		if err := runDecodeWAV(*decodeWAV); err != nil {
			fmt.Fprintf(os.Stderr, "decode-wav: %v\n", err)
			os.Exit(1)
		}
		return
	}

	ctrl, err := openRig(*rigKind, *rigAddr)
	if err != nil {
		fmt.Fprintf(os.Stderr, "rig: %v\n", err)
		os.Exit(1)
	}
	defer ctrl.Close()

	stream, closer, err := openAudio(*audioBackend, *rxDevice, *txDevice)
	if err != nil {
		fmt.Fprintf(os.Stderr, "audio: %v\n", err)
		os.Exit(1)
	}
	defer closer()

	srv := host.New(host.Config{
		CommandPort: *port,
		Callsign:    *call,
		Grid:        *grid,
		Rig:         ctrl,
	})
	modem := arq.NewModem(arq.ModemConfig{
		Engine: arq.Config{
			Callsign:  *call,
			Grid:      *grid,
			Listen:    true,
			Bandwidth: "2000MAX",
			Protocol:  "ARQ",
		},
		Audio:   stream,
		Rig:     ctrl,
		Host:    srv,
		TXDelay: time.Duration(*txDelayMs) * time.Millisecond,
	})

	var mon *status.Monitor
	if *statusJSON || *statusAddr != "" {
		var stdout io.Writer
		if *statusJSON {
			stdout = os.Stdout
		}
		hub, err := status.Listen(stdout, *statusAddr)
		if err != nil {
			fmt.Fprintf(os.Stderr, "status: %v\n", err)
			os.Exit(1)
		}
		defer hub.Close()
		mon = status.NewMonitor(hub, modem, *fftHz)
		mon.Start()
		defer mon.Stop()
		modem.SetTelemetry(mon)
		if *statusAddr != "" {
			fmt.Fprintf(os.Stderr, "gardop status NDJSON tcp %s\n", hub.Addr())
		}
	}
	srv.SetModem(modem)

	if err := srv.ListenAndServe(); err != nil {
		fmt.Fprintf(os.Stderr, "listen: %v\n", err)
		os.Exit(1)
	}
	logOut := os.Stdout
	if *statusJSON {
		logOut = os.Stderr
	}
	fmt.Fprintf(logOut, "gardop %s listening command %s data %s\n", version, srv.CommandAddr(), srv.DataAddr())

	ch := make(chan os.Signal, 1)
	signal.Notify(ch, os.Interrupt, syscall.SIGTERM)
	<-ch
	_ = srv.Close()
}

func openRig(kind, addr string) (rig.Controller, error) {
	switch strings.ToLower(kind) {
	case "", "none":
		return &rig.Noop{}, nil
	case "rigctld":
		return rig.DialRigctld(addr)
	case "flrig", "xmlrpc":
		return rig.DialFlrig(addr)
	default:
		return nil, fmt.Errorf("unknown rig %q", kind)
	}
}

func openAudio(backend, rx, tx string) (audio.Stream, func(), error) {
	dev, err := audio.OpenDevice(backend)
	if err != nil {
		if strings.EqualFold(backend, "auto") || backend == "" {
			dev, err = audio.OpenDevice("nosound")
		}
		if err != nil {
			return nil, func() {}, err
		}
	}
	st, err := dev.Open(audio.StreamConfig{
		RXDevice: rx,
		TXDevice: tx,
		PeriodMs: audio.DefaultPeriodMs,
		Backend:  backend,
	})
	if err != nil && (strings.EqualFold(backend, "auto") || backend == "") {
		_ = dev.Close()
		dev, err = audio.OpenDevice("nosound")
		if err == nil {
			st, err = dev.Open(audio.StreamConfig{PeriodMs: audio.DefaultPeriodMs})
		}
	}
	if err != nil {
		_ = dev.Close()
		return nil, func() {}, err
	}
	return st, func() {
		_ = st.Close()
		_ = dev.Close()
	}, nil
}

func printAudioDevices() error {
	devs, err := audio.ListDevices()
	if err != nil {
		return err
	}
	if len(devs) == 0 {
		fmt.Println("no audio devices")
		return nil
	}
	fmt.Println("capture:")
	for _, d := range devs {
		if d.Capture {
			fmt.Printf("  [%d] %s\n", d.Index, d.Name)
		}
	}
	fmt.Println("playback:")
	for _, d := range devs {
		if d.Playback {
			fmt.Printf("  [%d] %s\n", d.Index, d.Name)
		}
	}
	if !audio.Available() {
		fmt.Println("live malgo backend unavailable (CGO disabled or nogardopaudio); using nosound")
	}
	return nil
}

func printAudioDevicesJSON() error {
	devs, err := audio.ListDevices()
	if err != nil {
		return err
	}
	raw, err := audio.MarshalDeviceListing(devs)
	if err != nil {
		return err
	}
	fmt.Println(string(raw))
	return nil
}

func runEncodeWAV(path, frameName, payload, call, grid string) error {
	typ, err := parseFrameType(frameName)
	if err != nil {
		return err
	}
	info, ok := frame.Lookup(typ)
	if !ok {
		return fmt.Errorf("unknown frame type")
	}
	var enc frame.Encoded
	switch info.Kind {
	case frame.KindData:
		enc, err = frame.EncodeData(typ, 0xFF, []byte(payload))
	case frame.KindID:
		if call == "" {
			call = "N0CALL"
		}
		enc, err = frame.EncodeID(call, grid)
	case frame.KindConnect:
		if strings.HasPrefix(info.Name, "ConReq") {
			if call == "" {
				call = "N0CALL"
			}
			enc, err = frame.EncodeConReq(typ, call, payload)
		} else if strings.HasPrefix(info.Name, "ConAck") {
			enc, err = frame.EncodeConAck(typ, 0x5A, 240)
		} else {
			err = fmt.Errorf("unsupported connect frame %s", info.Name)
		}
	case frame.KindPing:
		if info.Name == "Ping" {
			if call == "" {
				call = "N0CALL"
			}
			enc, err = frame.EncodePing(call, payload)
		} else {
			enc = frame.EncodePingAck(10, 80)
		}
	default:
		enc, err = frame.EncodeControl(typ, 0x5A)
	}
	if err != nil {
		return err
	}
	pcm, err := frame.Modulate(enc, frame.DefaultLeaderMs)
	if err != nil {
		return err
	}
	if err := frame.WriteWAVFile(path, pcm); err != nil {
		return err
	}
	fmt.Printf("wrote %s (%s, %d samples)\n", path, info.Name, len(pcm))
	return nil
}

func runDecodeWAV(path string) error {
	pcm, err := frame.ReadWAVFile(path)
	if err != nil {
		return err
	}
	dec, err := frame.Demodulate(pcm)
	if err != nil {
		return err
	}
	fmt.Printf("type=0x%02X name=%s session=0x%02X quality=%d payload=%q\n",
		dec.Type, dec.Name, dec.SessionID, dec.Quality, dec.Payload)
	switch {
	case dec.Name == "IDFrame":
		if call, grid, err := frame.DecodeIDPayload(dec.Payload); err == nil {
			fmt.Printf("id call=%s grid=%s\n", call, grid)
		}
	case dec.Name == "Ping" || strings.HasPrefix(dec.Name, "ConReq"):
		if caller, target, err := frame.DecodeStationPair(dec.Payload); err == nil {
			fmt.Printf("stations caller=%s target=%s\n", caller, target)
		}
	}
	return nil
}

func parseFrameType(s string) (byte, error) {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "0x") || strings.HasPrefix(s, "0X") {
		var v byte
		_, err := fmt.Sscanf(s, "0x%02X", &v)
		if err != nil {
			_, err = fmt.Sscanf(s, "0x%02x", &v)
		}
		return v, err
	}
	want := strings.ToUpper(s)
	for i := 0; i < 256; i++ {
		info, ok := frame.Lookup(byte(i))
		if !ok {
			continue
		}
		name := strings.ToUpper(info.Name)
		if name == want || strings.TrimSuffix(name, ".E") == want || strings.TrimSuffix(name, ".O") == want {
			return byte(i), nil
		}
	}
	return 0, fmt.Errorf("unknown frame %q", s)
}
