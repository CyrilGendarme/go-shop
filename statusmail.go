package shop

import (
	"fmt"
	"strings"

	shopmail "github.com/CyrilGendarme/go-shop/mail"
	"github.com/CyrilGendarme/go-shop/orders"
)

// statusText holds the strings of the follow-up emails (shipped, delivered…),
// the "my orders" link and the tracking/invoice labels. Keyed by language; a
// site adds one with shop.StatusText["xx"] = … before shop.New.
type statusText struct {
	ShippedSubject, ShippedIntro, TrackingNumber, TrackLink string
	DeliveredSubject, DeliveredIntro                        string
	CanceledSubject, CanceledIntro                          string
	OnHoldSubject, OnHoldIntro                              string
	ProcessingSubject, ProcessingIntro                      string
	RefundSubject, RefundIntro                              string
	Discount, FollowOrder, Invoice                          string
	LinkSubject, LinkIntro, LinkIgnore                      string
}

// StatusText is keyed by language; unknown languages use "en".
var StatusText = map[string]statusText{
	"en": {ShippedSubject: "Your order %s is on its way", ShippedIntro: "Good news: your order has been shipped.", TrackingNumber: "Tracking number", TrackLink: "Follow your parcel",
		DeliveredSubject: "Your order %s has been delivered", DeliveredIntro: "Your order has been delivered. We hope you like it!",
		CanceledSubject: "Your order %s has been canceled", CanceledIntro: "Your order has been canceled. If you already paid, you will be refunded.",
		OnHoldSubject: "Your order %s is on hold", OnHoldIntro: "Your order is on hold for the moment. We will get back to you shortly.",
		ProcessingSubject: "Your order %s is being prepared", ProcessingIntro: "We are preparing your order. You will get another email when it ships.",
		RefundSubject: "Refund for your order %s", RefundIntro: "We have refunded %s. Depending on your bank, it can take a few days to show on your account.",
		Discount: "Discount", FollowOrder: "Follow your order", Invoice: "Invoice",
		LinkSubject: "Your orders at %s", LinkIntro: "Here is your link to see your orders. It is valid for 24 hours:", LinkIgnore: "Didn't ask for it? You can ignore this email."},
	"fr": {ShippedSubject: "Votre commande %s est en route", ShippedIntro: "Bonne nouvelle : votre commande a été expédiée.", TrackingNumber: "Numéro de suivi", TrackLink: "Suivre votre colis",
		DeliveredSubject: "Votre commande %s a été livrée", DeliveredIntro: "Votre commande a été livrée. Nous espérons qu'elle vous plaira !",
		CanceledSubject: "Votre commande %s a été annulée", CanceledIntro: "Votre commande a été annulée. Si vous avez déjà payé, vous serez remboursé.",
		OnHoldSubject: "Votre commande %s est en attente", OnHoldIntro: "Votre commande est en attente pour le moment. Nous revenons vers vous très vite.",
		ProcessingSubject: "Votre commande %s est en préparation", ProcessingIntro: "Nous préparons votre commande. Vous recevrez un autre e-mail lors de l'expédition.",
		RefundSubject: "Remboursement de votre commande %s", RefundIntro: "Nous vous avons remboursé %s. Selon votre banque, il faut parfois quelques jours pour le voir sur votre compte.",
		Discount: "Réduction", FollowOrder: "Suivre votre commande", Invoice: "Facture",
		LinkSubject: "Vos commandes chez %s", LinkIntro: "Voici votre lien pour voir vos commandes. Il est valable 24 heures :", LinkIgnore: "Vous ne l'avez pas demandé ? Ignorez simplement cet e-mail."},
	"nl": {ShippedSubject: "Je bestelling %s is onderweg", ShippedIntro: "Goed nieuws: je bestelling is verzonden.", TrackingNumber: "Trackingnummer", TrackLink: "Volg je pakket",
		DeliveredSubject: "Je bestelling %s is geleverd", DeliveredIntro: "Je bestelling is geleverd. We hopen dat je er blij mee bent!",
		CanceledSubject: "Je bestelling %s is geannuleerd", CanceledIntro: "Je bestelling is geannuleerd. Heb je al betaald, dan krijg je je geld terug.",
		OnHoldSubject: "Je bestelling %s staat in de wacht", OnHoldIntro: "Je bestelling staat even in de wacht. We nemen snel contact met je op.",
		ProcessingSubject: "Je bestelling %s wordt klaargemaakt", ProcessingIntro: "We maken je bestelling klaar. Je krijgt nog een e-mail zodra ze verzonden is.",
		RefundSubject: "Terugbetaling van je bestelling %s", RefundIntro: "We hebben %s terugbetaald. Afhankelijk van je bank kan het een paar dagen duren voor je het op je rekening ziet.",
		Discount: "Korting", FollowOrder: "Volg je bestelling", Invoice: "Factuur",
		LinkSubject: "Je bestellingen bij %s", LinkIntro: "Hier is je link om je bestellingen te bekijken. Hij is 24 uur geldig:", LinkIgnore: "Niet aangevraagd? Dan kun je deze e-mail negeren."},
	"de": {ShippedSubject: "Ihre Bestellung %s ist unterwegs", ShippedIntro: "Gute Nachricht: Ihre Bestellung wurde versandt.", TrackingNumber: "Sendungsnummer", TrackLink: "Sendung verfolgen",
		DeliveredSubject: "Ihre Bestellung %s wurde zugestellt", DeliveredIntro: "Ihre Bestellung wurde zugestellt. Wir hoffen, sie gefällt Ihnen!",
		CanceledSubject: "Ihre Bestellung %s wurde storniert", CanceledIntro: "Ihre Bestellung wurde storniert. Falls Sie bereits bezahlt haben, erhalten Sie den Betrag zurück.",
		OnHoldSubject: "Ihre Bestellung %s ist zurückgestellt", OnHoldIntro: "Ihre Bestellung ist vorübergehend zurückgestellt. Wir melden uns in Kürze bei Ihnen.",
		ProcessingSubject: "Ihre Bestellung %s wird vorbereitet", ProcessingIntro: "Wir bereiten Ihre Bestellung vor. Sie erhalten eine weitere E-Mail, sobald sie versandt ist.",
		RefundSubject: "Erstattung für Ihre Bestellung %s", RefundIntro: "Wir haben Ihnen %s erstattet. Je nach Bank kann es einige Tage dauern, bis der Betrag auf Ihrem Konto erscheint.",
		Discount: "Rabatt", FollowOrder: "Bestellung verfolgen", Invoice: "Rechnung",
		LinkSubject: "Ihre Bestellungen bei %s", LinkIntro: "Hier ist Ihr Link zu Ihren Bestellungen. Er ist 24 Stunden gültig:", LinkIgnore: "Nicht angefordert? Dann können Sie diese E-Mail ignorieren."},
	"es": {ShippedSubject: "Tu pedido %s está en camino", ShippedIntro: "¡Buenas noticias! Tu pedido ha sido enviado.", TrackingNumber: "Número de seguimiento", TrackLink: "Seguir tu paquete",
		DeliveredSubject: "Tu pedido %s ha sido entregado", DeliveredIntro: "Tu pedido ha sido entregado. ¡Esperamos que te guste!",
		CanceledSubject: "Tu pedido %s ha sido cancelado", CanceledIntro: "Tu pedido ha sido cancelado. Si ya lo pagaste, te devolveremos el importe.",
		OnHoldSubject: "Tu pedido %s está en espera", OnHoldIntro: "Tu pedido está en espera de momento. Te escribiremos muy pronto.",
		ProcessingSubject: "Estamos preparando tu pedido %s", ProcessingIntro: "Estamos preparando tu pedido. Recibirás otro email cuando se envíe.",
		RefundSubject: "Reembolso de tu pedido %s", RefundIntro: "Te hemos reembolsado %s. Según tu banco, puede tardar unos días en aparecer en tu cuenta.",
		Discount: "Descuento", FollowOrder: "Seguir tu pedido", Invoice: "Factura",
		LinkSubject: "Tus pedidos en %s", LinkIntro: "Aquí tienes tu enlace para ver tus pedidos. Es válido durante 24 horas:", LinkIgnore: "¿No lo has pedido tú? Puedes ignorar este email."},
	"ca": {ShippedSubject: "La teva comanda %s és en camí", ShippedIntro: "Bones notícies: la teva comanda s'ha enviat.", TrackingNumber: "Número de seguiment", TrackLink: "Segueix el teu paquet",
		DeliveredSubject: "La teva comanda %s s'ha lliurat", DeliveredIntro: "La teva comanda s'ha lliurat. Esperem que t'agradi!",
		CanceledSubject: "La teva comanda %s s'ha cancel·lat", CanceledIntro: "La teva comanda s'ha cancel·lat. Si ja l'havies pagat, et retornarem l'import.",
		OnHoldSubject: "La teva comanda %s està en espera", OnHoldIntro: "La teva comanda està en espera de moment. T'escriurem ben aviat.",
		ProcessingSubject: "Estem preparant la teva comanda %s", ProcessingIntro: "Estem preparant la teva comanda. Rebràs un altre correu quan s'enviï.",
		RefundSubject: "Reemborsament de la teva comanda %s", RefundIntro: "T'hem reemborsat %s. Segons el teu banc, pot trigar uns dies a aparèixer al compte.",
		Discount: "Descompte", FollowOrder: "Segueix la teva comanda", Invoice: "Factura",
		LinkSubject: "Les teves comandes a %s", LinkIntro: "Aquí tens l'enllaç per veure les teves comandes. És vàlid durant 24 hores:", LinkIgnore: "No l'has demanat tu? Pots ignorar aquest correu."},
	"it": {ShippedSubject: "Il tuo ordine %s è in viaggio", ShippedIntro: "Buone notizie: il tuo ordine è stato spedito.", TrackingNumber: "Numero di tracciamento", TrackLink: "Segui il tuo pacco",
		DeliveredSubject: "Il tuo ordine %s è stato consegnato", DeliveredIntro: "Il tuo ordine è stato consegnato. Speriamo che ti piaccia!",
		CanceledSubject: "Il tuo ordine %s è stato annullato", CanceledIntro: "Il tuo ordine è stato annullato. Se hai già pagato, verrai rimborsato.",
		OnHoldSubject: "Il tuo ordine %s è in sospeso", OnHoldIntro: "Il tuo ordine è in sospeso per il momento. Ti ricontatteremo a breve.",
		ProcessingSubject: "Stiamo preparando il tuo ordine %s", ProcessingIntro: "Stiamo preparando il tuo ordine. Riceverai un'altra email alla spedizione.",
		RefundSubject: "Rimborso del tuo ordine %s", RefundIntro: "Ti abbiamo rimborsato %s. A seconda della banca, possono servire alcuni giorni prima di vederlo sul conto.",
		Discount: "Sconto", FollowOrder: "Segui il tuo ordine", Invoice: "Fattura",
		LinkSubject: "I tuoi ordini su %s", LinkIntro: "Ecco il link per vedere i tuoi ordini. È valido per 24 ore:", LinkIgnore: "Non l'hai richiesto? Puoi ignorare questa email."},
	"pt": {ShippedSubject: "A tua encomenda %s está a caminho", ShippedIntro: "Boas notícias: a tua encomenda foi enviada.", TrackingNumber: "Número de seguimento", TrackLink: "Seguir a encomenda",
		DeliveredSubject: "A tua encomenda %s foi entregue", DeliveredIntro: "A tua encomenda foi entregue. Esperamos que gostes!",
		CanceledSubject: "A tua encomenda %s foi cancelada", CanceledIntro: "A tua encomenda foi cancelada. Se já pagaste, vais ser reembolsado.",
		OnHoldSubject: "A tua encomenda %s está em espera", OnHoldIntro: "A tua encomenda está em espera de momento. Entramos em contacto em breve.",
		ProcessingSubject: "Estamos a preparar a tua encomenda %s", ProcessingIntro: "Estamos a preparar a tua encomenda. Vais receber outro email quando for enviada.",
		RefundSubject: "Reembolso da tua encomenda %s", RefundIntro: "Reembolsámos %s. Consoante o teu banco, pode demorar alguns dias a aparecer na conta.",
		Discount: "Desconto", FollowOrder: "Seguir a encomenda", Invoice: "Fatura",
		LinkSubject: "As tuas encomendas na %s", LinkIntro: "Aqui está o teu link para veres as tuas encomendas. É válido durante 24 horas:", LinkIgnore: "Não pediste? Podes ignorar este email."},
	"pl": {ShippedSubject: "Twoje zamówienie %s jest w drodze", ShippedIntro: "Dobra wiadomość: Twoje zamówienie zostało wysłane.", TrackingNumber: "Numer przesyłki", TrackLink: "Śledź paczkę",
		DeliveredSubject: "Twoje zamówienie %s zostało dostarczone", DeliveredIntro: "Twoje zamówienie zostało dostarczone. Mamy nadzieję, że Ci się spodoba!",
		CanceledSubject: "Twoje zamówienie %s zostało anulowane", CanceledIntro: "Twoje zamówienie zostało anulowane. Jeśli już zapłaciłeś, zwrócimy pieniądze.",
		OnHoldSubject: "Twoje zamówienie %s jest wstrzymane", OnHoldIntro: "Twoje zamówienie jest chwilowo wstrzymane. Wkrótce się odezwiemy.",
		ProcessingSubject: "Przygotowujemy Twoje zamówienie %s", ProcessingIntro: "Przygotowujemy Twoje zamówienie. Dostaniesz kolejnego e-maila, gdy zostanie wysłane.",
		RefundSubject: "Zwrot za zamówienie %s", RefundIntro: "Zwróciliśmy %s. W zależności od banku pieniądze mogą pojawić się na koncie po kilku dniach.",
		Discount: "Rabat", FollowOrder: "Śledź zamówienie", Invoice: "Faktura",
		LinkSubject: "Twoje zamówienia w %s", LinkIntro: "Oto link do Twoich zamówień. Jest ważny przez 24 godziny:", LinkIgnore: "To nie Ty? Po prostu zignoruj tego e-maila."},
	"cs": {ShippedSubject: "Vaše objednávka %s je na cestě", ShippedIntro: "Dobrá zpráva: vaše objednávka byla odeslána.", TrackingNumber: "Číslo zásilky", TrackLink: "Sledovat zásilku",
		DeliveredSubject: "Vaše objednávka %s byla doručena", DeliveredIntro: "Vaše objednávka byla doručena. Doufáme, že se vám bude líbit!",
		CanceledSubject: "Vaše objednávka %s byla zrušena", CanceledIntro: "Vaše objednávka byla zrušena. Pokud jste již zaplatili, peníze vám vrátíme.",
		OnHoldSubject: "Vaše objednávka %s je pozastavena", OnHoldIntro: "Vaše objednávka je zatím pozastavena. Brzy se vám ozveme.",
		ProcessingSubject: "Připravujeme vaši objednávku %s", ProcessingIntro: "Připravujeme vaši objednávku. Po odeslání dostanete další e-mail.",
		RefundSubject: "Vrácení peněz za objednávku %s", RefundIntro: "Vrátili jsme vám %s. Podle vaší banky může trvat několik dní, než se částka objeví na účtu.",
		Discount: "Sleva", FollowOrder: "Sledovat objednávku", Invoice: "Faktura",
		LinkSubject: "Vaše objednávky v %s", LinkIntro: "Zde je odkaz na vaše objednávky. Platí 24 hodin:", LinkIgnore: "Nežádali jste o něj? Tento e-mail můžete ignorovat."},
	"sv": {ShippedSubject: "Din beställning %s är på väg", ShippedIntro: "Goda nyheter: din beställning har skickats.", TrackingNumber: "Spårningsnummer", TrackLink: "Följ ditt paket",
		DeliveredSubject: "Din beställning %s har levererats", DeliveredIntro: "Din beställning har levererats. Vi hoppas att du gillar den!",
		CanceledSubject: "Din beställning %s har avbrutits", CanceledIntro: "Din beställning har avbrutits. Om du redan har betalat får du pengarna tillbaka.",
		OnHoldSubject: "Din beställning %s är pausad", OnHoldIntro: "Din beställning är pausad just nu. Vi hör av oss snart.",
		ProcessingSubject: "Vi förbereder din beställning %s", ProcessingIntro: "Vi förbereder din beställning. Du får ett nytt mejl när den skickas.",
		RefundSubject: "Återbetalning för din beställning %s", RefundIntro: "Vi har betalat tillbaka %s. Beroende på din bank kan det ta några dagar innan det syns på kontot.",
		Discount: "Rabatt", FollowOrder: "Följ din beställning", Invoice: "Faktura",
		LinkSubject: "Dina beställningar hos %s", LinkIntro: "Här är din länk till dina beställningar. Den gäller i 24 timmar:", LinkIgnore: "Inte du? Då kan du strunta i det här mejlet."},
	"da": {ShippedSubject: "Din bestilling %s er på vej", ShippedIntro: "Gode nyheder: din bestilling er sendt.", TrackingNumber: "Trackingnummer", TrackLink: "Følg din pakke",
		DeliveredSubject: "Din bestilling %s er leveret", DeliveredIntro: "Din bestilling er leveret. Vi håber, du bliver glad for den!",
		CanceledSubject: "Din bestilling %s er annulleret", CanceledIntro: "Din bestilling er annulleret. Har du allerede betalt, får du pengene tilbage.",
		OnHoldSubject: "Din bestilling %s er sat i bero", OnHoldIntro: "Din bestilling er sat i bero lige nu. Vi vender tilbage snarest.",
		ProcessingSubject: "Vi gør din bestilling %s klar", ProcessingIntro: "Vi gør din bestilling klar. Du får en ny mail, når den er sendt.",
		RefundSubject: "Refusion for din bestilling %s", RefundIntro: "Vi har refunderet %s. Afhængigt af din bank kan der gå nogle dage, før det står på din konto.",
		Discount: "Rabat", FollowOrder: "Følg din bestilling", Invoice: "Faktura",
		LinkSubject: "Dine bestillinger hos %s", LinkIntro: "Her er dit link til dine bestillinger. Det gælder i 24 timer:", LinkIgnore: "Har du ikke bedt om det? Så kan du se bort fra denne mail."},
	"no": {ShippedSubject: "Bestillingen din %s er på vei", ShippedIntro: "Gode nyheter: bestillingen din er sendt.", TrackingNumber: "Sporingsnummer", TrackLink: "Følg pakken din",
		DeliveredSubject: "Bestillingen din %s er levert", DeliveredIntro: "Bestillingen din er levert. Vi håper du liker den!",
		CanceledSubject: "Bestillingen din %s er kansellert", CanceledIntro: "Bestillingen din er kansellert. Har du allerede betalt, får du pengene tilbake.",
		OnHoldSubject: "Bestillingen din %s er satt på vent", OnHoldIntro: "Bestillingen din er satt på vent foreløpig. Vi tar kontakt snart.",
		ProcessingSubject: "Vi gjør klar bestillingen din %s", ProcessingIntro: "Vi gjør klar bestillingen din. Du får en ny e-post når den er sendt.",
		RefundSubject: "Refusjon for bestillingen din %s", RefundIntro: "Vi har refundert %s. Avhengig av banken din kan det ta noen dager før det vises på kontoen.",
		Discount: "Rabatt", FollowOrder: "Følg bestillingen din", Invoice: "Faktura",
		LinkSubject: "Bestillingene dine hos %s", LinkIntro: "Her er lenken til bestillingene dine. Den gjelder i 24 timer:", LinkIgnore: "Har du ikke bedt om den? Da kan du se bort fra denne e-posten."},
	"fi": {ShippedSubject: "Tilauksesi %s on matkalla", ShippedIntro: "Hyviä uutisia: tilauksesi on lähetetty.", TrackingNumber: "Seurantanumero", TrackLink: "Seuraa pakettia",
		DeliveredSubject: "Tilauksesi %s on toimitettu", DeliveredIntro: "Tilauksesi on toimitettu. Toivottavasti pidät siitä!",
		CanceledSubject: "Tilauksesi %s on peruttu", CanceledIntro: "Tilauksesi on peruttu. Jos olet jo maksanut, saat rahat takaisin.",
		OnHoldSubject: "Tilauksesi %s on odotustilassa", OnHoldIntro: "Tilauksesi on toistaiseksi odotustilassa. Otamme sinuun pian yhteyttä.",
		ProcessingSubject: "Valmistelemme tilaustasi %s", ProcessingIntro: "Valmistelemme tilaustasi. Saat uuden sähköpostin, kun se lähtee.",
		RefundSubject: "Hyvitys tilauksestasi %s", RefundIntro: "Olemme hyvittäneet %s. Pankistasi riippuen summa voi näkyä tilillä vasta muutaman päivän kuluttua.",
		Discount: "Alennus", FollowOrder: "Seuraa tilausta", Invoice: "Lasku",
		LinkSubject: "Tilauksesi kaupassa %s", LinkIntro: "Tässä on linkki tilauksiisi. Se on voimassa 24 tuntia:", LinkIgnore: "Etkö pyytänyt tätä? Voit jättää viestin huomiotta."},
	"ro": {ShippedSubject: "Comanda ta %s este pe drum", ShippedIntro: "Vești bune: comanda ta a fost expediată.", TrackingNumber: "Număr de urmărire", TrackLink: "Urmărește coletul",
		DeliveredSubject: "Comanda ta %s a fost livrată", DeliveredIntro: "Comanda ta a fost livrată. Sperăm să-ți placă!",
		CanceledSubject: "Comanda ta %s a fost anulată", CanceledIntro: "Comanda ta a fost anulată. Dacă ai plătit deja, îți vom returna banii.",
		OnHoldSubject: "Comanda ta %s este în așteptare", OnHoldIntro: "Comanda ta este momentan în așteptare. Revenim la tine în curând.",
		ProcessingSubject: "Pregătim comanda ta %s", ProcessingIntro: "Pregătim comanda ta. Vei primi un alt e-mail când este expediată.",
		RefundSubject: "Rambursare pentru comanda ta %s", RefundIntro: "Ți-am rambursat %s. În funcție de bancă, poate dura câteva zile până apare în cont.",
		Discount: "Reducere", FollowOrder: "Urmărește comanda", Invoice: "Factură",
		LinkSubject: "Comenzile tale la %s", LinkIntro: "Iată linkul către comenzile tale. Este valabil 24 de ore:", LinkIgnore: "Nu l-ai cerut? Poți ignora acest e-mail."},
	"hu": {ShippedSubject: "A(z) %s rendelésed úton van", ShippedIntro: "Jó hír: a rendelésedet feladtuk.", TrackingNumber: "Követési szám", TrackLink: "Csomag követése",
		DeliveredSubject: "A(z) %s rendelésedet kézbesítették", DeliveredIntro: "A rendelésedet kézbesítették. Reméljük, tetszeni fog!",
		CanceledSubject: "A(z) %s rendelésedet töröltük", CanceledIntro: "A rendelésedet töröltük. Ha már fizettél, visszautaljuk az összeget.",
		OnHoldSubject: "A(z) %s rendelésed függőben van", OnHoldIntro: "A rendelésed egyelőre függőben van. Hamarosan jelentkezünk.",
		ProcessingSubject: "Készítjük a(z) %s rendelésedet", ProcessingIntro: "Készítjük a rendelésedet. Újabb e-mailt kapsz, amikor feladtuk.",
		RefundSubject: "Visszatérítés a(z) %s rendelésedhez", RefundIntro: "Visszatérítettünk %s összeget. A bankodtól függően néhány napba telhet, mire megjelenik a számládon.",
		Discount: "Kedvezmény", FollowOrder: "Rendelés követése", Invoice: "Számla",
		LinkSubject: "Rendeléseid itt: %s", LinkIntro: "Itt a linked a rendeléseidhez. 24 óráig érvényes:", LinkIgnore: "Nem te kérted? Nyugodtan hagyd figyelmen kívül ezt az e-mailt."},
	"el": {ShippedSubject: "Η παραγγελία σου %s είναι καθ' οδόν", ShippedIntro: "Καλά νέα: η παραγγελία σου απεστάλη.", TrackingNumber: "Αριθμός αποστολής", TrackLink: "Παρακολούθησε το δέμα σου",
		DeliveredSubject: "Η παραγγελία σου %s παραδόθηκε", DeliveredIntro: "Η παραγγελία σου παραδόθηκε. Ελπίζουμε να σου αρέσει!",
		CanceledSubject: "Η παραγγελία σου %s ακυρώθηκε", CanceledIntro: "Η παραγγελία σου ακυρώθηκε. Αν έχεις ήδη πληρώσει, θα λάβεις επιστροφή χρημάτων.",
		OnHoldSubject: "Η παραγγελία σου %s είναι σε αναμονή", OnHoldIntro: "Η παραγγελία σου είναι προς το παρόν σε αναμονή. Θα επικοινωνήσουμε μαζί σου σύντομα.",
		ProcessingSubject: "Ετοιμάζουμε την παραγγελία σου %s", ProcessingIntro: "Ετοιμάζουμε την παραγγελία σου. Θα λάβεις νέο email όταν αποσταλεί.",
		RefundSubject: "Επιστροφή χρημάτων για την παραγγελία σου %s", RefundIntro: "Σου επιστρέψαμε %s. Ανάλογα με την τράπεζά σου, μπορεί να χρειαστούν λίγες μέρες για να εμφανιστεί στον λογαριασμό.",
		Discount: "Έκπτωση", FollowOrder: "Παρακολούθησε την παραγγελία", Invoice: "Τιμολόγιο",
		LinkSubject: "Οι παραγγελίες σου στο %s", LinkIntro: "Ορίστε ο σύνδεσμος για τις παραγγελίες σου. Ισχύει για 24 ώρες:", LinkIgnore: "Δεν το ζήτησες; Αγνόησε αυτό το email."},
}

