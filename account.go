package shop

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math/big"
	"net/http"
	"net/mail"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/CyrilGendarme/go-shop/internal/jsonfile"
	shopmail "github.com/CyrilGendarme/go-shop/mail"
	"github.com/CyrilGendarme/go-shop/orders"
)

// Customer accounts (page key "account"), without passwords: the customer types an
// email address, receives a 6-digit code and is signed in for 30 days.
//
//	POST {api}/account/code     {email, lang}  emails a sign-in code (always 202)
//	POST {api}/account/login    {email, code}  opens the session (HttpOnly cookie)
//	GET  {api}/account/me       the saved address and the orders (?light=1: no orders)
//	POST {api}/account/details  {address}      saves the delivery address
//	POST {api}/account/logout                  ends the session
//
// The email address is the account: every order placed with it is listed, including
// the ones placed before the first sign-in. The code proves the customer owns it.

const (
	accountCookie  = "goshop_account"
	accountSession = 30 * 24 * time.Hour
	codeTTL        = 15 * time.Minute
	codeTries      = 5  // wrong answers before a code is dropped
	codesPerDay    = 12 // codes sent per address and day: 60 guesses out of 1,000,000
	codesPerWindow = 4  // codes sent per address and codeTTL
	maxSessions    = 20 // per account, the oldest are dropped
)

var (
	codeIPLimit  = newLimiter(15, 15*time.Minute)
	loginIPLimit = newLimiter(40, 15*time.Minute)
)

type accountData struct {
	Address orders.Address `json:"address"`
	Created time.Time      `json:"created"`
}

type accountLogin struct {
	Email   string    `json:"email"`
	Expires time.Time `json:"expires"`
}

type accountFile struct {
	Accounts map[string]accountData  `json:"accounts"` // by lower-case email
	Sessions map[string]accountLogin `json:"sessions"` // by SHA-256 of the cookie
}

// loginCode is the pending code of an address (kept in memory: a restart only
// means asking for a new code).
type loginCode struct {
	sum     []byte
	expires time.Time
	tries   int
	sent    []time.Time // last 24 hours
}

type accountStore struct {
	file  *jsonfile.File[accountFile]
	mu    sync.Mutex
	codes map[string]*loginCode
}

// accountRoutes registers the account endpoints.
func (s *Shop) accountRoutes(mux *http.ServeMux) {
	s.accounts = &accountStore{file: jsonfile.New[accountFile](filepath.Join(s.dataDir, "accounts.json")), codes: map[string]*loginCode{}}
	p := s.cfg.APIPrefix + "/account"
	mux.HandleFunc(p+"/code", s.handleAccountCode)
	mux.HandleFunc(p+"/login", s.handleAccountLogin)
	mux.HandleFunc(p+"/me", s.handleAccountMe)
	mux.HandleFunc(p+"/details", s.handleAccountDetails)
	mux.HandleFunc(p+"/logout", s.handleAccountLogout)
}

func (s *Shop) codeSum(email, code string) []byte {
	m := hmac.New(sha256.New, s.secret)
	m.Write([]byte("account-code|" + email + "|" + code))
	return m.Sum(nil)
}

// newCode returns a fresh code for email, or false when too many were sent.
func (s *Shop) newCode(email string) (string, bool) {
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return "", false
	}
	code := fmt.Sprintf("%06d", n)
	a, now := s.accounts, time.Now()
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.codes) > 5000 {
		for k, c := range a.codes {
			if len(c.sent) == 0 || now.Sub(c.sent[len(c.sent)-1]) > 24*time.Hour {
				delete(a.codes, k)
			}
		}
	}
	c := a.codes[email]
	if c == nil {
		c = &loginCode{}
		a.codes[email] = c
	}
	var kept []time.Time
	recent := 0
	for _, t := range c.sent {
		if now.Sub(t) < 24*time.Hour {
			kept = append(kept, t)
		}
		if now.Sub(t) < codeTTL {
			recent++
		}
	}
	c.sent = kept
	if len(kept) >= codesPerDay || recent >= codesPerWindow {
		return "", false
	}
	c.sent = append(c.sent, now)
	c.sum, c.expires, c.tries = s.codeSum(email, code), now.Add(codeTTL), 0
	return code, true
}

