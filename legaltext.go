package shop

// Texts of the withdrawal acknowledgement and of the legal part of the order
// confirmation (identity of the seller, right of withdrawal). Keyed by language;
// unknown languages use "en". Change or add one before shop.New.

type withdrawText struct {
	Subject, Hello, Intro, Name, Email, Order, Note, Received, Next string
}

type legalText struct {
	Seller, VAT string
	// Withdraw is a format with the number of days.
	Withdraw, WithdrawHere, Returns, Terms string
}

// WithdrawText: acknowledgement of a withdrawal (sent on a durable medium).
var WithdrawText = map[string]withdrawText{
	"en": {"Withdrawal received %s", "Hello %s,", "We received your withdrawal from the contract on %s. Here is your statement:", "Name", "Email", "Order", "Message", "Received on", "We will refund you within 14 days, using the same payment method. Please send the items back within 14 days; the return address and details are here:"},
	"fr": {"Rétractation reçue %s", "Bonjour %s,", "Nous avons bien reçu votre rétractation le %s. Voici votre déclaration :", "Nom", "E-mail", "Commande", "Message", "Reçue le", "Nous vous rembourserons dans les 14 jours, par le même moyen de paiement. Merci de nous renvoyer les articles dans les 14 jours ; l'adresse de retour et les modalités sont ici :"},
	"nl": {"Herroeping ontvangen %s", "Hallo %s,", "We hebben je herroeping van de overeenkomst ontvangen op %s. Dit is je verklaring:", "Naam", "E-mail", "Bestelling", "Bericht", "Ontvangen op", "We betalen je binnen 14 dagen terug, via dezelfde betaalmethode. Stuur de artikelen binnen 14 dagen terug; het retouradres en alle details vind je hier:"},
	"de": {"Widerruf erhalten %s", "Hallo %s,", "Wir haben Ihren Widerruf des Vertrags am %s erhalten. Ihre Erklärung:", "Name", "E-Mail", "Bestellung", "Nachricht", "Eingegangen am", "Wir erstatten Ihnen den Betrag innerhalb von 14 Tagen über dasselbe Zahlungsmittel. Bitte senden Sie die Artikel innerhalb von 14 Tagen zurück; Rücksendeadresse und Details finden Sie hier:"},
	"es": {"Desistimiento recibido %s", "Hola %s:", "Hemos recibido tu desistimiento del contrato el %s. Esta es tu declaración:", "Nombre", "Email", "Pedido", "Mensaje", "Recibido el", "Te devolveremos el importe en un plazo de 14 días, con el mismo medio de pago. Envíanos los artículos en un plazo de 14 días; la dirección de devolución y los detalles están aquí:"},
	"it": {"Recesso ricevuto %s", "Ciao %s,", "Abbiamo ricevuto il tuo recesso dal contratto il %s. Ecco la tua dichiarazione:", "Nome", "Email", "Ordine", "Messaggio", "Ricevuto il", "Ti rimborseremo entro 14 giorni, con lo stesso metodo di pagamento. Rispedisci gli articoli entro 14 giorni; indirizzo e istruzioni per il reso sono qui:"},
	"pt": {"Livre resolução recebida %s", "Olá %s,", "Recebemos a tua declaração de livre resolução do contrato em %s. Esta é a tua declaração:", "Nome", "Email", "Encomenda", "Mensagem", "Recebida em", "Vamos reembolsar-te no prazo de 14 dias, pelo mesmo meio de pagamento. Devolve os artigos no prazo de 14 dias; a morada de devolução e os detalhes estão aqui:"},
	"pl": {"Otrzymaliśmy odstąpienie od umowy %s", "Cześć %s,", "Twoje odstąpienie od umowy otrzymaliśmy %s. Oto Twoje oświadczenie:", "Imię i nazwisko", "E-mail", "Zamówienie", "Wiadomość", "Otrzymano", "Zwrócimy pieniądze w ciągu 14 dni tą samą metodą płatności. Odeślij produkty w ciągu 14 dni; adres zwrotu i szczegóły znajdziesz tutaj:"},
	"cs": {"Odstoupení od smlouvy přijato %s", "Dobrý den, %s,", "Vaše odstoupení od smlouvy jsme přijali %s. Vaše prohlášení:", "Jméno", "E-mail", "Objednávka", "Zpráva", "Přijato", "Peníze vám vrátíme do 14 dnů stejným platebním prostředkem. Zboží nám prosím vraťte do 14 dnů; adresu a podrobnosti najdete zde:"},
	"sv": {"Ångrande mottaget %s", "Hej %s!", "Vi tog emot ditt ångrande av avtalet den %s. Här är ditt meddelande:", "Namn", "E-post", "Beställning", "Meddelande", "Mottaget", "Vi betalar tillbaka inom 14 dagar med samma betalsätt. Skicka tillbaka varorna inom 14 dagar; returadress och information finns här:"},
	"da": {"Fortrydelse modtaget %s", "Hej %s", "Vi har modtaget din fortrydelse af aftalen den %s. Her er din erklæring:", "Navn", "E-mail", "Ordre", "Besked", "Modtaget", "Vi tilbagebetaler beløbet inden for 14 dage med samme betalingsmiddel. Send varerne retur inden for 14 dage; returadresse og detaljer finder du her:"},
	"no": {"Angring mottatt %s", "Hei %s!", "Vi mottok angringen din av avtalen %s. Her er erklæringen din:", "Navn", "E-post", "Ordre", "Melding", "Mottatt", "Vi betaler tilbake innen 14 dager med samme betalingsmåte. Send varene tilbake innen 14 dager; returadresse og detaljer finner du her:"},
	"fi": {"Peruutus vastaanotettu %s", "Hei %s,", "Olemme vastaanottaneet sopimuksen peruutuksesi %s. Tässä ilmoituksesi:", "Nimi", "Sähköposti", "Tilaus", "Viesti", "Vastaanotettu", "Palautamme rahat 14 päivän kuluessa samalla maksutavalla. Palauta tuotteet 14 päivän kuluessa; palautusosoite ja ohjeet löydät täältä:"},
	"ro": {"Am primit retragerea %s", "Bună, %s,", "Am primit retragerea ta din contract pe %s. Iată declarația ta:", "Nume", "E-mail", "Comanda", "Mesaj", "Primită pe", "Îți rambursăm banii în 14 zile, prin aceeași metodă de plată. Te rugăm să ne trimiți produsele înapoi în 14 zile; adresa de retur și detaliile sunt aici:"},
	"hu": {"Elállás megérkezett %s", "Szia %s!", "Az elállási nyilatkozatodat megkaptuk: %s. A nyilatkozatod:", "Név", "E-mail", "Rendelés", "Üzenet", "Beérkezett", "A vételárat 14 napon belül visszafizetjük ugyanazzal a fizetési móddal. Kérjük, 14 napon belül küldd vissza a termékeket; a visszaküldési cím és a részletek itt találhatók:"},
	"el": {"Λάβαμε την υπαναχώρησή σου %s", "Γεια σου %s,", "Λάβαμε την υπαναχώρησή σου από τη σύμβαση στις %s. Η δήλωσή σου:", "Όνομα", "Email", "Παραγγελία", "Μήνυμα", "Ελήφθη", "Θα σου επιστρέψουμε τα χρήματα μέσα σε 14 ημέρες, με τον ίδιο τρόπο πληρωμής. Στείλε μας πίσω τα προϊόντα μέσα σε 14 ημέρες· τη διεύθυνση επιστροφής και τις λεπτομέρειες θα βρεις εδώ:"},
}