func init() { StatusText["nb"] = StatusText["no"] }

func statusTextFor(lang string) statusText {
	if t, ok := StatusText[lang]; ok {
		return t
	}
	return StatusText["en"]
}

type mailKind int

const (
	mailShipped mailKind = iota
	mailDelivered
	mailCanceled
	mailOnHold
	mailProcessing
)

// trackURL is the customer's tracking page for o (with its secret token).
func (s *Shop) trackURL(o *orders.Order) string {
	u := s.Catalog.File(o.Lang).Pages["track"]
	if u == "" {
		return ""
	}
	return u + "?reference=" + o.Reference + "&token=" + o.Token
}

// sendStatusMail emails the customer about a status change.
func (s *Shop) sendStatusMail(o *orders.Order, kind mailKind, sh *orders.Shipment) {
	if s.mailer == nil || o == nil || o.Meta["quiet"] == "1" {
		return
	}
	t := statusTextFor(o.Lang)
	mt, ok := MailText[o.Lang]
	if !ok {
		mt = MailText["en"]
	}
	var subject, intro string
	switch kind {
	case mailShipped:
		subject, intro = t.ShippedSubject, t.ShippedIntro
	case mailDelivered:
		subject, intro = t.DeliveredSubject, t.DeliveredIntro
	case mailCanceled:
		subject, intro = t.CanceledSubject, t.CanceledIntro
	case mailOnHold:
		subject, intro = t.OnHoldSubject, t.OnHoldIntro
	case mailProcessing:
		subject, intro = t.ProcessingSubject, t.ProcessingIntro
	}
	var b strings.Builder
	fmt.Fprintf(&b, mt.Hello+"\n\n%s\n\n", o.Shipping.FirstName, intro)
	if sh != nil && sh.TrackingNumber != "" {
		fmt.Fprintf(&b, "%s: %s %s\n", t.TrackingNumber, sh.Carrier, sh.TrackingNumber)
		if sh.TrackingURL != "" {
			fmt.Fprintf(&b, "%s: %s\n", t.TrackLink, sh.TrackingURL)
		}
		b.WriteString("\n")
	}
	if u := s.trackURL(o); u != "" {
		fmt.Fprintf(&b, "%s: %s\n\n", t.FollowOrder, u)
	}
	b.WriteString(orderSummary(mt, o))
	s.customerMail(o, fmt.Sprintf(subject, o.Reference), b.String())
}