// useCode checks a code; a right one works once.
func (s *Shop) useCode(email, code string) bool {
	a := s.accounts
	a.mu.Lock()
	defer a.mu.Unlock()
	c := a.codes[email]
	if c == nil || c.sum == nil || time.Now().After(c.expires) {
		return false
	}
	if !hmac.Equal(c.sum, s.codeSum(email, code)) {
		if c.tries++; c.tries >= codeTries {
			c.sum = nil
		}
		return false
	}
	c.sum = nil
	return true
}

func normalEmail(v string) (string, bool) {
	addr, err := mail.ParseAddress(strings.TrimSpace(v))
	if err != nil || len(addr.Address) > 254 {
		return "", false
	}
	return strings.ToLower(addr.Address), true
}

// handleAccountCode: POST {email, lang} → emails a sign-in code. The answer is the
// same whether or not the address has orders.
func (s *Shop) handleAccountCode(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Email   string `json:"email"`
		Lang    string `json:"lang"`
		Website string `json:"website"`
	}
	if !decode(w, r, &in) {
		return
	}
	email, ok := normalEmail(in.Email)
	if !ok || in.Website != "" {
		writeErr(w, http.StatusUnprocessableEntity, "invalid email")
		return
	}
	if !codeIPLimit.allow(clientIP(r)) {
		writeErr(w, http.StatusTooManyRequests, "too many attempts, try again later")
		return
	}
	code, ok := s.newCode(email)
	if !ok {
		writeErr(w, http.StatusTooManyRequests, "too many attempts, try again later")
		return
	}
	if s.mailer != nil {
		go s.sendCodeMail(email, code, s.Catalog.Lang(in.Lang))
	}
	writeJSON(w, http.StatusAccepted, map[string]bool{"ok": true})
}

func (s *Shop) sendCodeMail(email, code, lang string) {
	t := accountTextFor(lang)
	mt, ok := MailText[lang]
	if !ok {
		mt = MailText["en"]
	}
	body := t.Intro + "\n\n    " + code + "\n\n"
	if page := s.Catalog.File(lang).Pages["account"]; page != "" {
		// After "#": never sent to the server or to another site. The page fills in the
		// form, the customer still presses "Sign in" (mail scanners open links).
		body += t.Link + "\n" + page + "#email=" + url.QueryEscape(email) + "&code=" + code + "\n\n"
	}
	body += t.Valid + " " + statusTextFor(lang).LinkIgnore + "\n\n" + mt.Thanks + "\n" + s.cfg.Name + "\n"
	if err := s.mailer.Send(shopmail.Message{To: []string{email}, Subject: fmt.Sprintf(t.Subject, code, s.cfg.Name), Body: body}); err != nil {
		s.log.Printf("shop: sign-in code: %v", err)
	}
}

func sessionKey(token string) string {
	h := sha256.Sum256([]byte(token))
	return hex.EncodeToString(h[:])
}

func (s *Shop) setAccountCookie(w http.ResponseWriter, r *http.Request, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{Name: accountCookie, Value: value, Path: s.cfg.APIPrefix, MaxAge: maxAge,
		HttpOnly: true, Secure: secure(r), SameSite: http.SameSiteLaxMode})
}

