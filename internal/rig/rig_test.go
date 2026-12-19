package rig

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestNoopController(t *testing.T) {
	n := &Noop{}
	ctx := context.Background()
	if err := n.SetPTT(ctx, true); err != nil || !n.PTT {
		t.Fatalf("SetPTT: %v ptt=%v", err, n.PTT)
	}
	if err := n.SetFrequency(ctx, 14074000); err != nil {
		t.Fatal(err)
	}
	hz, err := n.GetFrequency(ctx)
	if err != nil || hz != 14074000 {
		t.Fatalf("GetFrequency %d %v", hz, err)
	}
	if err := n.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestRigctldAgainstMock(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go serveMockRigctld(conn)
		}
	}()

	r, err := DialRigctld(ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	ctx := context.Background()
	if err := r.SetPTT(ctx, true); err != nil {
		t.Fatal(err)
	}
	if err := r.SetFrequency(ctx, 7074000); err != nil {
		t.Fatal(err)
	}
	hz, err := r.GetFrequency(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if hz != 7074000 {
		t.Fatalf("freq %d", hz)
	}
	if err := r.SetPTT(ctx, false); err != nil {
		t.Fatal(err)
	}
}

func serveMockRigctld(conn net.Conn) {
	defer conn.Close()
	rd := bufio.NewReader(conn)
	freq := int64(14070000)
	for {
		line, err := rd.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "T "):
			fmt.Fprintf(conn, "RPRT 0\n")
		case strings.HasPrefix(line, "F "):
			fmt.Sscanf(line, "F %d", &freq)
			fmt.Fprintf(conn, "RPRT 0\n")
		case line == "f":
			fmt.Fprintf(conn, "%d\n", freq)
		default:
			fmt.Fprintf(conn, "RPRT -1\n")
		}
	}
}

func TestRigctldTimeout(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		time.Sleep(2 * time.Second)
	}()

	r := &Rigctld{addr: ln.Addr().String(), timeout: 150 * time.Millisecond}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if err := r.SetPTT(ctx, true); err == nil {
		t.Fatal("expected timeout error")
	}
}

func TestFlrigAgainstMock(t *testing.T) {
	freq := int64(14074000)
	ptt := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		s := string(body)
		w.Header().Set("Content-Type", "text/xml")
		switch {
		case strings.Contains(s, "rig.set_ptt"):
			if strings.Contains(s, "<i4>1</i4>") {
				ptt = 1
			} else {
				ptt = 0
			}
			fmt.Fprint(w, `<?xml version="1.0"?><methodResponse><params><param><value><i4>0</i4></value></param></params></methodResponse>`)
		case strings.Contains(s, "rig.set_vfo"):
			fmt.Sscanf(xmlrpcValue(s), "%d", &freq)
			// value is inside the request
			if v := xmlrpcValue(s); v != "" {
				fmt.Sscanf(v, "%d", &freq)
			}
			fmt.Fprint(w, `<?xml version="1.0"?><methodResponse><params><param><value><i4>0</i4></value></param></params></methodResponse>`)
		case strings.Contains(s, "rig.get_vfo"):
			fmt.Fprintf(w, `<?xml version="1.0"?><methodResponse><params><param><value><double>%d</double></value></param></params></methodResponse>`, freq)
		default:
			fmt.Fprint(w, `<?xml version="1.0"?><methodResponse><fault><value><string>unknown</string></value></fault></methodResponse>`)
		}
		_ = ptt
	}))
	defer srv.Close()

	f, err := DialFlrig(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := f.SetPTT(ctx, true); err != nil {
		t.Fatal(err)
	}
	if err := f.SetFrequency(ctx, 10142000); err != nil {
		t.Fatal(err)
	}
	hz, err := f.GetFrequency(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if hz != 10142000 {
		t.Fatalf("freq %d", hz)
	}
	if err := f.SetPTT(ctx, false); err != nil {
		t.Fatal(err)
	}
}

func TestFlrigHTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "nope", http.StatusInternalServerError)
	}))
	defer srv.Close()
	f, err := DialFlrig(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.SetPTT(context.Background(), true); err == nil {
		t.Fatal("expected HTTP error")
	}
}
