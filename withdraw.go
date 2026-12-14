package shop

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/mail"
	"os"
	"path/filepath"
	"strings"
	"time"

	shopmail "github.com/CyrilGendarme/go-shop/mail"
	"github.com/CyrilGendarme/go-shop/orders"
)

// EU withdrawal function (Directive 2011/83/EU art. 11a, added by Directive (EU) 2023/2673,
// in force since 19 June 2026): the consumer withdraws from the contract through a form
// reachable at any time ("Withdraw from contract here" → "Confirm withdrawal"), and gets
// an acknowledgement on a durable medium (email) with the statement and its date and time.

type withdrawIn struct {
	Lang      string `json:"lang"`
	Reference string `json:"reference"`
	Name      string `json:"name"`
	Email     string `json:"email"`
	Note      string `json:"note"`
	Website   string `json:"website"` // honeypot
}

type withdrawRecord struct {
	ReceivedAt time.Time `json:"received_at"`
	Lang       string    `json:"lang"`
	Reference  string    `json:"reference"`
	Name       string    `json:"name"`
	Email      string    `json:"email"`
	Note       string    `json:"note,omitempty"`
	Matched    bool      `json:"matched_order"`
	RemoteAddr string    `json:"remote_addr,omitempty"`
}

func oneLine(s string, max int) string {
	s = strings.TrimSpace(strings.NewReplacer("\r", " ", "\n", " ").Replace(s))
	if len(s) > max {
		s = s[:max]
	}
	return s
}

// handleWithdraw: POST {lang, reference, name, email, note} → {received_at}.
// The statement is always accepted and acknowledged (also for an unknown or mistyped
// reference: the shop checks it by hand); it is attached to the order when the
// reference and email match.
func (s *Shop) handleWithdraw(w http.ResponseWriter, r *http.Request) {
	var in withdrawIn
	if !decode(w, r, &in) {
		return
	}
	if in.Website != "" {
		writeErr(w, http.StatusBadRequest, "invalid form")
		return
	}
	in.Name, in.Reference = oneLine(in.Name, 200), strings.ToUpper(oneLine(in.Reference, 60))
	in.Note = strings.TrimSpace(in.Note)
	if len(in.Note) > 2000 {
		in.Note = in.Note[:2000]
	}
	addr, err := mail.ParseAddress(strings.TrimSpace(in.Email))
	var missing []string
	if in.Name == "" {
		missing = append(missing, "name")
	}
	if err != nil {
		missing = append(missing, "email")
	}
	if in.Reference == "" && in.Note == "" {
		missing = append(missing, "reference")
	}
	if len(missing) > 0 {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": "missing fields", "fields": missing})
		return
	}
	rec := withdrawRecord{ReceivedAt: time.Now().UTC(), Lang: in.Lang, Reference: in.Reference, Name: in.Name,
		Email: addr.Address, Note: in.Note, RemoteAddr: r.RemoteAddr}
	if in.Reference != "" && orders.ValidReference(in.Reference) {
		_, err := s.Orders.Update(r.Context(), in.Reference, func(o *orders.Order) error {
			if !strings.EqualFold(o.Email, rec.Email) {
				return errNoMatch
			}
			o.Withdrawals = append(o.Withdrawals, orders.Withdrawal{Time: rec.ReceivedAt, Name: rec.Name, Email: rec.Email, Note: rec.Note})
			o.History = append(o.History, orders.Change{Time: rec.ReceivedAt, Status: o.Status, Note: "withdrawal received"})
			o.Updated = rec.ReceivedAt
			return nil
		})
		rec.Matched = err == nil
	}
	if s.withdrawDir != "" {
		if err := os.MkdirAll(s.withdrawDir, 0o700); err == nil {
			b, _ := json.MarshalIndent(rec, "", "  ")
			name := rec.ReceivedAt.Format("20060102T150405.000Z") + "-" + safeName(rec.Reference) + ".json"
			if err := os.WriteFile(filepath.Join(s.withdrawDir, name), b, 0o600); err != nil {
				s.log.Printf("shop: withdrawal record: %v", err)
			}
		}
	}
	s.log.Printf("shop: withdrawal received ref=%q matched=%v", rec.Reference, rec.Matched)
	s.sendWithdrawMails(r.Context(), rec)
	writeJSON(w, http.StatusOK, map[string]any{"received_at": rec.ReceivedAt})
}

