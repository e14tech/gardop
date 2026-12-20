package status

import (
	"fmt"
	"io"
	"net"
	"sync"
	"time"
)

const (
	clientQueue   = 64
	stdoutQueue   = 256
	clientWriteTO = 2 * time.Second
)

// Hub broadcasts NDJSON lines to stdout and/or connected TCP monitors.
// Broadcasts never block the caller: a slow client drops lines instead of
// stalling audio or DSP.
type Hub struct {
	writer io.Writer
	addr   string

	mu      sync.Mutex
	ln      net.Listener
	clients map[*client]struct{}
	closed  bool
	wg      sync.WaitGroup

	outCh chan []byte
}

type client struct {
	conn net.Conn
	ch   chan []byte
	once sync.Once
}

// Listen starts an optional TCP broadcaster. writer, if non-nil, also
// receives every NDJSON line (typically os.Stdout).
func Listen(writer io.Writer, addr string) (*Hub, error) {
	h := &Hub{
		writer:  writer,
		addr:    addr,
		clients: make(map[*client]struct{}),
	}
	if writer != nil {
		h.outCh = make(chan []byte, stdoutQueue)
		h.wg.Add(1)
		go h.stdoutLoop()
	}
	if addr != "" {
		ln, err := net.Listen("tcp", addr)
		if err != nil {
			h.Close()
			return nil, fmt.Errorf("status-addr: %w", err)
		}
		h.ln = ln
		h.wg.Add(1)
		go h.acceptLoop()
	}
	return h, nil
}

// Addr returns the bound TCP address, or nil if no listener is running.
func (h *Hub) Addr() net.Addr {
	if h == nil {
		return nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.ln == nil {
		return nil
	}
	return h.ln.Addr()
}

// Emit serializes v as NDJSON and broadcasts it without blocking.
func (h *Hub) Emit(v any) {
	if h == nil {
		return
	}
	line, err := MarshalLine(v)
	if err != nil {
		return
	}
	h.Broadcast(line)
}

// Broadcast sends one already-encoded NDJSON line. The slice is copied
// before it is queued so callers may reuse buffers.
func (h *Hub) Broadcast(line []byte) {
	if h == nil || len(line) == 0 {
		return
	}
	cp := append([]byte(nil), line...)
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return
	}
	if h.outCh != nil {
		select {
		case h.outCh <- cp:
		default:
		}
	}
	for c := range h.clients {
		select {
		case c.ch <- cp:
		default:
			// Slow monitor: drop this line rather than stall DSP.
		}
	}
}

// Close shuts down the TCP listener, clients, and stdout writer.
func (h *Hub) Close() error {
	if h == nil {
		return nil
	}
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return nil
	}
	h.closed = true
	ln := h.ln
	clients := make([]*client, 0, len(h.clients))
	for c := range h.clients {
		clients = append(clients, c)
	}
	outCh := h.outCh
	h.mu.Unlock()

	if ln != nil {
		_ = ln.Close()
	}
	for _, c := range clients {
		_ = c.conn.Close()
		closeClient(c)
	}
	if outCh != nil {
		close(outCh)
	}
	done := make(chan struct{})
	go func() {
		h.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
	}
	return nil
}

func (h *Hub) stdoutLoop() {
	defer h.wg.Done()
	for line := range h.outCh {
		_, _ = h.writer.Write(line)
	}
}

func (h *Hub) acceptLoop() {
	defer h.wg.Done()
	for {
		conn, err := h.ln.Accept()
		if err != nil {
			return
		}
		c := &client{conn: conn, ch: make(chan []byte, clientQueue)}
		h.mu.Lock()
		if h.closed {
			h.mu.Unlock()
			_ = conn.Close()
			return
		}
		h.clients[c] = struct{}{}
		h.mu.Unlock()
		h.wg.Add(1)
		go h.serveClient(c)
	}
}

func (h *Hub) serveClient(c *client) {
	defer h.wg.Done()
	defer func() {
		h.mu.Lock()
		if _, ok := h.clients[c]; ok {
			delete(h.clients, c)
			closeClient(c)
		}
		h.mu.Unlock()
		_ = c.conn.Close()
	}()
	for line := range c.ch {
		_ = c.conn.SetWriteDeadline(time.Now().Add(clientWriteTO))
		if _, err := c.conn.Write(line); err != nil {
			return
		}
	}
}

func closeClient(c *client) {
	c.once.Do(func() { close(c.ch) })
}
