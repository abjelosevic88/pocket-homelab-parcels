package track

import (
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// AliExpress has no way for a buyer's own program to read their orders, so
// Parcels reads the pages the person already sees: the "My orders" list, an
// order's page or its tracking page. The text comes from the bookmarklet
// (one block per order card, cut out of the page in the browser) or from a
// whole page someone copied and pasted. Nothing here depends on how the
// page is built, only on what it says, in the languages AliExpress speaks
// most.

// AliOrder is one AliExpress order read from a page.
type AliOrder struct {
	Order     string `json:"order_number"`
	Title     string `json:"title"`
	Store     string `json:"store"`
	OrderedOn string `json:"ordered_on"` // YYYY-MM-DD
	Price     *int64 `json:"price"`      // in cents
	Currency  string `json:"currency"`
	State     string `json:"state"`  // what AliExpress says, "Awaiting delivery"
	Status    string `json:"status"` // ours; "" = not paid or not shipped yet
	Closed    bool   `json:"closed"` // cancelled, closed, not paid: nothing will come
	Number    string `json:"tracking_number"`
	Carrier   string `json:"carrier"`
}

// aliOrderLabel introduces an order number on AliExpress pages and emails.
var aliOrderLabel = regexp.MustCompile(`(?i)(?:order\s*(?:id|no\.?|number|#)|ref(?:erence)?\.?\s*(?:number|no\.?|#)|bestell(?:nummer|-?nr\.?|ungs?-?(?:id|nr\.?|nummer))|n(?:°|º|o\.?|uméro)\s*(?:de\s+)?commande|commande\s*(?:n°|nº|no\.?|#)?|id\s+de\s+(?:la\s+)?commande|n(?:ú|u)mero\s+(?:de|do)\s+pedido|(?:id|n\.?º?)\s+(?:del\s+|do\s+)?pedido|pedido\s*(?:n\.?º|nº|#)?|numero\s+(?:d[ie]l?l?['’]?\s*)?ordine|id\s+ordine|ordine\s*(?:n\.?|#)?|bestelnummer|bestel-?id|numer\s+zamówienia|nr\.?\s+zamówienia|номер\s+заказа|заказ\s*№?|sipariş\s+(?:no|numarası)|broj\s+narudžb[ea]|broj\s+narudzb[ea]|主订单号|订单号)\s*[:：#№]?\s*(\d{12,20})`)

// digitRun is a run of digits. An AliExpress order number is a run of 15
// to 19 of them; not \b, since on the page the number is often glued to the
// button after it ("8190123456789012Copy").
var digitRun = regexp.MustCompile(`\d+`)

var onlyDigits = regexp.MustCompile(`^\d+$`)

// AliBareIDs are the order-number-like numbers in s, each once.
func AliBareIDs(s string) []string {
	var out []string
	for _, r := range digitRun.FindAllString(s, -1) {
		if len(r) >= 15 && len(r) <= 19 {
			out = append(out, r)
		}
	}
	return uniqueStrings(out)
}

// aliURLID finds the order in an AliExpress link (orderId=…, tradeOrderId=…).
var aliURLID = regexp.MustCompile(`(?i)(?:trade)?order_?ids?=(\d{12,20})|tradeid=(\d{12,20})`)

// aliStates maps what AliExpress says an order is to ours. Earlier rows
// win, so "awaiting delivery" is read before "delivery".
var aliStates = []struct {
	words  []string
	status string
	closed bool
}{
	{[]string{"awaiting payment", "to pay", "unpaid", "payment pending", "en attente de paiement", "à payer", "warten auf zahlung", "zahlung ausstehend", "pendiente de pago", "esperando pago", "in attesa di pagamento", "aguardando pagamento", "wacht op betaling", "oczekuje na płatność", "ожидает оплаты", "čeka uplatu"}, "", true},
	{[]string{"closed", "cancelled", "canceled", "order closed", "order cancelled", "fermée", "fermé", "annulée", "annulé", "commande fermée", "commande annulée", "geschlossen", "storniert", "abgebrochen", "cerrado", "cancelado", "chiuso", "annullato", "fechado", "gesloten", "geannuleerd", "zamknięte", "anulowane", "закрыт", "отменён", "отменен", "zatvoreno", "otkazano"}, "", true},
	{[]string{"awaiting delivery", "to receive", "à recevoir", "en attente de la livraison", "en transit", "commande expédiée", "shipped", "in transit", "awaiting receipt", "en attente de livraison", "en attente de réception", "expédié", "expédiée", "en cours de livraison", "warten auf lieferung", "versendet", "versandt", "unterwegs", "esperando entrega", "pendiente de recibir", "enviado", "en camino", "in attesa di consegna", "spedito", "aguardando entrega", "a caminho", "verzonden", "wacht op levering", "wysłane", "oczekuje na dostawę", "отправлен", "ожидает получения", "poslano", "čeka isporuku"}, StatusInTransit, false},
	{[]string{"awaiting shipment", "to ship", "processing", "en traitement", "en préparation", "à envoyer", "en attente d'envoi", "en attente d’envoi", "awaiting dispatch", "not shipped", "en attente d'expédition", "en attente d’expédition", "à expédier", "en cours de traitement", "warten auf versand", "versand ausstehend", "in bearbeitung", "pendiente de envío", "esperando envío", "in attesa di spedizione", "in elaborazione", "aguardando envio", "wacht op verzending", "oczekuje na wysyłkę", "ожидает отправки", "čeka slanje"}, StatusPending, false},
	{[]string{"completed", "finished", "delivered", "order completed", "order finished", "terminée", "terminé", "complétée", "complété", "commande terminée", "commande complétée", "commande livrée", "livraison effectuée", "reçue", "reçu", "finalisée", "livré", "livrée", "abgeschlossen", "zugestellt", "erledigt", "completado", "finalizado", "entregado", "completato", "consegnato", "concluído", "entregue", "voltooid", "bezorgd", "zakończone", "dostarczone", "завершен", "доставлен", "završeno", "isporučeno"}, StatusDelivered, false},
}

// aliNoise are the buttons and labels on an order card that are never the
// thing ordered.
var aliNoise = regexp.MustCompile(`(?i)^(?:copy|copier|kopieren|copiar|copia|kopiëren|kopiuj|копировать|kopiraj|order details?|view details|détails de la commande|bestelldetails|detalles del pedido|dettagli dell['’]ordine|detalhes do pedido|track(?: order)?|suivre(?: la commande)?|sendung verfolgen|seguir(?: pedido)?|traccia(?: ordine)?|rastrear(?: pedido)?|confirm (?:received|receipt)|edit address|change address|track status|details|détails|details? >|confirmer la réception|erhalt bestätigen|confirmar recepción|conferma ricezione|add to cart|ajouter au panier|in den warenkorb|buy (?:this )?again|acheter à nouveau|erneut kaufen|volver a comprar|riacquista|comprar novamente|delete|supprimer|löschen|eliminar|elimina|more|plus|mehr|más|altro|mais|contact (?:seller|store)|contacter le vendeur|verkäufer kontaktieren|leave (?:feedback|a review)|laisser un avis|bewertung abgeben|dejar comentario|return/refund|returns?(?: & refunds?)?|refund|remboursement|rückerstattung|reembolso|rimborso|pay now|payer maintenant|jetzt bezahlen|pagar ahora|paga ora|cancel order|annuler la commande|bestellung stornieren|cancelar pedido|annulla ordine|view orders?|orders?|mes commandes|meine bestellungen|mis pedidos|i miei ordini|meus pedidos|all|tout|alle|todo|tutti|todos|x\s*\d+|\d+\s*x|qty:?\s*\d+|quantity:?\s*\d+|choice|plus|aliexpress)$`)

var aliDateLabel = regexp.MustCompile(`(?i)(?:^(?:date|datum|fecha|data|дата)\s*[:：]|order(?:ed)?\s*(?:date|time|on|placed)|placed\s+on|date\s+(?:de\s+(?:la\s+)?)?commande|commandé\s+le|commande\s+passée\s+le|bestelldatum|bestellt\s+am|fecha\s+(?:del\s+)?pedido|data\s+(?:dell['’]\s*)?ordine|data\s+do\s+pedido|besteldatum|data\s+zamówienia|дата\s+заказа|datum\s+narudžbe)\s*[:：]?\s*(.+)`)

var aliStoreLabel = regexp.MustCompile(`(?i)^(?:store|seller|shop|boutique|vendeur|geschäft|shop name|store name|tienda|vendedor|negozio|venditore|loja|winkel|sklep|магазин|prodavač|trgovina)\s*[:：]\s*(.+)$`)

// aliChoice is AliExpress's "Choice" badge in front of a store's name.
var aliChoice = regexp.MustCompile(`(?i)^\W*choice\s*[|·•]\s*`)

var aliStoreWord = regexp.MustCompile(`(?i)\b(?:store|shop|official|boutique|flagship|factory|mall|outlet|trading|co\.?,?\s*ltd|tienda|negozio|loja|geschäft|магазин)\b`)

var aliTotalLabel = regexp.MustCompile(`(?i)^(?:order\s+)?(?:total|totale|gesamt(?:summe|betrag)?|montant(?:\s+total)?|importe\s+total|total\s+del\s+pedido|valor\s+total|totaal|razem|suma|итого|ukupno)\b`)

// moneyRe finds an amount with its currency on either side.
var moneyRe = regexp.MustCompile(`(?i)(US\s?\$|USD|CA\s?\$|C\$|CAD|AU\s?\$|A\$|AUD|NZ\s?\$|NZD|MX\s?\$|MXN|R\$|BRL|€|EUR|£|GBP|CHF|zł|PLN|₽|руб\.?|RUB|KM|BAM|RSD|din\.?|kn|HRK|Kč|CZK|Ft|HUF|lei|RON|kr|SEK|NOK|DKK|₺|TL|TRY|₴|UAH|¥|JPY|CNY|₩|KRW|₪|ILS|\$)?\s?(\d{1,3}(?:[ .,\x{00a0}\x{202f}]\d{3})+(?:[.,]\d{1,2})?|\d+(?:[.,]\d{1,2})?)\s?(US\s?\$|USD|CA\s?\$|CAD|AUD|NZD|MXN|BRL|€|EUR|£|GBP|CHF|zł|PLN|₽|руб\.?|RUB|KM|BAM|RSD|din\.?|kn|HRK|Kč|CZK|Ft|HUF|lei|RON|kr|SEK|NOK|DKK|₺|TL|TRY|₴|UAH|JPY|CNY|₩|KRW|₪|ILS|\$)?`)

var currencyCodes = map[string]string{
	"us$": "USD", "usd": "USD", "$": "USD", "ca$": "CAD", "c$": "CAD", "cad": "CAD", "au$": "AUD", "a$": "AUD", "aud": "AUD", "nz$": "NZD", "nzd": "NZD",
	"mx$": "MXN", "mxn": "MXN", "r$": "BRL", "brl": "BRL", "€": "EUR", "eur": "EUR", "£": "GBP", "gbp": "GBP", "chf": "CHF", "zł": "PLN", "pln": "PLN",
	"₽": "RUB", "руб": "RUB", "руб.": "RUB", "rub": "RUB", "km": "BAM", "bam": "BAM", "rsd": "RSD", "din": "RSD", "din.": "RSD", "kn": "HRK", "hrk": "HRK",
	"kč": "CZK", "czk": "CZK", "ft": "HUF", "huf": "HUF", "lei": "RON", "ron": "RON", "sek": "SEK", "nok": "NOK", "dkk": "DKK", "₺": "TRY", "tl": "TRY", "try": "TRY",
	"₴": "UAH", "uah": "UAH", "¥": "CNY", "cny": "CNY", "jpy": "JPY", "₩": "KRW", "krw": "KRW", "₪": "ILS", "ils": "ILS",
}

// ReadAliExpress reads the orders on an AliExpress page. cards are the
// order cards the bookmarklet cut out of the page (one order each); without
// them the page's text is cut at each order number. pageURL names the order
// on an order's own page or tracking page.
func ReadAliExpress(text, pageURL string, cards []string) []AliOrder {
	urlOrder := ""
	if m := aliURLID.FindStringSubmatch(pageURL); m != nil {
		urlOrder = firstNonEmpty(m[1], m[2])
	}
	out := readAliCards(cards, urlOrder)
	// the cards the bookmarklet cut out held no order: read the whole page
	if len(out) == 0 && strings.TrimSpace(text) != "" {
		out = readAliCards(aliCards(text), urlOrder)
	}
	// an order's own page that shows no order number: the link names it
	if len(out) == 0 && urlOrder != "" {
		o := readAliCard(text)
		o.Order = urlOrder
		out = append(out, o)
	}
	return out
}

func readAliCards(cards []string, urlOrder string) []AliOrder {
	var out []AliOrder
	seen := map[string]int{}
	for _, c := range cards {
		o := readAliCard(c)
		if o.Order == "" && len(cards) == 1 {
			o.Order = urlOrder
		}
		if o.Order == "" && o.Number == "" {
			continue
		}
		key := firstNonEmpty(o.Order, "#"+o.Number)
		if i, ok := seen[key]; ok {
			out[i] = mergeAli(out[i], o)
			continue
		}
		seen[key] = len(out)
		out = append(out, o)
	}
	return out
}

// aliCards cuts a page's text into one block per order: from a little
// before each order number (the order's state and date come first on the
// orders page) to the next one.
func aliCards(text string) []string {
	lines := splitLines(text)
	var starts []int
	idAt := map[int]bool{}
	for i, l := range lines {
		if aliOrderLabel.MatchString(l) || i > 0 && aliOrderLabel.MatchString(lines[i-1]+" "+l) && !aliOrderLabel.MatchString(lines[i-1]) {
			idAt[i] = true
		}
	}
	// no "Order ID" anywhere (a language we don't know, or the label is an
	// icon): cut at each line that holds one order-like number
	if len(idAt) == 0 {
		for i, l := range lines {
			if len(AliBareIDs(l)) == 1 && len(l) < 120 {
				idAt[i] = true
			}
		}
	}
	for i := range lines {
		if !idAt[i] {
			continue
		}
		start := i
		// the state, the date, "Order details" above the number belong to it
		for k := 1; k <= 4 && i-k >= 0 && !idAt[i-k]; k++ {
			l := lines[i-k]
			if aliDateLabel.MatchString(l) || aliStateOf(l) != nil && len(l) < 60 {
				start = i - k
				continue
			}
			break
		}
		if len(starts) > 0 && start <= starts[len(starts)-1] {
			start = i
		}
		starts = append(starts, start)
	}
	if len(starts) == 0 {
		return []string{text}
	}
	var out []string
	for n, s := range starts {
		end := len(lines)
		if n+1 < len(starts) {
			end = starts[n+1]
		}
		out = append(out, strings.Join(lines[s:end], "\n"))
	}
	return out
}

func splitLines(text string) []string {
	var out []string
	for _, l := range strings.Split(strings.ReplaceAll(text, "\r", ""), "\n") {
		l = strings.TrimSpace(strings.Join(strings.Fields(l), " "))
		if l != "" {
			out = append(out, l)
		}
	}
	return out
}

// readAliCard reads one order.
func readAliCard(card string) AliOrder {
	var o AliOrder
	lines := splitLines(card)
	joined := strings.Join(lines, "\n")
	if m := aliOrderLabel.FindStringSubmatch(strings.Join(lines, " ")); m != nil {
		o.Order = m[1]
	} else if m := aliURLID.FindStringSubmatch(joined); m != nil {
		o.Order = firstNonEmpty(m[1], m[2])
	} else if ids := AliBareIDs(joined); len(ids) == 1 {
		o.Order = ids[0]
	}
	// the state: the first line that is one
	for _, l := range lines {
		if st := aliStateIn(l, len(l) > 60); st != nil {
			o.State, o.Status, o.Closed = l, st.status, st.closed
			break
		}
	}
	// the day it was ordered
	for i, l := range lines {
		if m := aliDateLabel.FindStringSubmatch(l); m != nil {
			d := ParseLooseDate(m[1])
			if d == "" && i+1 < len(lines) {
				d = ParseLooseDate(lines[i+1])
			}
			if d != "" {
				o.OrderedOn = d
				break
			}
		}
	}
	o.Price, o.Currency = aliPrice(lines)
	o.Store = aliStore(lines)
	o.Title = aliTitle(lines, o)
	// a tracking number on an order's page or its tracking page
	for _, sh := range Extract(Email{Text: joined}) {
		if sh.Number == o.Order || onlyDigits.MatchString(sh.Number) && len(sh.Number) >= 15 && Detect(sh.Number) == "" {
			continue
		}
		o.Number, o.Carrier = sh.Number, sh.Carrier
		if o.Carrier == "" {
			o.Carrier = "cainiao"
		}
		break
	}
	if o.Number != "" && (o.Status == "" || o.Status == StatusPending) && !o.Closed {
		o.Status = StatusInTransit
	}
	return o
}

type aliState = struct {
	words  []string
	status string
	closed bool
}

func aliStateOf(l string) *aliState { return aliStateIn(l, false) }

// aliStateIn is the state a line starts with; gluedOnly takes it only when
// the next label is glued on ("CompletedOrder date: …"), for long lines
// that are otherwise a product's name.
func aliStateIn(l string, gluedOnly bool) *aliState {
	orig := strings.TrimSpace(strings.Trim(l, ":•·-"))
	low := strings.ToLower(orig)
	for i := range aliStates {
		for _, w := range aliStates[i].words {
			// the whole line, or the line starts with it ("Awaiting delivery · 3 items")
			if !gluedOnly && (low == w || strings.HasPrefix(low, w+" ") || strings.HasPrefix(low, w+",") || strings.HasPrefix(low, w+"·")) {
				return &aliStates[i]
			}
			// glued to the next label on the page ("CompletedOrder date: …")
			if len(low) == len(orig) && strings.HasPrefix(low, w) && len(orig) > len(w) && orig[len(w)] >= 'A' && orig[len(w)] <= 'Z' {
				return &aliStates[i]
			}
		}
	}
	return nil
}

// aliPrice is the order's total: the line marked total, else the first price.
func aliPrice(lines []string) (*int64, string) {
	try := func(l string) (*int64, string, bool) {
		for _, m := range moneyRe.FindAllStringSubmatch(l, -1) {
			cur := firstNonEmpty(m[1], m[3])
			if cur == "" {
				continue
			}
			if v, ok := parseAmount(m[2]); ok {
				code := currencyCodes[strings.ToLower(strings.ReplaceAll(cur, " ", ""))]
				if code == "" {
					code = strings.ToUpper(cur)
				}
				return &v, code, true
			}
		}
		return nil, "", false
	}
	for i, l := range lines {
		if aliTotalLabel.MatchString(l) {
			if v, c, ok := try(l); ok {
				return v, c
			}
			if i+1 < len(lines) {
				if v, c, ok := try(lines[i+1]); ok {
					return v, c
				}
			}
		}
	}
	for _, l := range lines {
		if aliDateLabel.MatchString(l) || aliOrderLabel.MatchString(l) {
			continue
		}
		if v, c, ok := try(l); ok {
			return v, c
		}
	}
	return nil, ""
}

// parseAmount reads 1.234,56 / 1,234.56 / 12,34 / 12 as cents.
func parseAmount(s string) (int64, bool) {
	s = strings.NewReplacer(" ", "", " ", "", " ", "").Replace(s)
	dec := ""
	if i := strings.LastIndexAny(s, ".,"); i >= 0 && len(s)-i-1 <= 2 {
		dec = s[i+1:]
		s = s[:i]
	}
	s = strings.NewReplacer(".", "", ",", "").Replace(s)
	whole, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0, false
	}
	cents := int64(0)
	if dec != "" {
		if len(dec) == 1 {
			dec += "0"
		}
		c, err := strconv.ParseInt(dec, 10, 64)
		if err != nil {
			return 0, false
		}
		cents = c
	}
	return whole*100 + cents, true
}