// handleAccountLogin: POST {email, code} → session cookie.
func (s *Shop) handleAccountLogin(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Email string `json:"email"`
		Code  string `json:"code"`
	}
	if !decode(w, r, &in) {
		return
	}
	if !loginIPLimit.allow(clientIP(r)) {
		writeErr(w, http.StatusTooManyRequests, "too many attempts, try again later")
		return
	}
	email, ok := normalEmail(in.Email)
	code := strings.NewReplacer(" ", "", "-", "").Replace(strings.TrimSpace(in.Code))
	if !ok || !s.useCode(email, code) {
		writeErr(w, http.StatusUnauthorized, "wrong or expired code")
		return
	}
	token, now := orders.NewToken()+orders.NewToken(), time.Now().UTC()
	_, err := s.accounts.file.Update(func(f *accountFile) error {
		if f.Accounts == nil {
			f.Accounts = map[string]accountData{}
		}
		if f.Sessions == nil {
			f.Sessions = map[string]accountLogin{}
		}
		if _, ok := f.Accounts[email]; !ok {
			f.Accounts[email] = accountData{Created: now}
		}
		n, oldest := 0, ""
		for k, l := range f.Sessions {
			if now.After(l.Expires) {
				delete(f.Sessions, k)
			} else if l.Email == email {
				n++
				if oldest == "" || l.Expires.Before(f.Sessions[oldest].Expires) {
					oldest = k
				}
			}
		}
		if n >= maxSessions {
			delete(f.Sessions, oldest)
		}
		f.Sessions[sessionKey(token)] = accountLogin{Email: email, Expires: now.Add(accountSession)}
		return nil
	})
	if err != nil {
		s.log.Printf("shop: account sign-in: %v", err)
		writeErr(w, http.StatusInternalServerError, "could not sign in")
		return
	}
	s.setAccountCookie(w, r, token, int(accountSession/time.Second))
	writeJSON(w, http.StatusOK, map[string]any{"signed_in": true, "email": email})
}

// accountOf returns the signed-in customer of a request.
func (s *Shop) accountOf(r *http.Request) (string, accountData, bool) {
	c, err := r.Cookie(accountCookie)
	if err != nil || c.Value == "" {
		return "", accountData{}, false
	}
	f, err := s.accounts.file.Read()
	if err != nil {
		s.log.Printf("shop: accounts: %v", err)
		return "", accountData{}, false
	}
	l, ok := f.Sessions[sessionKey(c.Value)]
	if !ok || time.Now().After(l.Expires) {
		return "", accountData{}, false
	}
	return l.Email, f.Accounts[l.Email], true
}

// handleAccountMe: GET → {signed_in, email, address, orders, open}. Signed out is a
// normal answer (200, signed_in false). The address is the saved one, else the one
// of the last order.
func (s *Shop) handleAccountMe(w http.ResponseWriter, r *http.Request) {
	email, data, ok := s.accountOf(r)
	if !ok {
		writeJSON(w, http.StatusOK, map[string]any{"signed_in": false})
		return
	}
	list, _, err := orders.Find(r.Context(), s.Orders, orders.Query{Email: email})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "could not read the orders")
		return
	}
	if data.Address == (orders.Address{}) && len(list) > 0 {
		data.Address = list[0].Shipping
	}
	out := map[string]any{"signed_in": true, "email": email, "address": data.Address, "open": !s.closed}
	if r.URL.Query().Get("light") == "" {
		oo := make([]orderOut, 0, len(list))
		for _, o := range list {
			oo = append(oo, s.customerOrder(o))
		}
		out["orders"] = oo
	}
	writeJSON(w, http.StatusOK, out)
}

// handleAccountDetails: POST {address} → saves the delivery address of the account.
func (s *Shop) handleAccountDetails(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Address orders.Address `json:"address"`
	}
	if !decode(w, r, &in) {
		return
	}
	email, _, ok := s.accountOf(r)
	if !ok {
		writeErr(w, http.StatusUnauthorized, "sign in first")
		return
	}
	clean(&in.Address)
	in.Address.Region = oneLine(in.Address.Region, 200)
	_, err := s.accounts.file.Update(func(f *accountFile) error {
		d := f.Accounts[email]
		d.Address = in.Address
		f.Accounts[email] = d
		return nil
	})
	if err != nil {
		s.log.Printf("shop: account details: %v", err)
		writeErr(w, http.StatusInternalServerError, "could not save")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"address": in.Address})
}

// handleAccountLogout: POST → ends this session, on the server too.
func (s *Shop) handleAccountLogout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "POST only")
		return
	}
	if c, err := r.Cookie(accountCookie); err == nil && c.Value != "" {
		if _, _, ok := s.accountOf(r); ok {
			if _, err := s.accounts.file.Update(func(f *accountFile) error {
				delete(f.Sessions, sessionKey(c.Value))
				return nil
			}); err != nil {
				s.log.Printf("shop: account sign-out: %v", err)
				writeErr(w, http.StatusInternalServerError, "could not sign out")
				return
			}
		}
	}
	s.setAccountCookie(w, r, "", -1)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// accountText holds the strings of the sign-in email. Subject: code, shop name.
