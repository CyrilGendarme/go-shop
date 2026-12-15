package shop

import (
	"html/template"
	"net/http"
	"strings"

	payments "github.com/CyrilGendarme/go-payments"
	"github.com/CyrilGendarme/go-shop/orders"
)

type invoiceText struct {
	Invoice, Number, Date, Order, Seller, BillTo, ShipTo, Item, Qty, Unit, Amount, Subtotal, Delivery, Discount, Total,
	Paid, Refunded, Payment, VAT, Print string
}

// InvoiceText holds the invoice labels by language (unknown languages use "en").
var InvoiceText = map[string]invoiceText{
	"en": {"Invoice", "Invoice number", "Date", "Order", "Seller", "Billed to", "Delivered to", "Item", "Qty", "Unit price", "Amount", "Subtotal", "Delivery", "Discount", "Total", "Paid", "Refunded", "Payment", "VAT number", "Print / save as PDF"},
	"fr": {"Facture", "Numéro de facture", "Date", "Commande", "Vendeur", "Facturé à", "Livré à", "Article", "Qté", "Prix unitaire", "Montant", "Sous-total", "Livraison", "Réduction", "Total", "Payé", "Remboursé", "Paiement", "N° de TVA", "Imprimer / enregistrer en PDF"},
	"nl": {"Factuur", "Factuurnummer", "Datum", "Bestelling", "Verkoper", "Gefactureerd aan", "Geleverd aan", "Artikel", "Aantal", "Eenheidsprijs", "Bedrag", "Subtotaal", "Levering", "Korting", "Totaal", "Betaald", "Terugbetaald", "Betaling", "Btw-nummer", "Afdrukken / opslaan als pdf"},
	"de": {"Rechnung", "Rechnungsnummer", "Datum", "Bestellung", "Verkäufer", "Rechnung an", "Geliefert an", "Artikel", "Menge", "Einzelpreis", "Betrag", "Zwischensumme", "Versand", "Rabatt", "Gesamt", "Bezahlt", "Erstattet", "Zahlung", "USt-IdNr.", "Drucken / als PDF speichern"},
	"es": {"Factura", "Número de factura", "Fecha", "Pedido", "Vendedor", "Facturado a", "Entregado a", "Artículo", "Cant.", "Precio unitario", "Importe", "Subtotal", "Envío", "Descuento", "Total", "Pagado", "Reembolsado", "Pago", "NIF-IVA", "Imprimir / guardar como PDF"},
	"ca": {"Factura", "Número de factura", "Data", "Comanda", "Venedor", "Facturat a", "Lliurat a", "Article", "Quant.", "Preu unitari", "Import", "Subtotal", "Enviament", "Descompte", "Total", "Pagat", "Reemborsat", "Pagament", "NIF-IVA", "Imprimeix / desa com a PDF"},
	"it": {"Fattura", "Numero fattura", "Data", "Ordine", "Venditore", "Fatturato a", "Consegnato a", "Articolo", "Q.tà", "Prezzo unitario", "Importo", "Subtotale", "Spedizione", "Sconto", "Totale", "Pagato", "Rimborsato", "Pagamento", "Partita IVA", "Stampa / salva in PDF"},
	"pt": {"Fatura", "Número da fatura", "Data", "Encomenda", "Vendedor", "Faturado a", "Entregue a", "Artigo", "Qtd.", "Preço unitário", "Valor", "Subtotal", "Envio", "Desconto", "Total", "Pago", "Reembolsado", "Pagamento", "N.º de IVA", "Imprimir / guardar como PDF"},
	"pl": {"Faktura", "Numer faktury", "Data", "Zamówienie", "Sprzedawca", "Nabywca", "Adres dostawy", "Produkt", "Ilość", "Cena jedn.", "Kwota", "Suma częściowa", "Dostawa", "Rabat", "Razem", "Zapłacono", "Zwrócono", "Płatność", "NIP UE", "Drukuj / zapisz jako PDF"},
	"sv": {"Faktura", "Fakturanummer", "Datum", "Beställning", "Säljare", "Faktureras till", "Levereras till", "Artikel", "Antal", "Styckpris", "Belopp", "Delsumma", "Frakt", "Rabatt", "Totalt", "Betald", "Återbetald", "Betalning", "Momsnummer", "Skriv ut / spara som PDF"},
	"da": {"Faktura", "Fakturanummer", "Dato", "Bestilling", "Sælger", "Faktureret til", "Leveret til", "Vare", "Antal", "Stykpris", "Beløb", "Subtotal", "Levering", "Rabat", "I alt", "Betalt", "Refunderet", "Betaling", "Momsnummer", "Udskriv / gem som PDF"},
	"no": {"Faktura", "Fakturanummer", "Dato", "Bestilling", "Selger", "Fakturert til", "Levert til", "Vare", "Antall", "Enhetspris", "Beløp", "Delsum", "Frakt", "Rabatt", "Totalt", "Betalt", "Refundert", "Betaling", "MVA-nummer", "Skriv ut / lagre som PDF"},
}

func init() { InvoiceText["nb"] = InvoiceText["no"] }

