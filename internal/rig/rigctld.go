package rig

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"
)

const DefaultRigctldAddr = "127.0.0.1:4532"

// Rigctld is a hamlib NET rigctl client.
type Rigctld struct {
	addr    string
	timeout time.Duration
	mu      sync.Mutex
	conn    net.Conn
}

// DialRigctld connects to rigctld at addr (default 127.0.0.1:4532).
func DialRigctld(addr string) (*Rigctld, error) {
	if addr == "" {
		addr = DefaultRigctldAddr
	}
	r := &Rigctld{addr: addr, timeout: 3 * time.Second}
	if err := r.connect(context.Background()); err != nil {
		return nil, err
	}
	return r, nil
}

func (r *Rigctld) connect(ctx context.Context) error {
	d := net.Dialer{Timeout: r.timeout}
	conn, err := d.DialContext(ctx, "tcp", r.addr)
	if err != nil {
		return fmt.Errorf("rigctld: %w", err)
	}
	r.conn = conn
	return nil
}

func (r *Rigctld) SetPTT(ctx context.Context, on bool) error {
	v := "0"
	if on {
		v = "1"
	}
	_, err := r.cmd(ctx, "T "+v)
	return err
}

func (r *Rigctld) GetFrequency(ctx context.Context) (int64, error) {
	lines, err := r.cmd(ctx, "f")
	if err != nil {
		return 0, err
	}
	if len(lines) == 0 {
		return 0, fmt.Errorf("rigctld: empty frequency reply")
	}
	hz, err := strconv.ParseInt(strings.TrimSpace(lines[0]), 10, 64)
	if err != nil {
		return 0, fmt.Errorf("rigctld: frequency %q: %w", lines[0], err)
	}
	return hz, nil
}

func (r *Rigctld) SetFrequency(ctx context.Context, hz int64) error {
	_, err := r.cmd(ctx, fmt.Sprintf("F %d", hz))
	return err
}

func (r *Rigctld) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.conn == nil {
		return nil
	}
	err := r.conn.Close()
	r.conn = nil
	return err
}

func (r *Rigctld) cmd(ctx context.Context, line string) ([]string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.conn == nil {
		if err := r.connect(ctx); err != nil {
			return nil, err
		}
	}
	deadline := time.Now().Add(r.timeout)
	if dl, ok := ctx.Deadline(); ok && dl.Before(deadline) {
		deadline = dl
	}
	_ = r.conn.SetDeadline(deadline)
	if _, err := fmt.Fprintf(r.conn, "%s\n", line); err != nil {
		_ = r.conn.Close()
		r.conn = nil
		return nil, fmt.Errorf("rigctld: write: %w", err)
	}
	rd := bufio.NewReader(r.conn)
	var lines []string
	for {
		resp, err := rd.ReadString('\n')
		if err != nil {
			_ = r.conn.Close()
			r.conn = nil
			return nil, fmt.Errorf("rigctld: read: %w", err)
		}
		resp = strings.TrimSpace(resp)
		if strings.HasPrefix(resp, "RPRT ") {
			code, _ := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(resp, "RPRT ")))
			if code != 0 {
				return lines, fmt.Errorf("rigctld: %s failed: RPRT %d", line, code)
			}
			return lines, nil
		}
		lines = append(lines, resp)
		// Get-frequency returns the value then we still wait? Standard rigctld
		// 'f' replies with just the frequency and a newline, no RPRT.
		if line == "f" && len(lines) == 1 {
			return lines, nil
		}
	}
}
