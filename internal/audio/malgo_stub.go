//go:build !cgo || nogardopaudio

package audio

import "fmt"

func liveAvailable() bool { return false }

func openLive() (AudioDevice, error) {
	return nil, fmt.Errorf("audio: live malgo backend requires CGO_ENABLED=1 without the nogardopaudio tag")
}