func aliStore(lines []string) string {
	for _, l := range lines {
		if m := aliStoreLabel.FindStringSubmatch(l); m != nil {
			return clip(strings.TrimRight(m[1], " >›»"), 120)
		}
	}
	for _, l := range lines {
		s := strings.TrimSpace(strings.TrimRight(l, " >›»"))
		if len(s) < 3 || len(s) > 60 || aliNoise.MatchString(s) || aliStateOf(s) != nil {
			continue
		}
		if aliStoreWord.MatchString(s) && len(strings.Fields(s)) <= 8 {
			// "Choice | Shop1104699029 Store": the Choice badge is not the store
			return strings.TrimSpace(aliChoice.ReplaceAllString(s, ""))
		}
	}
	return ""
}

// aliTitle is the thing ordered: the longest line that is not a label, a
// price, a date, a state or a button.
func aliTitle(lines []string, o AliOrder) string {
	best := ""
	for _, l := range lines {
		s := strings.TrimSpace(l)
		low := strings.ToLower(s)
		switch {
		case len(s) < 6, aliNoise.MatchString(s), aliStateOf(s) != nil && len(s) < 60, aliOrderLabel.MatchString(s), aliDateLabel.MatchString(s),
			aliTotalLabel.MatchString(s), aliStoreLabel.MatchString(s), s == o.Store, o.Store != "" && strings.TrimSpace(aliChoice.ReplaceAllString(strings.TrimRight(s, " >›»"), "")) == o.Store, strings.HasPrefix(low, "http"), strings.Contains(low, "tracking"),
			o.Number != "" && strings.Contains(strings.ToUpper(s), o.Number), o.Order != "" && strings.Contains(s, o.Order):
			continue
		}
		// a line that is mostly a price or a number
		if m := moneyRe.FindString(s); m != "" && len(m) >= len(s)-3 {
			continue
		}
		if letters(s) < 4 {
			continue
		}
		if len(s) > len(best) {
			best = s
		}
	}
	return clip(best, 200)
}

