package shop

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"
)

// browser keeps the account cookie, each with its own address (rate limits).
type browser struct {
	t      *testing.T
	s      *Shop
	ip     string
	cookie *http.Cookie
}

func (b *browser) do(method, path, body string) (int, string) {
	b.t.Helper()
	r := httptest.NewRequest(method, "/api/shop/account"+path, strings.NewReader(body))
	r.Header.Set("X-Forwarded-For", b.ip)
	r.Header.Set("X-Forwarded-Proto", "https")
	if b.cookie != nil {
		r.AddCookie(b.cookie)
	}
	w := httptest.NewRecorder()
	b.s.Handler.ServeHTTP(w, r)
	for _, c := range w.Result().Cookies() {
		if c.Name == accountCookie {
			if !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode {
				b.t.Errorf("weak cookie %+v", c)
			}
			if b.cookie = c; c.MaxAge < 0 {
				b.cookie = nil
			}
		}
	}
	return w.Code, w.Body.String()
}

var sixDigits = regexp.MustCompile(`(?m)^    (\d{6})$`)

// code asks for a code and reads it from the mailbox.
func (b *browser) code(mb *mailbox, email string) string {
	b.t.Helper()
	mb.mu.Lock()
	n := len(mb.msgs)
	mb.mu.Unlock()
	if c, body := b.do("POST", "/code", `{"email":"`+email+`","lang":"fr"}`); c != 202 {
		b.t.Fatalf("code: %d %s", c, body)
	}
	for i := 0; i < 200; i++ {
		mb.mu.Lock()
		if len(mb.msgs) > n {
			m := mb.msgs[len(mb.msgs)-1]
			mb.mu.Unlock()
			f := sixDigits.FindStringSubmatch(m.Body)
			if f == nil || !strings.EqualFold(m.To[0], email) || !strings.Contains(m.Subject, "code de connexion") {
				b.t.Fatalf("mail %+v", m)
			}
			return f[1]
		}
		mb.mu.Unlock()
		time.Sleep(5 * time.Millisecond)
	}
	b.t.Fatal("no mail")
	return ""
}

func wrong(code string) string {
	if code == "000000" {
		return "000001"
	}
	return "000000"
}

func TestAccount(t *testing.T) {
	s, mb := mgmtShop(t, nil)
	paid := checkoutOrder(t, s, `[{"sku":"mug","quantity":1}]`, "")["reference"].(string)
	pay(t, s, paid, 1500)
	draft := checkoutOrder(t, s, `[{"sku":"mug","quantity":1}]`, "")["reference"].(string)

	ann := &browser{t: t, s: s, ip: "10.1.0.1"}
	if c, body := ann.do("GET", "/me", ""); c != 200 || strings.TrimSpace(body) != `{"signed_in":false}` {
		t.Fatalf("signed out: %d %s", c, body)
	}
	if c, _ := ann.do("POST", "/details", `{"address":{"city":"X"}}`); c != 401 {
		t.Fatalf("details without session: %d", c)
	}
	code := ann.code(mb, "Ann@Example.com")
	if c, _ := ann.do("POST", "/login", `{"email":"ann@example.com","code":"`+wrong(code)+`"}`); c != 401 || ann.cookie != nil {
		t.Fatalf("wrong code: %d", c)
	}
	if c, _ := ann.do("POST", "/login", `{"email":"bob@example.com","code":"`+code+`"}`); c != 401 {
		t.Fatalf("code of another address: %d", c)
	}
	if c, body := ann.do("POST", "/login", `{"email":"ann@example.com","code":"`+code[:3]+" "+code[3:]+`"}`); c != 200 || ann.cookie == nil {
		t.Fatalf("login: %d %s", c, body)
	}
	other := &browser{t: t, s: s, ip: "10.1.0.2"}
	if c, _ := other.do("POST", "/login", `{"email":"ann@example.com","code":"`+code+`"}`); c != 401 {
		t.Fatalf("code used twice: %d", c)
	}

	// Orders placed before the first sign-in, without the drafts; address of the last order.
	_, body := ann.do("GET", "/me", "")
	for _, want := range []string{paid, `"signed_in":true`, `"line1":"Rue 1"`, `"invoice_url":"https://`} {
		if !strings.Contains(body, want) {
			t.Errorf("me lacks %s: %s", want, body)
		}
	}
	if strings.Contains(body, draft) {
		t.Error("draft listed")
	}
	if _, body := ann.do("GET", "/me?light=1", ""); strings.Contains(body, paid) || !strings.Contains(body, "Rue 1") {
		t.Errorf("light: %s", body)
	}
	if c, _ := ann.do("POST", "/details", `{"address":{"first_name":"Ann","line1":"Rue 2","country":"be"}}`); c != 200 {
		t.Fatalf("details: %d", c)
	}
	if _, body := ann.do("GET", "/me?light=1", ""); !strings.Contains(body, "Rue 2") || !strings.Contains(body, `"country":"BE"`) {
		t.Errorf("saved address: %s", body)
	}

	// Someone else sees nothing of Ann's.
	code = other.code(mb, "bob@example.com")
	if c, _ := other.do("POST", "/login", `{"email":"bob@example.com","code":"`+code+`"}`); c != 200 {
		t.Fatalf("bob: %d", c)
	}
	if _, body := other.do("GET", "/me", ""); strings.Contains(body, paid) || strings.Contains(body, "Rue") || !strings.Contains(body, `"orders":[]`) {
		t.Errorf("bob sees %s", body)
	}

	// Sign out ends the session on the server too.
	old := ann.cookie
	if c, _ := ann.do("GET", "/logout", ""); c != 405 {
		t.Errorf("logout by GET: %d", c)
	}
	if c, _ := ann.do("POST", "/logout", ""); c != 200 || ann.cookie != nil {
		t.Fatalf("logout: %d", c)
	}
	ann.cookie = old
	if _, body := ann.do("GET", "/me", ""); !strings.Contains(body, `"signed_in":false`) {
		t.Errorf("session alive after logout: %s", body)
	}
}

func TestAccountCodeLimits(t *testing.T) {
	s, mb := mgmtShop(t, nil)
	b := &browser{t: t, s: s, ip: "10.2.0.1"}
	code := b.code(mb, "eve@example.com")
	for i := 0; i < codeTries; i++ {
		b.do("POST", "/login", `{"email":"eve@example.com","code":"`+wrong(code)+`"}`)
	}
	if c, _ := b.do("POST", "/login", `{"email":"eve@example.com","code":"`+code+`"}`); c != 401 {
		t.Errorf("code survives %d wrong answers: %d", codeTries, c)
	}
	code = b.code(mb, "eve@example.com")
	s.accounts.codes["eve@example.com"].expires = time.Now().Add(-time.Second)
	if c, _ := b.do("POST", "/login", `{"email":"eve@example.com","code":"`+code+`"}`); c != 401 {
		t.Errorf("expired code: %d", c)
	}
	b.code(mb, "eve@example.com")
	b.code(mb, "eve@example.com")
	if c, _ := b.do("POST", "/code", `{"email":"eve@example.com"}`); c != 429 {
		t.Errorf("code %d in a row: %d", codesPerWindow+1, c)
	}
	for _, body := range []string{`{"email":"nope"}`, `{"email":"a@b.co","website":"x"}`} {
		if c, _ := b.do("POST", "/code", body); c != 422 {
			t.Errorf("%s: %d", body, c)
		}
	}
	for l := range StatusText {
		if _, ok := AccountText[l]; !ok {
			t.Errorf("no sign-in mail in %s", l)
		}
	}
}
