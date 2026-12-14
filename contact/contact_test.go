package contact

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func post(h http.Handler, body string) int {
	r := httptest.NewRequest("POST", "/api/contact", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w.Code
}

func TestHandler(t *testing.T) {
	var got []Message
	h := Handler(Config{PerHour: 2, Send: func(m Message) error { got = append(got, m); return nil }})
	ok := `{"name":"A","email":"a@example.com","message":"hi"}`
	if c := post(h, ok); c != 204 || len(got) != 1 {
		t.Fatalf("ok: %d %v", c, got)
	}
	if c := post(h, `{"name":"A","email":"nope","message":"hi"}`); c != 422 {
		t.Errorf("bad email: %d", c)
	}
	if c := post(h, `{"name":"A","email":"a@example.com","message":"hi","website":"x"}`); c != 204 || len(got) != 1 {
		t.Errorf("honeypot: %d", c)
	}
	post(h, ok)
	if c := post(h, ok); c != 429 {
		t.Errorf("rate limit: %d", c)
	}
}