// LegalText: legal part of the order confirmation email.
var LegalText = map[string]legalText{
	"en": {"Seller", "VAT", "Right of withdrawal: you can withdraw from this purchase within %d days of receiving the goods, without giving a reason.", "Withdraw from contract here", "Returns and refunds", "Terms of sale"},
	"fr": {"Vendeur", "TVA", "Droit de rétractation : vous pouvez vous rétracter de cet achat dans les %d jours suivant la réception des articles, sans avoir à vous justifier.", "Se rétracter du contrat ici", "Retours et remboursements", "Conditions générales de vente"},
	"nl": {"Verkoper", "Btw", "Herroepingsrecht: je kunt deze aankoop binnen %d dagen na ontvangst van de artikelen herroepen, zonder opgave van redenen.", "Overeenkomst hier herroepen", "Retouren en terugbetalingen", "Algemene verkoopsvoorwaarden"},
	"de": {"Verkäufer", "USt-IdNr.", "Widerrufsrecht: Sie können diesen Kauf innerhalb von %d Tagen nach Erhalt der Ware ohne Angabe von Gründen widerrufen.", "Vertrag hier widerrufen", "Widerruf und Rückgabe", "Allgemeine Geschäftsbedingungen"},
	"es": {"Vendedor", "NIF-IVA", "Derecho de desistimiento: puedes desistir de esta compra en un plazo de %d días desde que recibas los artículos, sin indicar el motivo.", "Desistir del contrato aquí", "Devoluciones y reembolsos", "Condiciones de venta"},
	"it": {"Venditore", "Partita IVA", "Diritto di recesso: puoi recedere da questo acquisto entro %d giorni dal ricevimento della merce, senza indicarne il motivo.", "Recedi dal contratto qui", "Resi e rimborsi", "Condizioni di vendita"},
	"pt": {"Vendedor", "NIF", "Direito de livre resolução: podes desistir desta compra no prazo de %d dias a contar da receção dos artigos, sem indicar o motivo.", "Resolver o contrato aqui", "Devoluções e reembolsos", "Condições de venda"},
	"pl": {"Sprzedawca", "NIP UE", "Prawo odstąpienia od umowy: możesz odstąpić od tego zakupu w ciągu %d dni od otrzymania towaru, bez podawania przyczyny.", "Odstąp od umowy tutaj", "Zwroty i reklamacje", "Regulamin sprzedaży"},
	"cs": {"Prodávající", "DIČ", "Právo odstoupit od smlouvy: od tohoto nákupu můžete odstoupit do %d dnů od převzetí zboží, bez udání důvodu.", "Odstoupit od smlouvy zde", "Vrácení zboží a peněz", "Obchodní podmínky"},
	"sv": {"Säljare", "Momsreg.nr", "Ångerrätt: du kan ångra köpet inom %d dagar från att du tagit emot varorna, utan att ange skäl.", "Ångra avtalet här", "Returer och återbetalningar", "Köpvillkor"},
	"da": {"Sælger", "CVR/moms-nr.", "Fortrydelsesret: du kan fortryde købet inden for %d dage efter at have modtaget varerne, uden at give en begrundelse.", "Fortryd aftalen her", "Returnering og refusion", "Salgsbetingelser"},
	"no": {"Selger", "MVA-nr.", "Angrerett: du kan angre kjøpet innen %d dager etter at du har mottatt varene, uten å oppgi grunn.", "Angre avtalen her", "Retur og refusjon", "Salgsbetingelser"},
	"fi": {"Myyjä", "ALV-tunniste", "Peruuttamisoikeus: voit peruuttaa tämän oston %d päivän kuluessa tuotteiden vastaanottamisesta ilman perusteluja.", "Peru sopimus tästä", "Palautukset ja hyvitykset", "Myyntiehdot"},
	"ro": {"Vânzător", "Cod TVA", "Dreptul de retragere: te poți retrage din această achiziție în %d zile de la primirea produselor, fără să motivezi decizia.", "Retrage-te din contract aici", "Retururi și rambursări", "Condiții de vânzare"},
	"hu": {"Eladó", "Közösségi adószám", "Elállási jog: a vásárlástól az áru kézhezvételétől számított %d napon belül indoklás nélkül elállhatsz.", "Elállás a szerződéstől itt", "Visszaküldés és visszatérítés", "Általános szerződési feltételek"},
	"el": {"Πωλητής", "ΑΦΜ", "Δικαίωμα υπαναχώρησης: μπορείς να υπαναχωρήσεις από αυτή την αγορά μέσα σε %d ημέρες από την παραλαβή των προϊόντων, χωρίς να αναφέρεις λόγο.", "Υπαναχώρηση από τη σύμβαση εδώ", "Επιστροφές και επιστροφή χρημάτων", "Όροι πώλησης"},
}

func init() {
	WithdrawText["nb"] = WithdrawText["no"]
	LegalText["nb"] = LegalText["no"]
}

func withdrawTextFor(lang string) withdrawText {
	if t, ok := WithdrawText[lang]; ok {
		return t
	}
	return WithdrawText["en"]
}

func legalTextFor(lang string) legalText {
	if t, ok := LegalText[lang]; ok {
		return t
	}
	return LegalText["en"]
}