type accountText struct{ Subject, Intro, Link, Valid string }

// AccountText is keyed by language; unknown languages use "en".
var AccountText = map[string]accountText{
	"en": {"%s is your sign-in code for %s", "Here is your code to sign in to your account:", "Or open this page and press “Sign in”:", "The code is valid for 15 minutes."},
	"fr": {"%s est votre code de connexion %s", "Voici votre code pour vous connecter à votre compte :", "Ou ouvrez cette page et cliquez sur « Se connecter » :", "Le code est valable 15 minutes."},
	"nl": {"%s is je inlogcode voor %s", "Hier is je code om in te loggen op je account:", "Of open deze pagina en klik op “Inloggen”:", "De code is 15 minuten geldig."},
	"de": {"%s ist Ihr Anmeldecode für %s", "Hier ist Ihr Code für die Anmeldung in Ihrem Konto:", "Oder öffnen Sie diese Seite und klicken Sie auf „Anmelden“:", "Der Code ist 15 Minuten gültig."},
	"es": {"%s es tu código de acceso a %s", "Aquí tienes tu código para entrar en tu cuenta:", "O abre esta página y pulsa «Entrar»:", "El código es válido durante 15 minutos."},
	"ca": {"%s és el teu codi d'accés a %s", "Aquí tens el codi per entrar al teu compte:", "O obre aquesta pàgina i prem «Entra»:", "El codi és vàlid durant 15 minuts."},
	"it": {"%s è il tuo codice di accesso a %s", "Ecco il codice per accedere al tuo account:", "Oppure apri questa pagina e premi «Accedi»:", "Il codice è valido per 15 minuti."},
	"pt": {"%s é o teu código de acesso à %s", "Aqui está o código para entrares na tua conta:", "Ou abre esta página e carrega em «Entrar»:", "O código é válido durante 15 minutos."},
	"pl": {"%s to Twój kod logowania do %s", "Oto kod do zalogowania się na Twoje konto:", "Możesz też otworzyć tę stronę i kliknąć „Zaloguj się”:", "Kod jest ważny przez 15 minut."},
	"cs": {"%s je váš přihlašovací kód pro %s", "Zde je kód pro přihlášení k vašemu účtu:", "Nebo otevřete tuto stránku a klikněte na „Přihlásit se“:", "Kód platí 15 minut."},
	"sv": {"%s är din inloggningskod för %s", "Här är koden för att logga in på ditt konto:", "Eller öppna den här sidan och tryck på ”Logga in”:", "Koden gäller i 15 minuter."},
	"da": {"%s er din loginkode til %s", "Her er koden til at logge ind på din konto:", "Eller åbn denne side, og tryk på “Log ind”:", "Koden gælder i 15 minutter."},
	"no": {"%s er innloggingskoden din for %s", "Her er koden for å logge inn på kontoen din:", "Eller åpne denne siden og trykk på «Logg inn»:", "Koden gjelder i 15 minutter."},
	"fi": {"%s on kirjautumiskoodisi: %s", "Tässä on koodi, jolla kirjaudut tilillesi:", "Tai avaa tämä sivu ja paina ”Kirjaudu sisään”:", "Koodi on voimassa 15 minuuttia."},
	"ro": {"%s este codul tău de conectare la %s", "Iată codul pentru a intra în contul tău:", "Sau deschide această pagină și apasă pe „Conectare”:", "Codul este valabil 15 minute."},
	"hu": {"%s a belépési kódod: %s", "Itt a kód, amellyel beléphetsz a fiókodba:", "Vagy nyisd meg ezt az oldalt, és kattints a „Belépés” gombra:", "A kód 15 percig érvényes."},
	"el": {"%s είναι ο κωδικός σύνδεσής σου για %s", "Ορίστε ο κωδικός για να συνδεθείς στον λογαριασμό σου:", "Ή άνοιξε αυτή τη σελίδα και πάτησε «Σύνδεση»:", "Ο κωδικός ισχύει για 15 λεπτά."},
}

func init() { AccountText["nb"] = AccountText["no"] }

func accountTextFor(lang string) accountText {
	if t, ok := AccountText[lang]; ok {
		return t
	}
	return AccountText["en"]
}