var errNoMatch = fmt.Errorf("no matching order")

func safeName(s string) string {
	s = strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' {
			return r
		}
		return -1
	}, strings.ToUpper(s))
	if s == "" {
		return "no-ref"
	}
	return s
}

func (s *Shop) sendWithdrawMails(_ context.Context, rec withdrawRecord) {
	if s.mailer == nil {
		return
	}
	t := withdrawTextFor(rec.Lang)
	info := s.Catalog.Info()
	shopTo := s.cfg.OrdersTo
	if shopTo == "" {
		shopTo = info.Email
	}
	when := rec.ReceivedAt.Format("2006-01-02 15:04:05") + " UTC"
	var b strings.Builder
	fmt.Fprintf(&b, t.Hello+"\n\n", rec.Name)
	fmt.Fprintf(&b, t.Intro+"\n\n", when)
	fmt.Fprintf(&b, "%s: %s\n%s: %s\n", t.Name, rec.Name, t.Email, rec.Email)
	if rec.Reference != "" {
		fmt.Fprintf(&b, "%s: %s\n", t.Order, rec.Reference)
	}
	if rec.Note != "" {
		fmt.Fprintf(&b, "%s:\n%s\n", t.Note, rec.Note)
	}
	fmt.Fprintf(&b, "%s: %s\n\n%s\n", t.Received, when, t.Next)
	if u := s.pageURL(rec.Lang, "returns"); u != "" {
		b.WriteString(u + "\n")
	}
	b.WriteString("\n" + s.sellerBlock(rec.Lang))
	subject := fmt.Sprintf(t.Subject, strings.TrimSpace(rec.Reference)) + " — " + s.cfg.Name
	if err := s.mailer.Send(shopmail.Message{To: []string{rec.Email}, ReplyTo: shopTo, Subject: subject, Body: b.String()}); err != nil {
		s.log.Printf("shop: withdrawal acknowledgement: %v", err)
	}
	if shopTo == "" {
		return
	}
	admin := fmt.Sprintf("Withdrawal received %s\n\nOrder: %s (matched: %v)\nName: %s\nEmail: %s\nLanguage: %s\n\n%s\n\nRefund within 14 days of this date (you may wait for the goods or proof of sending).\n",
		when, rec.Reference, rec.Matched, rec.Name, rec.Email, rec.Lang, rec.Note)
	if err := s.mailer.Send(shopmail.Message{To: []string{shopTo}, ReplyTo: rec.Email, Subject: "[" + s.cfg.Name + "] Withdrawal " + rec.Reference, Body: admin}); err != nil {
		s.log.Printf("shop: withdrawal notification: %v", err)
	}
}

// pageURL returns the absolute URL of a go-shop page (catalog.json "pages") in lang.
func (s *Shop) pageURL(lang, key string) string {
	return s.Catalog.File(lang).Pages[key]
}

// sellerBlock is the trader's identity, for the emails (durable medium).
func (s *Shop) sellerBlock(lang string) string {
	t := legalTextFor(lang)
	info := s.Catalog.File(lang).Shop
	name := info.LegalName
	if name == "" {
		name = s.cfg.Name
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s: %s", t.Seller, name)
	if info.Address != "" {
		b.WriteString(", " + info.Address)
	}
	b.WriteString("\n")
	if info.VAT != "" {
		fmt.Fprintf(&b, "%s: %s\n", t.VAT, info.VAT)
	}
	if info.Email != "" {
		b.WriteString(info.Email + "\n")
	}
	return b.String()
}
