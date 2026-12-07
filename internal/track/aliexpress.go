package track

import (
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// AliExpress gives buyers no way to let another program read their orders,
// so Parcels takes them from AliExpress in the person's own browser (the
// bookmarklet, web/src/aliexpress/agent.js) or from text they paste.
//
// Nothing here reads what AliExpress *says*. An order's state is words in
// the person's language ("Completed", "Commande terminée") under labels
// that change with every redesign ("Order ID" became "Ref. Number"), and
// guessing at them is what kept breaking. Parcels takes only what has a
// shape or comes as data:
//
//   - the order number: a run of 15 to 19 digits, or orderId= in a link;
//   - the tracking number: the field AliExpress's own tracking data calls
//     mailNo, or a number in a known carrier's format;
//   - the item's name, the store, the total: fields of the order as the
//     page holds it, or (from pasted text) the longest line of an order.
//
// Where a parcel is, and whether it arrived, is the carrier's to say
// (tracker.go), never AliExpress's order page.

// AliOrder is one AliExpress order, or one package of an order that came
// in several.
type AliOrder struct {
	Order     string `json:"order_number"`
	Title     string `json:"title"`
	Store     string `json:"store"`
	OrderedOn string `json:"ordered_on"` // YYYY-MM-DD
	Price     *int64 `json:"price"`      // in cents
	Currency  string `json:"currency"`
	Number    string `json:"tracking_number"`
	Carrier   string `json:"carrier"`
	Service   string `json:"service"`  // AliExpress's name for how it ships: "AliExpress Standard Shipping"
	Package   int    `json:"package"`  // which package of the order, from 1; 0 when the order is one package
	Packages  int    `json:"packages"` // how many packages the order came in
	// Checked: AliExpress was asked for this order's tracking number, so an
	// empty Number means it has none yet, not that nobody looked.
	Checked bool `json:"checked"`
	// TrackError: AliExpress was asked and gave an error instead (shown,
	// so an order without a number says why)
	TrackError string `json:"track_error,omitempty"`
	// what AliExpress's own codes say about the order: "completed",
	// "cancelled", "delivered" (a package's latest step), or nothing
	State  string     `json:"state"`
	Events []AliEvent `json:"events"` // AliExpress's own steps, kept when no carrier knows the parcel
	// Parts: the orders the package holds, when AliExpress sent several
	// orders together under one tracking number (empty for one order)
	Parts []AliPart `json:"parts"`
	// Items: what the package holds, as the orders list them
	Items []AliItem `json:"items"`
}

// AliItem is one line of an order: one thing, in one variant.
type AliItem struct {
	Order    string `json:"order_number"`
	Store    string `json:"store"`
	Title    string `json:"title"`
	Variant  string `json:"variant"`
	Quantity int    `json:"quantity"`
	Price    *int64 `json:"price"` // one piece
	Currency string `json:"currency"`
	Image    string `json:"image_url"`
	URL      string `json:"url"`
	Product  string `json:"product_id"` // AliExpress's id of the product, to tell which package holds it
	Sku      string `json:"sku_id"`
	Paid     *int64 `json:"paid"` // the whole line after coupons, when known
}

// AliPart is one order in a package that holds several.
type AliPart struct {
	Order    string `json:"order_number"`
	Title    string `json:"title"`
	Store    string `json:"store"`
	Price    *int64 `json:"price"`
	Currency string `json:"currency"`
}

// AliParts are the orders a package holds: its parts, or the order itself.
func AliParts(o AliOrder) []AliPart {
	if len(o.Parts) > 0 {
		return o.Parts
	}
	if o.Order == "" {
		return nil
	}
	return []AliPart{{Order: o.Order, Title: o.Title, Store: o.Store, Price: o.Price, Currency: o.Currency}}
}

// JoinAli makes one package of two orders AliExpress sent under the same
// tracking number: one parcel, named after what it holds, priced at the
// sum when both are in the same money.
func JoinAli(a, b AliOrder) AliOrder {
	parts := AliParts(a)
	for _, p := range AliParts(b) {
		dup := false
		for _, q := range parts {
			dup = dup || q.Order == p.Order
		}
		if !dup {
			parts = append(parts, p)
		}
	}
	if len(parts) < 2 {
		return MergeAli(a, b)
	}
	a.Parts = parts
	var titles []string
	var sum int64
	priced, cur, store := true, parts[0].Currency, parts[0].Store
	for _, p := range parts {
		if p.Title != "" {
			titles = append(titles, p.Title)
		}
		if p.Price == nil || p.Currency != cur {
			priced = false
		} else {
			sum += *p.Price
		}
		if p.Store != store {
			store = ""
		}
	}
	switch {
	case len(titles) == 2:
		a.Title = Clip(titles[0], 90) + " + " + Clip(titles[1], 90)
	case len(titles) > 2:
		a.Title = fmt.Sprintf("%s + %d more", Clip(titles[0], 150), len(titles)-1)
	}
	a.Price, a.Currency, a.Store = nil, "", store
	if priced {
		a.Price, a.Currency = &sum, cur
	}
	if b.OrderedOn != "" && (a.OrderedOn == "" || b.OrderedOn < a.OrderedOn) {
		a.OrderedOn = b.OrderedOn
	}
	if len(b.Events) > len(a.Events) {
		a.Events = b.Events
	}
	if a.Service == "" {
		a.Service = b.Service
	}
	// the package arrived when either order says so
	if a.State == "" || b.State == "completed" || b.State == "delivered" {
		if b.State != "" {
			a.State = b.State
		}
	}
	a.Checked = a.Checked && b.Checked
	have := map[string]bool{}
	for _, it := range a.Items {
		have[it.Order] = true
	}
	for _, it := range b.Items {
		if !have[it.Order] {
			a.Items = append(a.Items, it)
		}
	}
	return a
}

// AliEvent is one step on AliExpress's tracking page.
type AliEvent struct {
	At    string `json:"at"` // RFC 3339
	Text  string `json:"text"`
	Place string `json:"place"`
}

// digitRun is a run of digits. An AliExpress order number is a run of 15
// to 19 of them; not \b, since on the page the number is often glued to
// the button after it ("8190123456789012Copy").
var digitRun = regexp.MustCompile(`\d+`)

var onlyDigits = regexp.MustCompile(`^\d+$`)

// AliOrderNumber reports whether s has the shape of an AliExpress order number.
func AliOrderNumber(s string) bool {
	return len(s) >= 15 && len(s) <= 19 && onlyDigits.MatchString(s)
}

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

// AliOrderInURL is the order an AliExpress link names, "" when none.
func AliOrderInURL(u string) string {
	if m := aliURLID.FindStringSubmatch(u); m != nil {
		return firstNonEmpty(m[1], m[2])
	}
	return ""
}

// moneyRe finds an amount with its currency on either side.
var moneyRe = regexp.MustCompile(`(?i)(US\s?\$|USD|CA\s?\$|C\$|CAD|AU\s?\$|A\$|AUD|NZ\s?\$|NZD|MX\s?\$|MXN|R\$|BRL|€|EUR|£|GBP|CHF|zł|PLN|₽|руб\.?|RUB|KM|BAM|RSD|din\.?|kn|HRK|Kč|CZK|Ft|HUF|lei|RON|kr|SEK|NOK|DKK|₺|TL|TRY|₴|UAH|¥|JPY|CNY|₩|KRW|₪|ILS|\$)?\s?(\d{1,3}(?:[ .,\x{00a0}\x{202f}]\d{3})+(?:[.,]\d{1,2})?|\d+(?:[.,]\d{1,2})?)\s?(US\s?\$|USD|CA\s?\$|\$\s?CA|CAD|AUD|NZD|MXN|BRL|€|EUR|£|GBP|CHF|zł|PLN|₽|руб\.?|RUB|KM|BAM|RSD|din\.?|kn|HRK|Kč|CZK|Ft|HUF|lei|RON|kr|SEK|NOK|DKK|₺|TL|TRY|₴|UAH|JPY|CNY|₩|KRW|₪|ILS|\$)?`)

var currencyCodes = map[string]string{
	"us$": "USD", "usd": "USD", "$": "USD", "ca$": "CAD", "$ca": "CAD", "c$": "CAD", "cad": "CAD", "au$": "AUD", "a$": "AUD", "aud": "AUD", "nz$": "NZD", "nzd": "NZD",
	"mx$": "MXN", "mxn": "MXN", "r$": "BRL", "brl": "BRL", "€": "EUR", "eur": "EUR", "£": "GBP", "gbp": "GBP", "chf": "CHF", "zł": "PLN", "pln": "PLN",
	"₽": "RUB", "руб": "RUB", "руб.": "RUB", "rub": "RUB", "km": "BAM", "bam": "BAM", "rsd": "RSD", "din": "RSD", "din.": "RSD", "kn": "HRK", "hrk": "HRK",
	"kč": "CZK", "czk": "CZK", "ft": "HUF", "huf": "HUF", "lei": "RON", "ron": "RON", "sek": "SEK", "nok": "NOK", "dkk": "DKK", "₺": "TRY", "tl": "TRY", "try": "TRY",
	"₴": "UAH", "uah": "UAH", "¥": "CNY", "cny": "CNY", "jpy": "JPY", "₩": "KRW", "krw": "KRW", "₪": "ILS", "ils": "ILS",
}

// Amounts are the prices written in s, in cents with their currency, in
// the order they stand.
func Amounts(s string) (cents []int64, currency string) {
	for _, m := range moneyRe.FindAllStringSubmatch(s, -1) {
		cur := firstNonEmpty(m[1], m[3])
		if cur == "" {
			continue
		}
		v, ok := parseAmount(m[2])
		if !ok {
			continue
		}
		cents = append(cents, v)
		if currency == "" {
			currency = currencyCodes[strings.ToLower(strings.ReplaceAll(cur, " ", ""))]
			if currency == "" {
				currency = strings.ToUpper(cur)
			}
		}
	}
	return cents, currency
}

// Amount is the one price written in s: nil when it holds none, or several
// different ones (which of them is the total would be a guess).
func Amount(s string) (*int64, string) {
	cents, cur := Amounts(s)
	if len(cents) == 0 {
		return nil, ""
	}
	for _, c := range cents[1:] {
		if c != cents[0] {
			return nil, ""
		}
	}
	v := cents[0]
	return &v, cur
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

// AliOrdersFromText finds AliExpress orders in text a person pasted or an
// old bookmarklet sent: the page cut at each order number. cards are blocks
// already cut one per order; pageURL names the order on an order's own
// page. What comes out is each order's number, the tracking number when the
// text shows one, and a name, a price and a day when the block leaves no
// doubt about them.
func AliOrdersFromText(text, pageURL string, cards []string) []AliOrder {
	urlOrder := AliOrderInURL(pageURL)
	out := aliFromBlocks(cards, urlOrder)
	if len(out) == 0 && strings.TrimSpace(text) != "" {
		out = aliFromBlocks(aliBlocks(text), urlOrder)
	}
	// an order's own page that shows no order number: the link names it
	if len(out) == 0 && urlOrder != "" {
		o := aliFromBlock(text)
		o.Order = urlOrder
		out = append(out, o)
	}
	return out
}

func aliFromBlocks(blocks []string, urlOrder string) []AliOrder {
	var out []AliOrder
	seen := map[string]int{}
	for _, b := range blocks {
		o := aliFromBlock(b)
		if o.Order == "" && len(blocks) == 1 {
			o.Order = urlOrder
		}
		if o.Order == "" && o.Number == "" {
			continue
		}
		key := firstNonEmpty(o.Order, "#"+o.Number)
		if i, ok := seen[key]; ok {
			out[i] = MergeAli(out[i], o)
			continue
		}
		seen[key] = len(out)
		out = append(out, o)
	}
	return out
}

// aliBlocks cuts a page's text into one block per order: at each line that
// holds one order-like number. The short lines right above a number (the
// order's state and day stand first on the orders page) go with the order
// below them; a long line or a price belongs to the order above.
func aliBlocks(text string) []string {
	lines := splitLines(text)
	var at []int
	for i, l := range lines {
		if len(l) < 160 && len(AliBareIDs(l)) == 1 {
			at = append(at, i)
		}
	}
	if len(at) == 0 {
		return []string{text}
	}
	var starts []int
	for n, i := range at {
		start, floor := i, 0
		if n > 0 {
			floor = at[n-1] + 1
		}
		for k := 1; k <= 3 && i-k >= floor; k++ {
			// a long line or a price ends the order above
			if cents, _ := Amounts(lines[i-k]); len(lines[i-k]) > 40 || len(cents) > 0 {
				break
			}
			start = i - k
		}
		starts = append(starts, start)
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

// aliFromBlock reads one order's block of text.
func aliFromBlock(block string) AliOrder {
	var o AliOrder
	lines := splitLines(block)
	joined := strings.Join(lines, "\n")
	if id := AliOrderInURL(joined); id != "" {
		o.Order = id
	} else if ids := AliBareIDs(aliNoLinks(joined)); len(ids) == 1 {
		o.Order = ids[0]
	}
	// a tracking number, when the block shows one (an order's tracking page)
	for _, sh := range Extract(Email{Text: joined}) {
		if sh.Number == o.Order || onlyDigits.MatchString(sh.Number) && len(sh.Number) >= 15 && Detect(sh.Number) == "" {
			continue
		}
		o.Number, o.Carrier = sh.Number, "cainiao"
		break
	}
	for _, l := range lines {
		if d := ParseLooseDate(l); d != "" && len(l) < 60 {
			o.OrderedOn = d
			break
		}
	}
	o.Price, o.Currency = Amount(aliNoLinks(joined))
	o.Title = aliLongestLine(lines, o)
	return o
}

var aliLinkRe = regexp.MustCompile(`(?i)https?://\S+`)

func aliNoLinks(s string) string { return aliLinkRe.ReplaceAllString(s, " ") }

// aliLongestLine is the thing ordered, as far as text alone can tell: the
// longest line of the order that is words, not a number, a price or a link.
func aliLongestLine(lines []string, o AliOrder) string {
	best := ""
	for _, l := range lines {
		s := strings.TrimSpace(l)
		low := strings.ToLower(s)
		switch {
		case len(s) < 12, strings.HasPrefix(low, "http"), o.Order != "" && strings.Contains(s, o.Order),
			o.Number != "" && strings.Contains(strings.ToUpper(s), o.Number):
			continue
		}
		if cents, _ := Amounts(s); len(cents) > 0 && letters(moneyRe.ReplaceAllString(s, "")) < 8 {
			continue
		}
		if letters(s)*2 < len([]rune(s)) {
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

// MergeAli fills what one reading of an order missed from another.
func MergeAli(a, b AliOrder) AliOrder {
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
	if a.Number == "" && b.Number != "" {
		a.Number, a.Carrier = b.Number, b.Carrier
	}
	if a.Service == "" {
		a.Service = b.Service
	}
	if len(a.Events) == 0 {
		a.Events = b.Events
	}
	a.Checked = a.Checked || b.Checked
	if a.State == "" {
		a.State = b.State
	}
	if len(a.Items) == 0 {
		a.Items = b.Items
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
// YYYY-MM-DD; "" when it is none, or names a month in a language it does
// not know. The day an order was placed is nice to have, never needed.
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

// AliExpressTrackingURL is the order's tracking page on AliExpress.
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

// Clip cuts s to at most n bytes without splitting a character.
func Clip(s string, n int) string { return clip(s, n) }

// AliExpress's order status codes (the same in every language: they are
// what its systems use, documented in its open platform's order API).
var (
	aliCompleted = map[string]bool{"FINISH": true, "FINISHED": true, "TRADE_FINISHED": true, "TRADE_SUCCESS": true, "ORDER_FINISHED": true, "COMPLETED": true}
	aliCancelled = map[string]bool{"IN_CANCEL": true, "CANCELLED": true, "CANCELED": true, "TRADE_CLOSED": true, "ORDER_CLOSED": true, "TRADE_CANCELLED": true}
)

// AliOrderState reads an order's codes: "completed", "cancelled", "ended"
// or "". Besides status codes, the orders page gives each order's buttons
// as codes, and those follow its state: CONFIRM_GOODS while the buyer is
// still to confirm the parcel came, DELETE once the order is over (AliExpress
// lets an order be deleted only then), delivered or cancelled.
func AliOrderState(codes []string) string {
	has := map[string]bool{}
	for _, c := range codes {
		c = strings.ToUpper(strings.TrimSpace(c))
		switch {
		case aliCompleted[c]:
			return "completed"
		case aliCancelled[c]:
			return "cancelled"
		}
		has[c] = true
	}
	if has["DELETE"] && !has["CONFIRM_GOODS"] {
		return "ended"
	}
	return ""
}

// AliPackageDelivered reads the codes of a package's latest step on
// AliExpress (its logistics are Cainiao's, whose codes say SIGN for handed
// to the buyer).
func AliPackageDelivered(codes []string) bool {
	for _, c := range codes {
		if cainiaoStatus(c, "") == StatusDelivered {
			return true
		}
	}
	return false
}
