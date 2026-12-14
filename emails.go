package shop

import (
	"fmt"
	"strings"

	payments "github.com/CyrilGendarme/go-payments"
	shopmail "github.com/CyrilGendarme/go-shop/mail"
	"github.com/CyrilGendarme/go-shop/orders"
)

// mailText holds the strings of the order emails. Add a language with
// shop.MailText["de"] = shop.MailText["en"] (then translate) before shop.New.
type mailText struct {
	Subject, Hello, Intro, Items, Subtotal, Shipping, Total, Delivery, Method, Notes, Questions, Thanks string
}

// MailText is keyed by language; unknown languages use "en".
var MailText = map[string]mailText{
	"en": {Subject: "Order %s confirmed", Hello: "Hello %s,", Intro: "Thank you for your order. We received your payment and will prepare your parcel.",
		Items: "Your order", Subtotal: "Subtotal", Shipping: "Delivery", Total: "Total", Delivery: "Delivery address", Method: "Delivery method",
		Notes: "Your note", Questions: "Questions? Just reply to this email.", Thanks: "Thank you,"},
	"fr": {Subject: "Commande %s confirmée", Hello: "Bonjour %s,", Intro: "Merci pour votre commande. Nous avons bien reçu votre paiement et préparons votre colis.",
		Items: "Votre commande", Subtotal: "Sous-total", Shipping: "Livraison", Total: "Total", Delivery: "Adresse de livraison", Method: "Mode de livraison",
		Notes: "Votre note", Questions: "Une question ? Répondez simplement à cet e-mail.", Thanks: "Merci,"},
	"nl": {Subject: "Bestelling %s bevestigd", Hello: "Hallo %s,", Intro: "Bedankt voor je bestelling. We hebben je betaling ontvangen en maken je pakket klaar.",
		Items: "Je bestelling", Subtotal: "Subtotaal", Shipping: "Levering", Total: "Totaal", Delivery: "Leveringsadres", Method: "Leveringswijze",
		Notes: "Je opmerking", Questions: "Vragen? Antwoord gewoon op deze e-mail.", Thanks: "Bedankt,"},
	"de": {Subject: "Bestellung %s bestätigt", Hello: "Hallo %s,", Intro: "Vielen Dank für Ihre Bestellung. Wir haben Ihre Zahlung erhalten und bereiten Ihr Paket vor.",
		Items: "Ihre Bestellung", Subtotal: "Zwischensumme", Shipping: "Versand", Total: "Gesamt", Delivery: "Lieferadresse", Method: "Versandart",
		Notes: "Ihre Anmerkung", Questions: "Fragen? Antworten Sie einfach auf diese E-Mail.", Thanks: "Vielen Dank,"},
}

func money(cents int64, cur string) string { return payments.FormatDecimal(cents, cur) + " " + cur }

func orderSummary(t mailText, o *orders.Order) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s — %s\n\n", t.Items, o.Reference)
	for _, l := range o.Lines {
		name := l.Name
		if l.Options != "" {
			name += " (" + l.Options + ")"
		}
		fmt.Fprintf(&b, "  %d × %s  %s\n", l.Quantity, name, money(l.UnitCents*l.Quantity, o.Currency))
	}
	fmt.Fprintf(&b, "\n  %s: %s\n  %s: %s\n  %s: %s\n", t.Subtotal, money(o.SubtotalCents, o.Currency),
		t.Shipping, money(o.ShippingCents, o.Currency), t.Total, money(o.TotalCents, o.Currency))
	fmt.Fprintf(&b, "\n%s: %s\n\n%s:\n%s\n", t.Method, o.MethodName, t.Delivery, o.Shipping.Lines())
	if o.Notes != "" {
		fmt.Fprintf(&b, "\n%s:\n%s\n", t.Notes, o.Notes)
	}
	return b.String()
}

func (s *Shop) sendOrderMails(o *orders.Order) {
	if s.mailer == nil {
		return
	}
	t, ok := MailText[o.Lang]
	if !ok {
		t = MailText["en"]
	}
	info := s.Catalog.Info()
	name := s.cfg.Name
	shopTo := s.cfg.OrdersTo
	if shopTo == "" {
		shopTo = info.Email
	}
	body := fmt.Sprintf(t.Hello, o.Shipping.FirstName) + "\n\n" + t.Intro + "\n\n" + orderSummary(t, o) +
		"\n" + t.Questions + "\n\n" + t.Thanks + "\n" + name + "\n" + info.URL + "\n"
	if err := s.mailer.Send(shopmail.Message{To: []string{o.Email}, ReplyTo: shopTo, Subject: fmt.Sprintf(t.Subject, o.Reference) + " — " + name, Body: body}); err != nil {
		s.log.Printf("shop: confirmation mail %s: %v", o.Reference, err)
	}
	if shopTo == "" {
		return
	}
	en := MailText["en"]
	admin := fmt.Sprintf("New paid order %s (%s, %s %s)\n\nCustomer: %s <%s>\n\n%s\nPayment: %s %s\n",
		o.Reference, o.Lang, money(o.TotalCents, o.Currency), o.Status, o.Shipping.Name(), o.Email, orderSummary(en, o), o.Provider, o.PaymentID)
	if err := s.mailer.Send(shopmail.Message{To: []string{shopTo}, ReplyTo: o.Email, Subject: "[" + name + "] Order " + o.Reference + " — " + money(o.TotalCents, o.Currency), Body: admin}); err != nil {
		s.log.Printf("shop: order notification %s: %v", o.Reference, err)
	}
}
