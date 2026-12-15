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
	"es": {Subject: "Pedido %s confirmado", Hello: "Hola %s:", Intro: "Gracias por tu pedido. Hemos recibido tu pago y vamos a preparar tu paquete.", Items: "Tu pedido", Subtotal: "Subtotal", Shipping: "Envío", Total: "Total", Delivery: "Dirección de envío", Method: "Método de envío", Notes: "Tu nota", Questions: "¿Alguna pregunta? Responde a este email.", Thanks: "¡Gracias!"},
	"it": {Subject: "Ordine %s confermato", Hello: "Ciao %s,", Intro: "Grazie per il tuo ordine. Abbiamo ricevuto il pagamento e prepariamo il tuo pacco.", Items: "Il tuo ordine", Subtotal: "Subtotale", Shipping: "Spedizione", Total: "Totale", Delivery: "Indirizzo di spedizione", Method: "Metodo di spedizione", Notes: "La tua nota", Questions: "Domande? Rispondi pure a questa email.", Thanks: "Grazie,"},
	"pt": {Subject: "Encomenda %s confirmada", Hello: "Olá %s,", Intro: "Obrigado pela tua encomenda. Recebemos o teu pagamento e vamos preparar a tua encomenda.", Items: "A tua encomenda", Subtotal: "Subtotal", Shipping: "Envio", Total: "Total", Delivery: "Morada de entrega", Method: "Método de envio", Notes: "A tua nota", Questions: "Alguma dúvida? Responde a este email.", Thanks: "Obrigado,"},
	"pl": {Subject: "Zamówienie %s potwierdzone", Hello: "Cześć %s,", Intro: "Dziękujemy za zamówienie. Otrzymaliśmy Twoją płatność i przygotowujemy paczkę.", Items: "Twoje zamówienie", Subtotal: "Suma częściowa", Shipping: "Dostawa", Total: "Razem", Delivery: "Adres dostawy", Method: "Sposób dostawy", Notes: "Twoje uwagi", Questions: "Pytania? Po prostu odpowiedz na tego e-maila.", Thanks: "Dziękujemy,"},
	"cs": {Subject: "Objednávka %s potvrzena", Hello: "Dobrý den, %s,", Intro: "Děkujeme za vaši objednávku. Platbu jsme přijali a chystáme váš balíček.", Items: "Vaše objednávka", Subtotal: "Mezisoučet", Shipping: "Doprava", Total: "Celkem", Delivery: "Doručovací adresa", Method: "Způsob dopravy", Notes: "Vaše poznámka", Questions: "Máte dotaz? Stačí odpovědět na tento e-mail.", Thanks: "Děkujeme,"},
	"sv": {Subject: "Beställning %s bekräftad", Hello: "Hej %s!", Intro: "Tack för din beställning. Vi har fått din betalning och gör i ordning ditt paket.", Items: "Din beställning", Subtotal: "Delsumma", Shipping: "Frakt", Total: "Totalt", Delivery: "Leveransadress", Method: "Leveranssätt", Notes: "Ditt meddelande", Questions: "Frågor? Svara bara på det här mejlet.", Thanks: "Tack,"},
	"da": {Subject: "Bestilling %s bekræftet", Hello: "Hej %s", Intro: "Tak for din bestilling. Vi har modtaget din betaling og gør din pakke klar.", Items: "Din bestilling", Subtotal: "Subtotal", Shipping: "Levering", Total: "I alt", Delivery: "Leveringsadresse", Method: "Leveringsmetode", Notes: "Din bemærkning", Questions: "Spørgsmål? Svar bare på denne mail.", Thanks: "Tak,"},
	"no": {Subject: "Bestilling %s bekreftet", Hello: "Hei %s!", Intro: "Takk for bestillingen. Vi har mottatt betalingen din og gjør pakken din klar.", Items: "Bestillingen din", Subtotal: "Delsum", Shipping: "Frakt", Total: "Totalt", Delivery: "Leveringsadresse", Method: "Leveringsmåte", Notes: "Merknaden din", Questions: "Spørsmål? Bare svar på denne e-posten.", Thanks: "Takk,"},
	"nb": {Subject: "Bestilling %s bekreftet", Hello: "Hei %s!", Intro: "Takk for bestillingen. Vi har mottatt betalingen din og gjør pakken din klar.", Items: "Bestillingen din", Subtotal: "Delsum", Shipping: "Frakt", Total: "Totalt", Delivery: "Leveringsadresse", Method: "Leveringsmåte", Notes: "Merknaden din", Questions: "Spørsmål? Bare svar på denne e-posten.", Thanks: "Takk,"},
	"fi": {Subject: "Tilaus %s vahvistettu", Hello: "Hei %s,", Intro: "Kiitos tilauksestasi. Olemme vastaanottaneet maksusi ja pakkaamme lähetyksesi.", Items: "Tilauksesi", Subtotal: "Välisumma", Shipping: "Toimitus", Total: "Yhteensä", Delivery: "Toimitusosoite", Method: "Toimitustapa", Notes: "Viestisi", Questions: "Kysyttävää? Vastaa vain tähän sähköpostiin.", Thanks: "Kiitos,"},
	"ro": {Subject: "Comanda %s a fost confirmată", Hello: "Bună, %s,", Intro: "Mulțumim pentru comandă. Am primit plata și îți pregătim coletul.", Items: "Comanda ta", Subtotal: "Subtotal", Shipping: "Livrare", Total: "Total", Delivery: "Adresa de livrare", Method: "Metoda de livrare", Notes: "Nota ta", Questions: "Ai întrebări? Răspunde la acest e-mail.", Thanks: "Mulțumim,"},
	"hu": {Subject: "%s rendelés visszaigazolva", Hello: "Szia %s!", Intro: "Köszönjük a rendelést. Megkaptuk a fizetést, és készítjük a csomagodat.", Items: "A rendelésed", Subtotal: "Részösszeg", Shipping: "Szállítás", Total: "Összesen", Delivery: "Szállítási cím", Method: "Szállítási mód", Notes: "A megjegyzésed", Questions: "Kérdésed van? Csak válaszolj erre az e-mailre.", Thanks: "Köszönjük,"},
	"el": {Subject: "Η παραγγελία %s επιβεβαιώθηκε", Hello: "Γεια σου %s,", Intro: "Ευχαριστούμε για την παραγγελία σου. Λάβαμε την πληρωμή σου και ετοιμάζουμε το δέμα σου.", Items: "Η παραγγελία σου", Subtotal: "Μερικό σύνολο", Shipping: "Αποστολή", Total: "Σύνολο", Delivery: "Διεύθυνση αποστολής", Method: "Τρόπος αποστολής", Notes: "Η σημείωσή σου", Questions: "Ερωτήσεις; Απλώς απάντησε σε αυτό το email.", Thanks: "Ευχαριστούμε,"},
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
	fmt.Fprintf(&b, "\n  %s: %s\n  %s: %s\n", t.Subtotal, money(o.SubtotalCents, o.Currency), t.Shipping, money(o.ShippingCents, o.Currency))
	if o.DiscountCents > 0 {
		fmt.Fprintf(&b, "  %s %s: -%s\n", statusTextFor(o.Lang).Discount, o.DiscountCode, money(o.DiscountCents, o.Currency))
	}
	fmt.Fprintf(&b, "  %s: %s\n", t.Total, money(o.TotalCents, o.Currency))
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
	follow := ""
	if u := s.trackURL(o); u != "" {
		follow = statusTextFor(o.Lang).FollowOrder + ": " + u + "\n"
	}
	if u := s.invoiceURL(o); u != "" {
		follow += statusTextFor(o.Lang).Invoice + ": " + u + "\n"
	}
	if follow != "" {
		follow += "\n"
	}
	body := fmt.Sprintf(t.Hello, o.Shipping.FirstName) + "\n\n" + t.Intro + "\n\n" + follow + orderSummary(t, o) +
		"\n" + s.legalFooter(o.Lang) + "\n" + t.Questions + "\n\n" + t.Thanks + "\n" + name + "\n" + info.URL + "\n"
	if o.Meta["quiet"] != "1" {
		if err := s.mailer.Send(shopmail.Message{To: []string{o.Email}, ReplyTo: shopTo, Subject: fmt.Sprintf(t.Subject, o.Reference) + " — " + name, Body: body}); err != nil {
			s.log.Printf("shop: confirmation mail %s: %v", o.Reference, err)
		}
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

// legalFooter: right of withdrawal, links to the withdrawal form, returns and terms
// pages, and the seller's identity (information confirmed on a durable medium).
func (s *Shop) legalFooter(lang string) string {
	t := legalTextFor(lang)
	f := s.Catalog.File(lang)
	days := f.Shop.WithdrawalDays
	if days < 14 {
		days = 14
	}
	var b strings.Builder
	fmt.Fprintf(&b, t.Withdraw+"\n", days)
	for _, p := range [][2]string{{t.WithdrawHere, "withdraw"}, {t.Returns, "returns"}, {t.Terms, "terms"}} {
		if u := f.Pages[p[1]]; u != "" {
			fmt.Fprintf(&b, "%s: %s\n", p[0], u)
		}
	}
	b.WriteString("\n" + s.sellerBlock(lang))
	return b.String()
}
