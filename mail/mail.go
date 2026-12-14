// Package mail sends plain-text emails over SMTP (STARTTLS on 587, implicit TLS on 465).
// With no host configured, messages are written to the log instead, so a shop
// runs on a laptop without any mail setup.
package mail

import (
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"log"
	"mime"
	"net"
	"net/smtp"
	"os"
	"strings"
	"time"
)

// Config of the SMTP relay.
type Config struct {
	Host, Port, User, Pass string
	From                   string // sender address, must be accepted by the relay
	FromName               string // display name, e.g. the shop name
	Logger                 *log.Logger
}

// FromEnv reads SMTP_HOST, SMTP_PORT (default 587), SMTP_USER, SMTP_PASS, SMTP_FROM (default SMTP_USER).
func FromEnv(fromName string) Config {
	c := Config{Host: os.Getenv("SMTP_HOST"), Port: os.Getenv("SMTP_PORT"), User: os.Getenv("SMTP_USER"),
		Pass: os.Getenv("SMTP_PASS"), From: os.Getenv("SMTP_FROM"), FromName: fromName}
	if c.From == "" {
		c.From = c.User
	}
	return c
}

// Message is one plain-text email.
type Message struct {
	To      []string
	ReplyTo string
	Subject string
	Body    string
}

// Sender sends messages. *Mailer implements it; tests use a func.
type Sender interface {
	Send(m Message) error
}

// SenderFunc adapts a function to Sender.
type SenderFunc func(m Message) error

// Send implements Sender.
func (f SenderFunc) Send(m Message) error { return f(m) }

// Mailer is the SMTP Sender.
type Mailer struct{ cfg Config }

// New returns a Mailer.
func New(cfg Config) *Mailer {
	if cfg.Port == "" {
		cfg.Port = "587"
	}
	if cfg.Logger == nil {
		cfg.Logger = log.Default()
	}
	return &Mailer{cfg: cfg}
}

// Configured reports whether an SMTP host is set.
func (m *Mailer) Configured() bool { return m.cfg.Host != "" }

func clean(s string) string { return strings.NewReplacer("\r", " ", "\n", " ").Replace(s) }

// Send delivers msg, or logs it when no host is configured.
func (m *Mailer) Send(msg Message) error {
	if len(msg.To) == 0 {
		return errors.New("mail: no recipient")
	}
	if m.cfg.Host == "" {
		m.cfg.Logger.Printf("mail (SMTP not configured) to %s: %s\n%s", strings.Join(msg.To, ", "), msg.Subject, msg.Body)
		return nil
	}
	from := m.cfg.From
	if m.cfg.FromName != "" {
		from = mime.QEncoding.Encode("utf-8", clean(m.cfg.FromName)) + " <" + m.cfg.From + ">"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "From: %s\r\nTo: %s\r\n", from, clean(strings.Join(msg.To, ", ")))
	if msg.ReplyTo != "" {
		fmt.Fprintf(&b, "Reply-To: %s\r\n", clean(msg.ReplyTo))
	}
	fmt.Fprintf(&b, "Subject: %s\r\nDate: %s\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\nContent-Transfer-Encoding: base64\r\n\r\n",
		mime.QEncoding.Encode("utf-8", clean(msg.Subject)), time.Now().Format(time.RFC1123Z))
	body := base64.StdEncoding.EncodeToString([]byte(strings.ReplaceAll(msg.Body, "\n", "\r\n")))
	for len(body) > 76 {
		b.WriteString(body[:76] + "\r\n")
		body = body[76:]
	}
	b.WriteString(body + "\r\n")
	return m.send(msg.To, []byte(b.String()))
}

func (m *Mailer) send(to []string, data []byte) error {
	addr := net.JoinHostPort(m.cfg.Host, m.cfg.Port)
	var auth smtp.Auth
	if m.cfg.User != "" {
		auth = smtp.PlainAuth("", m.cfg.User, m.cfg.Pass, m.cfg.Host)
	}
	if m.cfg.Port != "465" {
		return smtp.SendMail(addr, auth, m.cfg.From, to, data)
	}
	conn, err := tls.DialWithDialer(&net.Dialer{Timeout: 15 * time.Second}, "tcp", addr, &tls.Config{ServerName: m.cfg.Host})
	if err != nil {
		return err
	}
	c, err := smtp.NewClient(conn, m.cfg.Host)
	if err != nil {
		return err
	}
	defer c.Close()
	if auth != nil {
		if err := c.Auth(auth); err != nil {
			return err
		}
	}
	if err := c.Mail(m.cfg.From); err != nil {
		return err
	}
	for _, r := range to {
		if err := c.Rcpt(r); err != nil {
			return err
		}
	}
	w, err := c.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write(data); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return c.Quit()
}
