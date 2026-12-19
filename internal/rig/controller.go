// Package rig provides radio-control clients for hamlib rigctld and flrig,
// plus a no-op controller for VOX or offline use.
package rig

import "context"

// Controller keys PTT and reads or sets the radio dial frequency.
type Controller interface {
	SetPTT(ctx context.Context, on bool) error
	GetFrequency(ctx context.Context) (int64, error)
	SetFrequency(ctx context.Context, hz int64) error
	Close() error
}

// Noop is a Controller that records the last requested state and never
// talks to a radio. Use it for VOX keying or offline WAV work.
type Noop struct {
	PTT  bool
	Freq int64
}

func (n *Noop) SetPTT(_ context.Context, on bool) error {
	n.PTT = on
	return nil
}

func (n *Noop) GetFrequency(_ context.Context) (int64, error) {
	return n.Freq, nil
}

func (n *Noop) SetFrequency(_ context.Context, hz int64) error {
	n.Freq = hz
	return nil
}

func (n *Noop) Close() error { return nil }
