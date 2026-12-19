package rig

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const DefaultFlrigAddr = "127.0.0.1:12345"

// Flrig is an XML-RPC client for fldigi's flrig daemon.
type Flrig struct {
	url    string
	client *http.Client
}

// DialFlrig prepares a client for flrig at addr (default 127.0.0.1:12345).
func DialFlrig(addr string) (*Flrig, error) {
	if addr == "" {
		addr = DefaultFlrigAddr
	}
	if !strings.Contains(addr, "://") {
		addr = "http://" + addr
	}
	return &Flrig{
		url: strings.TrimRight(addr, "/") + "/",
		client: &http.Client{
			Timeout: 3 * time.Second,
		},
	}, nil
}

func (f *Flrig) SetPTT(ctx context.Context, on bool) error {
	v := 0
	if on {
		v = 1
	}
	_, err := f.call(ctx, "rig.set_ptt", fmt.Sprintf("<value><i4>%d</i4></value>", v))
	return err
}

func (f *Flrig) GetFrequency(ctx context.Context) (int64, error) {
	body, err := f.call(ctx, "rig.get_vfo", "")
	if err != nil {
		return 0, err
	}
	s := xmlrpcValue(body)
	hz, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	if err != nil {
		// flrig sometimes returns a double
		f64, ferr := strconv.ParseFloat(strings.TrimSpace(s), 64)
		if ferr != nil {
			return 0, fmt.Errorf("flrig: frequency %q: %w", s, err)
		}
		return int64(f64), nil
	}
	return hz, nil
}

func (f *Flrig) SetFrequency(ctx context.Context, hz int64) error {
	_, err := f.call(ctx, "rig.set_vfo", fmt.Sprintf("<value><double>%d</double></value>", hz))
	return err
}

func (f *Flrig) Close() error { return nil }

func (f *Flrig) call(ctx context.Context, method, param string) (string, error) {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0"?><methodCall><methodName>`)
	b.WriteString(method)
	b.WriteString(`</methodName><params>`)
	if param != "" {
		b.WriteString("<param>")
		b.WriteString(param)
		b.WriteString("</param>")
	}
	b.WriteString(`</params></methodCall>`)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, f.url, strings.NewReader(b.String()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "text/xml")
	resp, err := f.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("flrig: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", fmt.Errorf("flrig: read: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("flrig: HTTP %d", resp.StatusCode)
	}
	if bytes.Contains(body, []byte("<fault>")) {
		return "", fmt.Errorf("flrig: XML-RPC fault: %s", xmlrpcValue(string(body)))
	}
	return string(body), nil
}

func xmlrpcValue(body string) string {
	for _, tag := range []string{"string", "i4", "int", "double", "boolean"} {
		open := "<" + tag + ">"
		close := "</" + tag + ">"
		i := strings.Index(body, open)
		j := strings.Index(body, close)
		if i >= 0 && j > i {
			return body[i+len(open) : j]
		}
	}
	return strings.TrimSpace(body)
}