var invoiceTpl = template.Must(template.New("invoice").Funcs(template.FuncMap{
	"money": func(c int64, cur string) string { return payments.FormatDecimal(c, cur) + " " + cur },
	"mul":   func(a, b int64) int64 { return a * b },
	"lines": func(a orders.Address) []string { return strings.Split(a.Lines(), "\n") },
	"date": func(o *orders.Order) string {
		d := o.InvoiceDate
		if d.IsZero() {
			d = o.PaidAt
		}
		if d.IsZero() {
			d = o.Created
		}
		return d.Format("2006-01-02")
	},
}).Parse(`<!doctype html><html lang="{{.O.Lang}}"><head><meta charset="utf-8"><meta name="robots" content="noindex">
<title>{{.T.Invoice}} {{.O.InvoiceNumber}}</title><style>
body{font:14px/1.45 system-ui,sans-serif;color:#111;max-width:800px;margin:2rem auto;padding:0 1rem}
h1{font-size:1.6rem;margin:0}.grid{display:grid;grid-template-columns:1fr 1fr;gap:1.5rem;margin:1.5rem 0}
h2{font-size:.8rem;text-transform:uppercase;letter-spacing:.05em;color:#666;margin:0 0 .3rem}p{margin:0}
table{width:100%;border-collapse:collapse;margin:1rem 0}th,td{text-align:left;padding:.45rem .3rem;border-bottom:1px solid #ddd}
td.n,th.n{text-align:right;white-space:nowrap}tfoot td{border:0}tfoot tr.t td{font-weight:700;font-size:1.1rem;border-top:2px solid #111}
.meta td{border:0;padding:.1rem .6rem .1rem 0}.note{color:#555;margin-top:1rem}button{margin-top:1.5rem}
@media print{button{display:none}body{margin:0}}</style></head><body>
<div class="grid"><div><h1>{{.T.Invoice}}</h1>
<table class="meta"><tr><td>{{.T.Number}}</td><td><strong>{{.O.InvoiceNumber}}</strong></td></tr>
<tr><td>{{.T.Date}}</td><td>{{date .O}}</td></tr><tr><td>{{.T.Order}}</td><td>{{.O.Reference}}</td></tr></table></div>
<div><h2>{{.T.Seller}}</h2><p><strong>{{if .I.LegalName}}{{.I.LegalName}}{{else}}{{.I.Name}}{{end}}</strong></p>
{{with .I.Address}}<p>{{.}}</p>{{end}}{{with .I.VAT}}<p>{{$.T.VAT}}: {{.}}</p>{{end}}{{with .I.Email}}<p>{{.}}</p>{{end}}</div></div>
<div class="grid"><div><h2>{{.T.BillTo}}</h2>{{range lines .Bill}}<p>{{.}}</p>{{end}}<p>{{.O.Email}}</p></div>
<div><h2>{{.T.ShipTo}}</h2>{{range lines .O.Shipping}}<p>{{.}}</p>{{end}}</div></div>
<table><thead><tr><th>{{.T.Item}}</th><th class="n">{{.T.Qty}}</th><th class="n">{{.T.Unit}}</th><th class="n">{{.T.Amount}}</th></tr></thead><tbody>
{{range .O.Lines}}<tr><td>{{.Name}}{{with .Options}} ({{.}}){{end}}<br><small>{{.SKU}}</small></td><td class="n">{{.Quantity}}</td><td class="n">{{money .UnitCents $.O.Currency}}</td><td class="n">{{money (mul .UnitCents .Quantity) $.O.Currency}}</td></tr>{{end}}
</tbody><tfoot><tr><td colspan="3" class="n">{{.T.Subtotal}}</td><td class="n">{{money .O.SubtotalCents .O.Currency}}</td></tr>
<tr><td colspan="3" class="n">{{.T.Delivery}}{{with .O.MethodName}} ({{.}}){{end}}</td><td class="n">{{money .O.ShippingCents .O.Currency}}</td></tr>
{{if .O.DiscountCents}}<tr><td colspan="3" class="n">{{.T.Discount}} {{.O.DiscountCode}}</td><td class="n">-{{money .O.DiscountCents .O.Currency}}</td></tr>{{end}}
<tr class="t"><td colspan="3" class="n">{{.T.Total}}</td><td class="n">{{money .O.TotalCents .O.Currency}}</td></tr>
{{if .O.RefundedCents}}<tr><td colspan="3" class="n">{{.T.Refunded}}</td><td class="n">-{{money .O.RefundedCents .O.Currency}}</td></tr>{{end}}
</tfoot></table>
<p>{{.T.Paid}}{{with .O.Provider}} — {{$.T.Payment}}: {{.}}{{end}}</p>
{{with .I.VATNote}}<p class="note">{{.}}</p>{{end}}
<button onclick="print()">{{.T.Print}}</button></body></html>`))

func (s *Shop) writeInvoice(w http.ResponseWriter, o *orders.Order) {
	t, ok := InvoiceText[o.Lang]
	if !ok {
		t = InvoiceText["en"]
	}
	bill := o.Shipping
	if o.Billing != nil {
		bill = *o.Billing
	}
	info := s.Catalog.File(o.Lang).Shop
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Robots-Tag", "noindex")
	if err := invoiceTpl.Execute(w, map[string]any{"O": o, "T": t, "I": info, "Bill": bill}); err != nil {
		s.log.Printf("shop: invoice %s: %v", o.Reference, err)
	}
}