func letters(s string) int {
	n := 0
	for _, r := range s {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r > 127 {
			n++
		}
	}
	return n
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8Start(s[n]) {
		n--
	}
	return strings.TrimSpace(s[:n])
}

func utf8Start(b byte) bool { return b&0xC0 != 0x80 }

func uniqueStrings(v []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range v {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// mergeAli fills what one reading of an order missed from another (the
// orders page and the tracking page of the same order).
func mergeAli(a, b AliOrder) AliOrder {
	if a.Title == "" {
		a.Title = b.Title
	}
	if a.Store == "" {
		a.Store = b.Store
	}
	if a.OrderedOn == "" {
		a.OrderedOn = b.OrderedOn
	}
	if a.Price == nil {
		a.Price, a.Currency = b.Price, b.Currency
	}
	if a.State == "" {
		a.State, a.Status, a.Closed = b.State, b.Status, b.Closed
	}
	if a.Number == "" && b.Number != "" {
		a.Number, a.Carrier = b.Number, b.Carrier
		if a.Status == "" || a.Status == StatusPending {
			a.Status = StatusInTransit
		}
	}
	return a
}

var monthNames = map[string]int{
	"jan": 1, "january": 1, "janv": 1, "janvier": 1, "januar": 1, "jänner": 1, "ene": 1, "enero": 1, "gen": 1, "gennaio": 1, "janeiro": 1, "januari": 1, "sty": 1, "stycznia": 1, "янв": 1, "января": 1, "januara": 1, "siječnja": 1,
	"feb": 2, "february": 2, "févr": 2, "fev": 2, "février": 2, "februar": 2, "febrero": 2, "febbraio": 2, "fevereiro": 2, "februari": 2, "lut": 2, "lutego": 2, "фев": 2, "февраля": 2, "februara": 2, "veljače": 2,
	"mar": 3, "march": 3, "mars": 3, "märz": 3, "mär": 3, "marzo": 3, "março": 3, "maart": 3, "mrt": 3, "marca": 3, "мар": 3, "марта": 3, "marta": 3, "ožujka": 3,
	"apr": 4, "april": 4, "avr": 4, "avril": 4, "abr": 4, "abril": 4, "aprile": 4, "kwi": 4, "kwietnia": 4, "апр": 4, "апреля": 4, "aprila": 4, "travnja": 4,
	"may": 5, "mai": 5, "mayo": 5, "mag": 5, "maggio": 5, "maio": 5, "mei": 5, "maj": 5, "maja": 5, "мая": 5, "svibnja": 5,
	"jun": 6, "june": 6, "juin": 6, "juni": 6, "junio": 6, "giu": 6, "giugno": 6, "junho": 6, "cze": 6, "czerwca": 6, "июн": 6, "июня": 6, "juna": 6, "lipnja": 6,
	"jul": 7, "july": 7, "juil": 7, "juillet": 7, "juli": 7, "julio": 7, "lug": 7, "luglio": 7, "julho": 7, "lip": 7, "lipca": 7, "июл": 7, "июля": 7, "jula": 7, "srpnja": 7,
	"aug": 8, "august": 8, "août": 8, "aout": 8, "ago": 8, "agosto": 8, "augustus": 8, "sie": 8, "sierpnia": 8, "авг": 8, "августа": 8, "avgusta": 8, "kolovoza": 8,
	"sep": 9, "sept": 9, "september": 9, "septembre": 9, "septiembre": 9, "set": 9, "settembre": 9, "setembro": 9, "wrz": 9, "września": 9, "сен": 9, "сентября": 9, "septembra": 9, "rujna": 9,
	"oct": 10, "october": 10, "octobre": 10, "okt": 10, "oktober": 10, "octubre": 10, "ott": 10, "ottobre": 10, "out": 10, "outubro": 10, "paź": 10, "października": 10, "окт": 10, "октября": 10, "oktobra": 10, "listopada": 10,
	"nov": 11, "november": 11, "novembre": 11, "noviembre": 11, "novembro": 11, "lis": 11, "listopad": 11, "ноя": 11, "ноября": 11, "novembra": 11, "studenog": 11,
	"dec": 12, "december": 12, "déc": 12, "décembre": 12, "dez": 12, "dezember": 12, "dic": 12, "diciembre": 12, "dicembre": 12, "dezembro": 12, "gru": 12, "grudnia": 12, "дек": 12, "декабря": 12, "decembra": 12, "prosinca": 12,
}

var (
	// a year may be glued to what follows it on the page ("Mar 3, 2025Order ID")
	isoDateRe   = regexp.MustCompile(`\b(20\d{2})[-/.](\d{1,2})[-/.](\d{1,2})(?:[^\d]|$)`)
	dmyDateRe   = regexp.MustCompile(`\b(\d{1,2})[./-](\d{1,2})[./-](20\d{2})(?:[^\d]|$)`)
	wordDateRe  = regexp.MustCompile(`(?i)\b(\d{1,2})\.?\s*(?:de\s+)?([\p{L}]{3,12})\.?,?\s*(?:de\s+)?(20\d{2})(?:[^\d]|$)`)
	wordDateRe2 = regexp.MustCompile(`(?i)\b([\p{L}]{3,12})\.?\s+(\d{1,2}),?\s+(20\d{2})(?:[^\d]|$)`)
)

// ParseLooseDate reads a day the way shops write it — "Nov 12, 2026",
// "12 nov. 2026", "12. November 2026", "2026-11-12", "12.11.2026" — as
// YYYY-MM-DD; "" when it is none.
func ParseLooseDate(s string) string {
	mk := func(y, m, d int) string {
		t := time.Date(y, time.Month(m), d, 0, 0, 0, 0, time.UTC)
		if m < 1 || m > 12 || d < 1 || t.Month() != time.Month(m) {
			return ""
		}
		return t.Format("2006-01-02")
	}
	atoi := func(v string) int { n, _ := strconv.Atoi(v); return n }
	if m := isoDateRe.FindStringSubmatch(s); m != nil {
		return mk(atoi(m[1]), atoi(m[2]), atoi(m[3]))
	}
	if m := wordDateRe2.FindStringSubmatch(s); m != nil {
		if mo, ok := monthNames[strings.ToLower(m[1])]; ok {
			return mk(atoi(m[3]), mo, atoi(m[2]))
		}
	}
	if m := wordDateRe.FindStringSubmatch(s); m != nil {
		if mo, ok := monthNames[strings.ToLower(m[2])]; ok {
			return mk(atoi(m[3]), mo, atoi(m[1]))
		}
	}
	if m := dmyDateRe.FindStringSubmatch(s); m != nil {
		// day first: how AliExpress writes it everywhere but in the US
		d, mo := atoi(m[1]), atoi(m[2])
		if mo > 12 && d <= 12 {
			d, mo = mo, d
		}
		return mk(atoi(m[3]), mo, d)
	}
	return ""
}

// AliExpressTrackingURL is the order's tracking page on AliExpress, where
// its tracking number is.
func AliExpressTrackingURL(order string) string {
	if order == "" {
		return ""
	}
	return "https://www.aliexpress.com/p/tracking/index.html?_addShare=no&_login=yes&tradeOrderId=" + url.QueryEscape(order)
}

// AliExpressURL is the order's page on AliExpress.
func AliExpressURL(order string) string {
	if order == "" {
		return ""
	}
	return "https://www.aliexpress.com/p/order/detail.html?orderId=" + url.QueryEscape(order)
}