func (s *Shop) sendRefundMail(o *orders.Order, amount int64) {
	if s.mailer == nil || o.Meta["quiet"] == "1" {
		return
	}
	t := statusTextFor(o.Lang)
	mt, ok := MailText[o.Lang]
	if !ok {
		mt = MailText["en"]
	}
	body := fmt.Sprintf(mt.Hello, o.Shipping.FirstName) + "\n\n" + fmt.Sprintf(t.RefundIntro, money(amount, o.Currency)) + "\n\n" + orderSummary(mt, o)
	s.customerMail(o, fmt.Sprintf(t.RefundSubject, o.Reference), body)
}

func (s *Shop) customerMail(o *orders.Order, subject, body string) {
	mt, ok := MailText[o.Lang]
	if !ok {
		mt = MailText["en"]
	}
	info := s.Catalog.Info()
	replyTo := s.cfg.OrdersTo
	if replyTo == "" {
		replyTo = info.Email
	}
	body += "\n" + mt.Questions + "\n\n" + mt.Thanks + "\n" + s.cfg.Name + "\n" + info.URL + "\n"
	if err := s.mailer.Send(shopmail.Message{To: []string{o.Email}, ReplyTo: replyTo, Subject: subject + " — " + s.cfg.Name, Body: body}); err != nil {
		s.log.Printf("shop: mail %s: %v", o.Reference, err)
	}
}

// adminMail emails the shop owner.
func (s *Shop) adminMail(subject, body string) {
	if s.mailer == nil {
		return
	}
	to := s.cfg.OrdersTo
	if to == "" {
		to = s.Catalog.Info().Email
	}
	if to == "" {
		s.log.Printf("shop: %s: %s", subject, body)
		return
	}
	if err := s.mailer.Send(shopmail.Message{To: []string{to}, Subject: "[" + s.cfg.Name + "] " + subject, Body: body}); err != nil {
		s.log.Printf("shop: admin mail: %v", err)
	}
}
