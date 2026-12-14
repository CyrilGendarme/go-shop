// Package contact handles a JSON contact form: honeypot, per-IP rate limit, SMTP delivery.
//
// The browser POSTs {"name","email","message","lang","website"} as application/json
// (website is the honeypot). The Hugo partial shop/contact-form.html and cart.js send that.
package contact

import (
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/mail"
	"net/smtp"
	"os"
	"strings"
	"sync"
	"time"
)

// Config for Handler. Zero SMTPHost means messages are only logged.
type Config struct {
	SiteName  string // used in the subject
	To        string
	From      string // envelope/header sender, must be allowed by the SMTP server
	SMTPHost  string
	SMTPPort  string // default 587
	SMTPUser  string
	SMTPPass  string
	PerHour   int // messages per IP per hour, default 5
	MaxLength int // message bytes, default 10000
	Logger    *log.Logger
	// Send replaces SMTP delivery (tests, other transports).
	Send func(m Message) error
}

// FromEnv reads SMTP_HOST, SMTP_PORT, SMTP_USER, SMTP_PASS, SMTP_FROM, CONTACT_TO.
func FromEnv(siteName, defaultTo string) Config {
	to := os.Getenv("CONTACT_TO")
	if to == "" {
		to = defaultTo
	}
	from := os.Getenv("SMTP_FROM")
	if from == "" {
		from = os.Getenv("SMTP_USER")
	}
	return Config{SiteName: siteName, To: to, From: from, SMTPHost: os.Getenv("SMTP_HOST"), SMTPPort: os.Getenv("SMTP_PORT"),
		SMTPUser: os.Getenv("SMTP_USER"), SMTPPass: os.Getenv("SMTP_PASS")}
}

// Message is a validated form submission.
type Message struct {
	Name, Email, Lang, Text, IP string
}

type limiter struct {
	mu   sync.Mutex
	seen map[string][]time.Time
	max  int
}

func (l *limiter) allow(ip string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	keep := l.seen[ip][:0]
	for _, t := range l.seen[ip] {
		if now.Sub(t) < time.Hour {
			keep = append(keep, t)
		}
	}
	if len(keep) >= l.max {
		l.seen[ip] = keep
		return false
	}
	l.seen[ip] = append(keep, now)
	return true
}

// Handler returns the POST endpoint (204 on success).
func Handler(cfg Config) http.Handler {
	if cfg.PerHour == 0 {
		cfg.PerHour = 5
	}
	if cfg.MaxLength == 0 {
		cfg.MaxLength = 10000
	}
	if cfg.SMTPPort == "" {
		cfg.SMTPPort = "587"
	}
	logger := cfg.Logger
	if logger == nil {
		logger = log.Default()
	}
	send := cfg.Send
	if send == nil {
		send = func(m Message) error { return sendSMTP(cfg, logger, m) }
	}
	lim := &limiter{seen: map[string][]time.Time{}, max: cfg.PerHour}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var in struct{ Name, Email, Message, Website, Lang string }
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, int64(cfg.MaxLength)+4096)).Decode(&in); err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		if in.Website != "" { // honeypot: pretend it worked
			w.WriteHeader(http.StatusNoContent)
			return
		}
		addr, err := mail.ParseAddress(strings.TrimSpace(in.Email))
		name := strings.TrimSpace(in.Name)
		if err != nil || name == "" || strings.TrimSpace(in.Message) == "" || len(in.Message) > cfg.MaxLength ||
			strings.ContainsAny(name+in.Lang, "\r\n") || len(name) > 200 {
			http.Error(w, "invalid form", http.StatusUnprocessableEntity)
			return
		}
		ip, _, _ := net.SplitHostPort(r.RemoteAddr)
		if !lim.allow(ip) {
			http.Error(w, "too many messages", http.StatusTooManyRequests)
			return
		}
		if err := send(Message{Name: name, Email: addr.Address, Lang: in.Lang, Text: in.Message, IP: ip}); err != nil {
			logger.Printf("contact: %v", err)
			http.Error(w, "could not send", http.StatusBadGateway)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}

func sendSMTP(cfg Config, logger *log.Logger, m Message) error {
	if cfg.SMTPHost == "" {
		logger.Printf("contact (SMTP not configured) from %s <%s> [%s]: %s", m.Name, m.Email, m.Lang, m.Text)
		return nil
	}
	body := fmt.Sprintf("From: %s <%s>\r\nTo: %s\r\nReply-To: %s <%s>\r\nSubject: [%s] Contact (%s)\r\nContent-Type: text/plain; charset=utf-8\r\n\r\n%s\r\n\r\n-- \r\n%s <%s>\r\n",
		cfg.SiteName, cfg.From, cfg.To, m.Name, m.Email, cfg.SiteName, m.Lang, m.Text, m.Name, m.Email)
	auth := smtp.PlainAuth("", cfg.SMTPUser, cfg.SMTPPass, cfg.SMTPHost)
	return smtp.SendMail(cfg.SMTPHost+":"+cfg.SMTPPort, auth, cfg.From, []string{cfg.To}, []byte(body))
}
