// Package httpx is the small JSON-over-HTTP client shared by the supplier and
// tracking connections.
package httpx

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Error is an answer that is not 2xx.
type Error struct {
	Service string
	Status  int
	Message string
	Body    []byte
}

func (e *Error) Error() string {
	return fmt.Sprintf("%s: %s (HTTP %d)", e.Service, e.Message, e.Status)
}

// Status returns the HTTP status of an Error, 0 for any other error.
func Status(err error) int {
	if e, ok := err.(*Error); ok {
		return e.Status
	}
	return 0
}

// Client is for the fixed addresses of known services.
func Client() *http.Client { return &http.Client{Timeout: 30 * time.Second} }

// Guarded is for addresses typed in the admin panel: it does not connect to this
// server or its private network (so a shop manager cannot reach what only the server
// can) and does not follow redirects, which would carry the API key along.
// SHOP_ALLOW_PRIVATE_URLS=1 allows private addresses, e.g. an ERP on the same network.
func Guarded() *http.Client {
	d := &net.Dialer{Timeout: 10 * time.Second}
	if v := os.Getenv("SHOP_ALLOW_PRIVATE_URLS"); v != "1" && v != "true" {
		d.Control = func(_, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			if ip := net.ParseIP(host); ip == nil || !public(ip) {
				return fmt.Errorf("%s is a private address (set SHOP_ALLOW_PRIVATE_URLS=1 on the server to allow it)", host)
			}
			return nil
		}
	}
	return &http.Client{Timeout: 30 * time.Second,
		// No Proxy: the address check must see the real target.
		Transport:     &http.Transport{DialContext: d.DialContext, TLSHandshakeTimeout: 10 * time.Second, MaxIdleConns: 10, IdleConnTimeout: time.Minute},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

var cgnat = net.IPNet{IP: net.IPv4(100, 64, 0, 0).To4(), Mask: net.CIDRMask(10, 32)}

func public(ip net.IP) bool {
	return !(ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || cgnat.Contains(ip))
}

// JSON sends in (nil = no body) and decodes a 2xx answer into out (nil = ignored).
func JSON(ctx context.Context, hc *http.Client, service, method, url string, header map[string]string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, body)
	if err != nil {
		return fmt.Errorf("%s: %w", service, err)
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "go-shop")
	for k, v := range header {
		req.Header.Set(k, v)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return fmt.Errorf("%s: %w", service, err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return fmt.Errorf("%s: %w", service, err)
	}
	if resp.StatusCode/100 != 2 {
		return &Error{Service: service, Status: resp.StatusCode, Message: message(b, resp.Status), Body: b}
	}
	if out == nil || len(bytes.TrimSpace(b)) == 0 {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	if err := dec.Decode(out); err != nil {
		return fmt.Errorf("%s: unexpected answer: %.200s", service, b)
	}
	return nil
}

// message finds the explanation in the error bodies of the services.
func message(b []byte, status string) string {
	var v map[string]any
	if json.Unmarshal(b, &v) != nil {
		if s := strings.TrimSpace(string(b)); s != "" && !strings.HasPrefix(s, "<") {
			return fmt.Sprintf("%.200s", s)
		}
		return status
	}
	var parts []string
	add := func(x any) {
		s, ok := x.(string)
		if !ok || s == "" {
			return
		}
		for _, p := range parts {
			if strings.Contains(p, s) {
				return
			}
		}
		parts = append(parts, s)
	}
	for _, path := range []string{"error.message", "meta.message", "message", "errors.reason", "error", "detail", "result", "title"} {
		x, _ := Lookup(v, path)
		add(x)
	}
	if list, ok := v["details"].([]any); ok {
		for _, d := range list {
			for _, k := range []string{"reference", "message"} {
				x, _ := Lookup(d, k)
				add(x)
			}
		}
	}
	if len(parts) == 0 {
		return fmt.Sprintf("%.200s", b)
	}
	return strings.Join(parts, ": ")
}

// Lookup reads a dotted path ("data.orders.0.id") in decoded JSON.
func Lookup(v any, path string) (any, bool) {
	if path == "" || path == "." {
		return v, v != nil
	}
	for _, k := range strings.Split(path, ".") {
		switch x := v.(type) {
		case map[string]any:
			n, ok := x[k]
			if !ok {
				return nil, false
			}
			v = n
		case []any:
			i, err := strconv.Atoi(k)
			if err != nil || i < 0 || i >= len(x) {
				return nil, false
			}
			v = x[i]
		default:
			return nil, false
		}
	}
	return v, v != nil
}

// Text turns a decoded JSON scalar into a string ("" for null, lists and objects).
func Text(v any) string {
	switch x := v.(type) {
	case string:
		return strings.TrimSpace(x)
	case json.Number:
		return x.String()
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case int, int64:
		return fmt.Sprint(x)
	case bool:
		return strconv.FormatBool(x)
	}
	return ""
}

// PathText is Text of Lookup.
func PathText(v any, path string) string {
	if path == "" {
		return ""
	}
	x, _ := Lookup(v, path)
	return Text(x)
}

// Cents reads a decimal amount given as text or number ("12.50" → 1250).
func Cents(v any) int64 {
	f, err := strconv.ParseFloat(strings.ReplaceAll(Text(v), ",", "."), 64)
	if err != nil || f < 0 {
		return 0
	}
	return int64(f*100 + 0.5)
}
