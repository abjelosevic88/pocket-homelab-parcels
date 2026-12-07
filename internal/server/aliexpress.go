package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/abjelosevic88/pocket-homelab-parcels/internal/store"
	"github.com/abjelosevic88/pocket-homelab-parcels/internal/track"
)

// ---- AliExpress orders ----
//
// AliExpress gives buyers no way to let another program read their orders,
// so they come from the person's own browser: the bookmarklet on AliExpress
// (web/src/aliexpress/agent.js) sends the orders the page holds and asks
// AliExpress, as the page itself does, for each order's tracking number; or
// the person pastes a page. Parcels shows what it would do and does it once
// the person says so.
//
// What is taken from AliExpress is identity only: the order number, the
// tracking number, a name. Where a parcel is comes from the carrier: an
// order's state on AliExpress is words in the person's language under
// labels that change, and reading those is what used to break (see
// track/aliexpress.go). So an order with a tracking number is followed like
// any parcel, a parcel the carrier says has arrived is offered as arrived,
// and an order without a number is one AliExpress has not shipped yet as
// far as anyone can tell.

const aliShop = "AliExpress"

// aliQuiet is how long without news makes a parcel one that came long ago.
const aliQuiet = 30 * 24 * time.Hour

var aliOrderNumber = regexp.MustCompile(`^\d{12,20}$`)

// aliOrderIn is an order as the page on AliExpress holds it.
type aliOrderIn struct {
	Order     string `json:"order_number"`
	Title     string `json:"title"`
	Items     int    `json:"items"` // how many different things the order holds
	Store     string `json:"store"`
	Total     string `json:"total"`      // "US $30.64", as written
	Currency  string `json:"currency"`   // ISO code
	Date      string `json:"date"`       // as written
	Day       string `json:"day"`        // YYYY-MM-DD, read in the browser, which knows every language's months
	OrderedMS int64  `json:"ordered_ms"` // when the page gives the moment itself
	Card      string `json:"card"`       // the text of the order's box, when that is all there was
	// the codes in the page's data for the order (status, buttons): AliExpress's
	// own words for its state, the same in every language
	Codes []string `json:"codes"`
	// what the order holds, line by line
	Lines []struct {
		Title    string `json:"title"`
		Variant  string `json:"variant"`
		Quantity int    `json:"quantity"`
		Price    string `json:"price"` // one piece, as written
		Image    string `json:"image"`
		URL      string `json:"url"`
		Product  string `json:"product_id"`
		Sku      string `json:"sku_id"`
	} `json:"lines"`
}

// aliTrackIn is what AliExpress answered about one order's packages.
type aliTrackIn struct {
	Order string `json:"order_number"`
	Error string `json:"error"`
	// PricesOnly: AliExpress was asked what the lines cost, not for packages
	PricesOnly bool `json:"prices_only"`
	// what each line cost after coupons (cents, all its pieces)
	LinesPaid []struct {
		Product string `json:"product_id"`
		Sku     string `json:"sku_id"`
		Paid    int64  `json:"paid"`
	} `json:"lines_paid"`
	Packages []struct {
		Number  string   `json:"number"`
		Service string   `json:"service"`
		Codes   []string `json:"codes"` // the codes of its latest step
		Items   []string `json:"items"` // the products in it (AliExpress's ids)
		Events  []struct {
			MS    int64  `json:"ms"`
			Text  string `json:"text"`
			Place string `json:"place"`
		} `json:"events"`
	} `json:"packages"`
}

type aliPage struct {
	URL      string       `json:"url"`
	Text     string       `json:"text"`
	Cards    []string     `json:"cards"`
	Orders   []aliOrderIn `json:"orders"`
	Tracking []aliTrackIn `json:"tracking"`
}

// aliView is one order (or one package of it) and what importing it would do.
type aliView struct {
	track.AliOrder
	CarrierName string `json:"carrier_name"`
	Action      string `json:"action"` // add | update | same
	Tick        bool   `json:"tick"`   // offered ticked
	Why         string `json:"why"`
	// what the carrier says about a parcel not followed yet
	Status      string `json:"status"`
	StatusText  string `json:"status_text"`
	StatusAt    string `json:"status_at"`
	ParcelID    *int64 `json:"parcel_id"`
	ParcelTitle string `json:"parcel_title"`
	URL         string `json:"url"`
	// AliExpress has not been asked for this order's tracking number yet
	WantsTracking bool `json:"wants_tracking"`
	// Fills: the update gives a parcel that waits for its tracking number
	// that number. The person chose to follow the order when they added
	// it, so the page applies it without asking again
	Fills bool `json:"fills"`
	// WantsPrices: the order holds several lines and what each cost after
	// coupons is not known yet; AliExpress's order details may tell it
	WantsPrices bool `json:"wants_prices"`
}

// aliOrders turns what the browser sent into orders, one per package.
func aliOrders(in aliPage) []track.AliOrder {
	var base []track.AliOrder
	at := map[string]int{}
	add := func(o track.AliOrder) {
		key := firstNonEmpty(o.Order, "#"+o.Number)
		if key == "#" {
			return
		}
		if i, ok := at[key]; ok {
			base[i] = track.MergeAli(base[i], o)
			return
		}
		at[key] = len(base)
		base = append(base, o)
	}
	for _, d := range in.Orders {
		d.Order = strings.TrimSpace(d.Order)
		if !aliOrderNumber.MatchString(d.Order) {
			continue
		}
		o := track.AliOrder{Order: d.Order, Title: strings.TrimSpace(firstN(d.Title, 400)), Store: strings.TrimSpace(firstN(d.Store, 200))}
		if o.Title != "" && d.Items > 1 && d.Items < 1000 {
			o.Title = fmt.Sprintf("%s + %d more", track.Clip(o.Title, 180), d.Items-1)
		}
		o.Price, o.Currency = track.Amount(firstN(d.Total, 200))
		if c := cleanCurrency(d.Currency); c != "" && o.Price != nil {
			o.Currency = c
		}
		if t := msTime(d.OrderedMS); !t.IsZero() {
			o.OrderedOn = t.In(time.Local).Format("2006-01-02")
		} else if day, err := time.Parse("2006-01-02", strings.TrimSpace(d.Day)); err == nil && !msTime(day.Add(12*time.Hour).UnixMilli()).IsZero() {
			o.OrderedOn = day.Format("2006-01-02")
		} else {
			o.OrderedOn = track.ParseLooseDate(firstN(d.Date, 200))
		}
		if len(d.Codes) > 60 {
			d.Codes = d.Codes[:60]
		}
		o.State = track.AliOrderState(d.Codes)
		for _, l := range d.Lines {
			title := strings.TrimSpace(firstN(l.Title, 400))
			if title == "" || len(o.Items) >= 50 {
				continue
			}
			it := track.AliItem{Order: o.Order, Store: o.Store, Title: track.Clip(title, 300), Variant: strings.TrimSpace(track.Clip(l.Variant, 200)),
				Quantity: l.Quantity, Image: safeLink(l.Image), URL: safeLink(l.URL), Product: strings.TrimSpace(firstN(l.Product, 40)), Sku: strings.TrimSpace(firstN(l.Sku, 40))}
			if it.Quantity < 1 || it.Quantity > 10000 {
				it.Quantity = 1
			}
			it.Price, it.Currency = track.Amount(firstN(l.Price, 100))
			if c := cleanCurrency(d.Currency); c != "" && it.Price != nil {
				it.Currency = c
			}
			o.Items = append(o.Items, it)
		}
		if d.Card != "" {
			// only the page's text was to be had: read what it shows
			if c := track.AliOrdersFromText("", "", []string{firstN(d.Card, 20000)}); len(c) == 1 && (c[0].Order == "" || c[0].Order == o.Order) {
				c[0].Order = o.Order
				o = track.MergeAli(o, c[0])
			}
		}
		add(o)
	}
	if len(base) == 0 {
		for _, o := range track.AliOrdersFromText(in.Text, in.URL, in.Cards) {
			add(o)
		}
	}
	// the page of one order (its tracking page): the link names it
	if id := track.AliOrderInURL(in.URL); id != "" && len(base) == 0 {
		add(track.AliOrder{Order: id})
	}
	// what AliExpress answered about each order's packages
	answers := map[string]aliTrackIn{}
	for _, t := range in.Tracking {
		t.Order = strings.TrimSpace(t.Order)
		if aliOrderNumber.MatchString(t.Order) {
			answers[t.Order] = t
			if _, ok := at[t.Order]; !ok {
				add(track.AliOrder{Order: t.Order})
			}
		}
	}
	var out []track.AliOrder
	for _, o := range base {
		t, asked := answers[o.Order]
		aliLinesPaid(&o, t)
		if t.PricesOnly {
			asked = false // asked what its lines cost, not where it is
		}
		if asked && t.Error != "" {
			o.TrackError = track.Clip(strings.TrimSpace(t.Error), 200)
		}
		if !asked || t.Error != "" {
			out = append(out, o)
			continue
		}
		o.Checked = true
		var pk []track.AliOrder
		seen := map[string]bool{}
		for _, p := range t.Packages {
			n := track.Normalize(p.Number)
			if !track.ValidNumber(n) || n == o.Order || seen[n] || len(pk) >= 20 {
				continue
			}
			seen[n] = true
			one := o
			one.Number, one.Carrier, one.Service = n, "cainiao", strings.TrimSpace(firstN(p.Service, 120))
			switch {
			case o.State == "ended":
				// an order that is over and was shipped: it came
				one.State = "completed"
			case o.State == "" && track.AliPackageDelivered(p.Codes):
				one.State = "delivered"
			}
			one.Events = nil
			// the order's lines this package holds, when AliExpress says which
			if len(p.Items) > 0 && len(o.Items) > 0 {
				in := map[string]bool{}
				for _, id := range p.Items {
					in[strings.TrimSpace(id)] = true
				}
				var held []track.AliItem
				for _, it := range o.Items {
					if in[it.Product] {
						held = append(held, it)
					}
				}
				if len(held) > 0 {
					one.Items = held
				}
			}
			for _, e := range p.Events {
				t := msTime(e.MS)
				text := strings.TrimSpace(firstN(e.Text, 300))
				if t.IsZero() || text == "" || len(one.Events) >= 40 {
					continue
				}
				one.Events = append(one.Events, track.AliEvent{At: t.UTC().Format(time.RFC3339), Text: text, Place: strings.TrimSpace(firstN(e.Place, 120))})
			}
			pk = append(pk, one)
		}
		if len(pk) == 0 {
			if o.Number != "" {
				o.Carrier = "cainiao"
			}
			out = append(out, o)
			continue
		}
		for i := range pk {
			if len(pk) > 1 {
				pk[i].Package, pk[i].Packages = i+1, len(pk)
			}
			out = append(out, pk[i])
		}
	}
	// several orders sent together under one tracking number are one parcel
	var joined []track.AliOrder
	byNumber := map[string]int{}
	for _, o := range out {
		if i, ok := byNumber[o.Number]; ok && o.Number != "" {
			joined[i] = track.JoinAli(joined[i], o)
			continue
		}
		if o.Number != "" {
			byNumber[o.Number] = len(joined)
		}
		joined = append(joined, o)
	}
	return joined
}

// aliLinesPaid puts on an order's items what each line cost after
// coupons, when AliExpress's order details told it: matched by the
// product and its variant (sku), each line once.
func aliLinesPaid(o *track.AliOrder, t aliTrackIn) {
	used := map[int]bool{}
	for _, lp := range t.LinesPaid {
		if lp.Paid < 0 || lp.Paid > 1e9 {
			continue
		}
		for i := range o.Items {
			it := &o.Items[i]
			if used[i] || it.Product == "" || it.Product != strings.TrimSpace(lp.Product) || (lp.Sku != "" && it.Sku != "" && it.Sku != strings.TrimSpace(lp.Sku)) {
				continue
			}
			v := lp.Paid
			it.Paid, used[i] = &v, true
			break
		}
	}
	// all or nothing: a part of the lines would not add up to anything
	if len(used) != len(o.Items) {
		for i := range o.Items {
			o.Items[i].Paid = nil
		}
	}
}

// msTime is a moment given in milliseconds, zero when it is not a moment
// an order could have: before 2010 or after tomorrow.
func msTime(ms int64) time.Time {
	if ms < 1262304000000 || ms > time.Now().Add(24*time.Hour).UnixMilli() {
		return time.Time{}
	}
	return time.UnixMilli(ms)
}

// handleAliRead says what importing the orders the browser sent would do;
// nothing is saved.
func (s *Server) handleAliRead(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := actorID(ctx)
	var in aliPage
	if err := decode(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	in.Text, in.URL = firstN(in.Text, 1<<20), firstN(in.URL, 2000)
	if len(in.Cards) > 500 {
		in.Cards = in.Cards[:500]
	}
	for i := range in.Cards {
		in.Cards[i] = firstN(in.Cards[i], 20000)
	}
	if len(in.Orders) > 500 {
		in.Orders = in.Orders[:500]
	}
	if len(in.Tracking) > 500 {
		in.Tracking = in.Tracking[:500]
	}
	orders := aliOrders(in)
	st, _ := s.store.GetSettings(ctx, uid)
	pl := s.newAliPlanner(ctx, uid, st, orders)
	out := make([]aliView, 0, len(orders))
	for _, o := range orders {
		out = append(out, pl.plan(o))
	}
	// what arrived, so a page that gives nothing can be told apart: nothing
	// at all, text without order numbers, or orders Parcels could not read
	seen := map[string]any{"chars": len(in.Text), "cards": len(in.Cards), "data": len(in.Orders), "asked": len(in.Tracking),
		"numbers": len(track.AliBareIDs(in.Text + "\n" + strings.Join(in.Cards, "\n"))), "page": ""}
	if u, err := url.Parse(in.URL); err == nil && u.Host != "" {
		seen["page"] = u.Host + u.Path
	}
	writeJSON(w, http.StatusOK, map[string]any{"orders": out, "seen": seen, "follows": st.TrackCainiao || strings.TrimSpace(st.Track17Key) != ""})
}

// handleAliImport adds and updates the orders the person chose.
func (s *Server) handleAliImport(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := actorID(ctx)
	var in struct {
		Orders []track.AliOrder `json:"orders"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	if len(in.Orders) > 500 {
		writeErr(w, http.StatusBadRequest, "at most 500 orders at a time")
		return
	}
	st, _ := s.store.GetSettings(ctx, uid)
	res := struct {
		Added     int     `json:"added"`
		Updated   int     `json:"updated"`
		Unchanged int     `json:"unchanged"`
		Skipped   int     `json:"skipped"`
		Parcels   []int64 `json:"parcels"`
	}{Parcels: []int64{}}
	var orders []track.AliOrder
	for _, o := range in.Orders {
		o, ok := cleanAli(o)
		if !ok {
			res.Skipped++
			continue
		}
		orders = append(orders, o)
	}
	pl := s.newAliPlanner(ctx, uid, st, orders)
	for _, o := range orders {
		v := pl.plan(o)
		switch v.Action {
		case "add":
			p, err := s.aliAdd(ctx, uid, st, o, pl.carrier[o.Number])
			if err != nil {
				s.log.Debug("aliexpress: add", "order", o.Order, "err", err)
				res.Skipped++
				continue
			}
			res.Added++
			res.Parcels = append(res.Parcels, p.ID)
		case "update":
			p, err := s.store.GetParcel(ctx, uid, *v.ParcelID)
			if err != nil {
				res.Skipped++
				continue
			}
			if s.aliUpdate(ctx, uid, st, p, o) {
				res.Updated++
			} else {
				res.Unchanged++
			}
			res.Parcels = append(res.Parcels, p.ID)
		default:
			res.Unchanged++
		}
	}
	if res.Added+res.Updated > 0 {
		s.syncCalendarSoon(uid)
	}
	writeJSON(w, http.StatusOK, res)
}

// cleanAli checks an order that came back from the browser.
func cleanAli(o track.AliOrder) (track.AliOrder, bool) {
	o.Order = strings.TrimSpace(o.Order)
	o.Number = track.Normalize(o.Number)
	if o.Order != "" && !aliOrderNumber.MatchString(o.Order) {
		return o, false
	}
	if o.Number != "" && (!track.ValidNumber(o.Number) || o.Number == o.Order) {
		o.Number = ""
	}
	if o.Order == "" && o.Number == "" {
		return o, false
	}
	// AliExpress's parcels travel with Cainiao, whatever the number looks like
	o.Carrier = ""
	if o.Number != "" {
		o.Carrier = "cainiao"
	}
	if o.State != "completed" && o.State != "cancelled" && o.State != "delivered" && o.State != "ended" {
		o.State = ""
	}
	if o.OrderedOn != "" && !validDate(o.OrderedOn) {
		o.OrderedOn = ""
	}
	if o.Price != nil && *o.Price < 0 {
		o.Price = nil
	}
	o.Currency = cleanCurrency(o.Currency)
	o.Title = strings.TrimSpace(track.Clip(o.Title, 200))
	o.Store = strings.TrimSpace(track.Clip(o.Store, 120))
	o.Service = strings.TrimSpace(track.Clip(o.Service, 120))
	if o.Packages < 2 || o.Packages > 20 || o.Package < 1 || o.Package > o.Packages {
		o.Package, o.Packages = 0, 0
	}
	var evs []track.AliEvent
	for _, e := range o.Events {
		t := track.ParseTime(e.At)
		e.Text, e.Place = strings.TrimSpace(track.Clip(e.Text, 300)), strings.TrimSpace(track.Clip(e.Place, 120))
		if t.IsZero() || msTime(t.UnixMilli()).IsZero() || e.Text == "" || len(evs) >= 40 {
			continue
		}
		e.At = t.UTC().Format(time.RFC3339)
		evs = append(evs, e)
	}
	o.Events = evs
	var parts []track.AliPart
	for _, q := range o.Parts {
		q.Order = strings.TrimSpace(q.Order)
		if !aliOrderNumber.MatchString(q.Order) || len(parts) >= 20 {
			continue
		}
		q.Title, q.Store, q.Currency = strings.TrimSpace(track.Clip(q.Title, 200)), strings.TrimSpace(track.Clip(q.Store, 120)), cleanCurrency(q.Currency)
		if q.Price != nil && *q.Price < 0 {
			q.Price = nil
		}
		parts = append(parts, q)
	}
	o.Parts = nil
	if len(parts) > 1 {
		o.Parts = parts
	}
	var items []track.AliItem
	for _, it := range o.Items {
		it.Order, it.Title = strings.TrimSpace(it.Order), strings.TrimSpace(track.Clip(it.Title, 300))
		if it.Title == "" || it.Order != "" && !aliOrderNumber.MatchString(it.Order) || len(items) >= 100 {
			continue
		}
		it.Store, it.Variant, it.Currency = strings.TrimSpace(track.Clip(it.Store, 120)), strings.TrimSpace(track.Clip(it.Variant, 200)), cleanCurrency(it.Currency)
		it.Image, it.URL = safeLink(it.Image), safeLink(it.URL)
		if it.Quantity < 1 || it.Quantity > 10000 {
			it.Quantity = 1
		}
		if it.Price != nil && *it.Price < 0 {
			it.Price = nil
		}
		items = append(items, it)
	}
	o.Items = items
	return o, true
}

// aliNoNumber is what a parcel says while AliExpress has no tracking
// number for its order.
const aliNoNumber = "AliExpress has no tracking number for it yet"

// aliPlanner works out what importing a set of orders would do: which
// parcel each one already is, and what the carrier says about the new ones.
type aliPlanner struct {
	s       *Server
	ctx     context.Context
	uid     int64
	st      store.Settings
	numbers map[string]bool           // every tracking number in the set
	claimed map[int64]bool            // parcels an order of the set already is
	byOrder map[string][]store.Parcel // the person's parcels per order number
	carrier map[string]*track.Result  // what the carrier says, per new tracking number
}

func (s *Server) newAliPlanner(ctx context.Context, uid int64, st store.Settings, orders []track.AliOrder) *aliPlanner {
	pl := &aliPlanner{s: s, ctx: ctx, uid: uid, st: st, numbers: map[string]bool{}, claimed: map[int64]bool{}, byOrder: map[string][]store.Parcel{}, carrier: map[string]*track.Result{}}
	var ask []string
	for _, o := range orders {
		if o.Number == "" {
			continue
		}
		pl.numbers[o.Number] = true
		if _, err := s.store.ParcelByNumber(ctx, uid, o.Number); err != nil {
			ask = append(ask, o.Number)
		}
	}
	// the carrier's word on the parcels not followed yet: one that already
	// arrived is offered as arrived, not as on its way
	if st.TrackCainiao && s.cainiao != nil && len(ask) > 0 {
		cctx, cancel := context.WithTimeout(ctx, 25*time.Second)
		got, err := s.cainiao.Get(cctx, ask)
		cancel()
		if err != nil {
			s.log.Debug("aliexpress: asking the carrier", "err", err)
		}
		for n, r := range got {
			if r != nil {
				pl.carrier[n] = r
			}
		}
	}
	return pl
}

func (pl *aliPlanner) parcelsOf(order string) []store.Parcel {
	if order == "" {
		return nil
	}
	if ps, ok := pl.byOrder[order]; ok {
		return ps
	}
	ps, _ := pl.s.store.ParcelsByOrder(pl.ctx, pl.uid, order)
	pl.byOrder[order] = ps
	return ps
}

// parcel is the parcel an order already is: the one with its tracking
// number, else a parcel of its order that no other package of the set is
// (first one still waiting for a number).
func (pl *aliPlanner) parcel(o track.AliOrder) *store.Parcel {
	if o.Number != "" {
		if p, err := pl.s.store.ParcelByNumber(pl.ctx, pl.uid, o.Number); err == nil {
			pl.claimed[p.ID] = true
			return p
		}
	}
	var other *store.Parcel
	var ps []store.Parcel
	for _, q := range track.AliParts(o) {
		ps = append(ps, pl.parcelsOf(q.Order)...)
	}
	if len(ps) == 0 {
		ps = pl.parcelsOf(o.Order)
	}
	for i := range ps {
		p := &ps[i]
		if pl.claimed[p.ID] || p.TrackingNumber != "" && pl.numbers[p.TrackingNumber] {
			continue
		}
		if p.TrackingNumber == "" {
			pl.claimed[p.ID] = true
			return p
		}
		if other == nil {
			other = p
		}
	}
	if other != nil {
		pl.claimed[other.ID] = true
	}
	return other
}

// wantsPrices: an order of the set holds several lines whose prices after
// coupons neither the order nor its parcel knows yet.
func (pl *aliPlanner) wantsPrices(o track.AliOrder, p *store.Parcel) bool {
	lines := map[string]int{}
	for _, it := range o.Items {
		if it.Paid != nil {
			return false
		}
		lines[it.Order]++
	}
	known := map[string]bool{}
	if p != nil {
		items, _ := pl.s.store.ListItems(pl.ctx, pl.uid, p.ID)
		for _, it := range items {
			known[it.Order] = known[it.Order] || it.LinePaid != nil
		}
	}
	for order, n := range lines {
		if n >= 2 && !known[order] {
			return true
		}
	}
	return false
}

// plan says what importing an order would do.
func (pl *aliPlanner) plan(o track.AliOrder) aliView {
	v := aliView{AliOrder: o, URL: track.AliExpressURL(o.Order)}
	if o.Number != "" {
		v.CarrierName = firstNonEmpty(o.Service, track.Name("cainiao"))
	}
	p := pl.parcel(o)
	// AliExpress is asked only about orders that may still be on their way
	// (and parcels still waiting for a number): each question is a request
	// to AliExpress, and asking about every order that is long over, at
	// every click, gets a person throttled
	if o.Order != "" && o.Number == "" && !o.Checked && (p == nil && o.State == "" || p != nil && p.TrackingNumber == "" && p.Active()) {
		v.WantsTracking = true
	}
	v.WantsPrices = pl.wantsPrices(o, p)
	refused := ""
	if o.Number == "" && o.TrackError != "" {
		refused = "AliExpress gave no tracking number (" + o.TrackError + ")"
	}
	if p != nil {
		v.ParcelID, v.ParcelTitle = &p.ID, p.Title
		cp := *p
		if changes := pl.s.aliChanges(pl.ctx, pl.uid, &cp, o); len(changes) > 0 {
			v.Action, v.Tick, v.Why = "update", true, strings.Join(changes, ", ")
			// a number for a parcel waiting for one, or only what is in it
			// (its items, what each cost): applied without asking again
			v.Fills = p.Active() && (p.TrackingNumber == "" && cp.TrackingNumber != "" || len(changes) == 1 && changes[0] == "what is in it")
		} else {
			v.Action, v.Why = "same", firstNonEmpty(refused, "Already followed")
		}
		return v
	}
	v.Action = "add"
	switch o.State {
	case "completed":
		v.Why = "Completed on AliExpress"
		return v
	case "delivered":
		v.Why = "Already delivered"
		return v
	case "cancelled":
		v.Why = "Cancelled on AliExpress"
		return v
	case "ended":
		if o.Number == "" {
			// over: never shipped when AliExpress was asked and has no
			// number for it; not asked, it may as well have come
			v.Why = map[bool]string{true: "Order closed on AliExpress", false: "Order over on AliExpress"}[o.Checked]
			return v
		}
		v.Why = "Completed on AliExpress"
		return v
	}
	if o.Number == "" {
		// no number: all that can be told is how long ago it was ordered
		v.Tick = daysSince(o.OrderedOn) >= 0 && daysSince(o.OrderedOn) <= 30
		v.Why = "No tracking number yet"
		if !o.Checked {
			v.Why = firstNonEmpty(refused, "No tracking number on this page")
		}
		return v
	}
	if r := pl.carrier[o.Number]; r != nil && r.Found {
		v.Status, v.StatusText, v.StatusAt = r.Status, r.Text, r.At
		if track.Final(r.Status) {
			v.Why = map[string]string{track.StatusDelivered: "Already delivered", track.StatusReturned: "Sent back"}[r.Status]
			if v.Why == "" {
				v.Why = "Tracking ended"
			}
			return v
		}
		// news that stopped long ago: Cainiao's Economy tracking ends at
		// the hand-over to the destination's post, so a parcel that came
		// months ago still reads "on its way" there
		if t := track.ParseTime(r.At); !t.IsZero() && time.Since(t) > aliQuiet {
			v.Why = "No news since " + t.In(time.Local).Format("2 Jan 2006")
			return v
		}
		v.Tick, v.Why = true, "On its way"
		return v
	}
	// the carrier knows nothing (or was not asked): a number with old news,
	// or none on an old order, is a parcel that came long ago
	last := time.Time{}
	for _, e := range o.Events {
		if t := track.ParseTime(e.At); t.After(last) {
			last = t
		}
	}
	switch {
	case !last.IsZero() && time.Since(last) > aliQuiet, last.IsZero() && daysSince(o.OrderedOn) > 90:
		v.Why = "No news for a long time"
	default:
		v.Tick, v.Why = true, "Has a tracking number"
	}
	return v
}

// daysSince is how many days ago a YYYY-MM-DD day was, -1 when it is none.
func daysSince(day string) int {
	t, err := time.ParseInLocation("2006-01-02", day, time.Local)
	if day == "" || err != nil {
		return -1
	}
	return int(time.Since(t).Hours() / 24)
}

// aliChanges copies onto p what the order adds to it and says what that is
// in a few words; nothing when the order adds nothing.
func (s *Server) aliChanges(ctx context.Context, uid int64, p *store.Parcel, o track.AliOrder) []string {
	var out []string
	if p.TrackingNumber == "" && o.Number != "" {
		if other, err := s.store.ParcelByNumber(ctx, uid, o.Number); err != nil || other.ID == p.ID {
			p.TrackingNumber, p.Carrier = o.Number, "cainiao"
			p.ProviderRef, p.CheckError, p.NextCheckAt = "", "", ""
			if p.Status == track.StatusPending && p.StatusText == aliNoNumber {
				// the placeholder is no longer true; the carrier's news follows
				p.StatusText = "Has a tracking number, waiting for the carrier's first news"
			}
			out = append(out, "tracking number "+o.Number)
		}
	}
	if p.OrderNumber == "" && o.Order != "" {
		p.OrderNumber = o.Order
	}
	if p.Shop == "" {
		p.Shop = aliShop
	}
	if o.Title != "" && (p.Title == "Parcel" || p.Title == defaultTitle(store.Parcel{Shop: p.Shop}) || p.Title == defaultTitle(store.Parcel{Carrier: p.Carrier})) && p.Title != o.Title {
		p.Title = o.Title
		out = append(out, "its name")
	}
	if p.Price == nil && o.Price != nil && o.Package <= 1 {
		p.Price = o.Price
		if o.Currency != "" {
			p.Currency = o.Currency
		}
		out = append(out, "the price")
	}
	if p.OrderedOn == "" && o.OrderedOn != "" {
		p.OrderedOn = o.OrderedOn
	}
	if s.aliNews(ctx, uid, p, o) {
		out = append(out, "new steps")
	}
	// what the parcel holds, item by item, per order
	held := map[string]bool{}
	items, _ := s.store.ListItems(ctx, uid, p.ID)
	for _, it := range items {
		held[it.Order] = true
	}
	_, newItems := aliItemsNow(items, o)
	// the contents Parcels wrote into the notes before they had a place of
	// their own go; notes the person wrote stay as they are
	if aliOwnNotes(p.Notes) {
		p.Notes = ""
		newItems = true
	}
	// orders sent in the same package that the parcel does not hold yet
	missing := []string{}
	if parts := o.Parts; len(parts) > 1 {
		for _, q := range parts {
			if q.Order != p.OrderNumber && !held[q.Order] && !strings.Contains(p.Notes, q.Order) {
				missing = append(missing, q.Order)
			}
		}
		if len(missing) > 0 {
			// a name Parcels gave becomes the name of everything in it
			for _, q := range parts {
				if q.Title != "" && p.Title == q.Title && o.Title != "" {
					p.Title = o.Title
					break
				}
			}
			out = append(out, fmt.Sprintf("%s sent in the same package (%s)", map[bool]string{true: "the order", false: "the orders"}[len(missing) == 1], strings.Join(missing, ", ")))
		}
		// a package of several orders costs what they cost together: the
		// price of its own order (what it was added with) becomes the sum
		for _, q := range parts {
			if q.Order == p.OrderNumber && o.Price != nil && p.Price != nil && q.Price != nil && *p.Price == *q.Price && *o.Price != *p.Price && o.Currency == q.Currency {
				p.Price = o.Price
				if len(missing) == 0 {
					out = append(out, "the price of everything in it")
				}
				break
			}
		}
	}
	if newItems && len(missing) == 0 {
		out = append(out, "what is in it")
	}
	// AliExpress says the order is done: the parcel arrived. Its own codes
	// say so, not words; nobody is told it "was delivered" months late.
	state := o.State
	if state == "ended" && p.TrackingNumber != "" {
		state = "completed"
	}
	if (state == "cancelled" || state == "ended") && p.Active() && !p.Archived {
		// over without ever being shipped: out of the list, kept in the archive
		p.Archived, p.StatusText = true, "Order closed on AliExpress"
		out = append(out, "closes it: the order ended on AliExpress without a tracking number")
	}
	if (state == "completed" || state == "delivered") && p.Active() {
		p.Status, p.StatusText = track.StatusDelivered, aliDoneText[state]
		p.StatusAt = firstNonEmpty(aliLatest(o), p.StatusAt, time.Now().UTC().Format(time.RFC3339))
		p.DeliveredAt = p.StatusAt
		p.ExpectedOn, p.ExpectedUntil = "", ""
		out = append(out, "marks it arrived")
	}
	return out
}

// aliNews reports whether AliExpress shows steps newer than the parcel's
// latest, for a parcel no carrier has told anything about.
func (s *Server) aliNews(ctx context.Context, uid int64, p *store.Parcel, o track.AliOrder) bool {
	if len(o.Events) == 0 || !p.Active() || s.carrierSpoke(ctx, uid, p.ID) {
		return false
	}
	cur := track.ParseTime(p.StatusAt)
	for _, e := range o.Events {
		if track.ParseTime(e.At).After(cur) {
			return true
		}
	}
	return false
}

// carrierSpoke reports whether a tracking service has given the parcel a step.
func (s *Server) carrierSpoke(ctx context.Context, uid, id int64) bool {
	evs, _ := s.store.ListEvents(ctx, uid, id)
	for _, e := range evs {
		if e.Source == "cainiao" || e.Source == "17track" {
			return true
		}
	}
	return false
}

// aliSteps adds AliExpress's own steps to a parcel no carrier has told
// anything about, so its journey is not empty; nobody is notified.
func (s *Server) aliSteps(ctx context.Context, uid int64, p *store.Parcel, o track.AliOrder) bool {
	if len(o.Events) == 0 || s.carrierSpoke(ctx, uid, p.ID) {
		return false
	}
	evs := make([]track.Event, 0, len(o.Events))
	var latest track.Event
	for _, e := range o.Events {
		ev := track.Event{At: e.At, Status: track.StatusInTransit, Description: e.Text, Location: e.Place}
		evs = append(evs, ev)
		if latest.At == "" || track.ParseTime(ev.At).After(track.ParseTime(latest.At)) {
			latest = ev
		}
	}
	fresh, err := s.addEvents(ctx, uid, p, "aliexpress", evs)
	if err != nil || len(fresh) == 0 {
		return false
	}
	if p.Active() && s.takeLatest(p, latest) {
		_ = s.store.UpdateParcel(ctx, uid, p)
	}
	return true
}

// aliAdd adds an order as a parcel. arrived is the carrier's word on it
// when it has one: a parcel that already came is added as arrived, with
// its journey, and nobody is told it "was delivered" months late.
func (s *Server) aliAdd(ctx context.Context, uid int64, st store.Settings, o track.AliOrder, said *track.Result) (*store.Parcel, error) {
	p := store.Parcel{Title: o.Title, TrackingNumber: o.Number, Carrier: o.Carrier, Direction: "in", Shop: aliShop, OrderNumber: o.Order, OrderedOn: o.OrderedOn,
		Price: o.Price, Currency: firstNonEmpty(o.Currency, st.Currency), Status: track.StatusPending, Source: "aliexpress", ExternalID: o.Order}
	if p.Title == "" {
		p.Title = "Order from " + aliShop
	}
	if o.Packages > 1 {
		p.Title = fmt.Sprintf("%s (package %d of %d)", p.Title, o.Package, o.Packages)
	}
	// an order's price is counted once, on its first package
	if o.Package > 1 {
		p.Price = nil
	}
	if o.Order != "" {
		if _, err := s.store.ParcelByExternal(ctx, uid, "aliexpress", o.Order); err == nil {
			p.ExternalID = o.Order + "/" + firstNonEmpty(o.Number, fmt.Sprint(time.Now().UnixNano()))
		}
	}
	// the notes are the person's: what is in it shows as its contents
	now := time.Now().UTC().Format(time.RFC3339)
	final := said != nil && said.Found && track.Final(said.Status)
	if o.State == "ended" && o.Number != "" {
		o.State = "completed"
	}
	done := !final && (o.State == "completed" || o.State == "delivered")
	if o.State == "cancelled" || o.State == "ended" {
		p.Archived, p.StatusText = true, "Order closed on AliExpress"
	}
	switch {
	case final:
		p.Status, p.StatusText, p.Location, p.StatusAt = said.Status, said.Text, said.Location, firstNonEmpty(said.At, now)
		if said.Status == track.StatusDelivered {
			p.DeliveredAt = p.StatusAt
		}
	case done:
		// the latest moment anyone knows of; the carrier's last news when there is some
		at := aliLatest(o)
		if said != nil && said.Found && track.ParseTime(said.At).After(track.ParseTime(at)) {
			at = said.At
		}
		p.Status, p.StatusText, p.StatusAt = track.StatusDelivered, aliDoneText[o.State], firstNonEmpty(at, now)
		p.DeliveredAt = p.StatusAt
	case o.Number == "":
		p.StatusText, p.StatusAt = aliNoNumber, now
	}
	created, err := s.createParcel(ctx, uid, &p, st)
	if errors.Is(err, store.ErrConflict) && p.TrackingNumber != "" {
		// the number is followed in a parcel without this order: add the order without it
		p.TrackingNumber, p.Carrier = "", ""
		created, err = s.createParcel(ctx, uid, &p, st)
	}
	if err != nil {
		return nil, err
	}
	if o.OrderedOn != "" {
		// AliExpress gives the day, not the hour: noon keeps it on that day everywhere
		if t, err := time.ParseInLocation("2006-01-02", o.OrderedOn, time.Local); err == nil {
			desc := "Ordered on AliExpress"
			if o.Order != "" {
				desc = fmt.Sprintf("Ordered on AliExpress (order %s)", o.Order)
			}
			_, _ = s.addEvents(ctx, uid, created, "aliexpress", []track.Event{{At: t.Add(12 * time.Hour).UTC().Format(time.RFC3339), Status: track.StatusPending, Description: desc}})
		}
	}
	s.aliFold(ctx, uid, created, o)
	if err := s.store.SetOrderItems(ctx, uid, created.ID, aliItems(o)); err != nil {
		s.log.Debug("aliexpress: items", "parcel", created.ID, "err", err)
	}
	switch {
	case final, done && said != nil && said.Found:
		_, _ = s.addEvents(ctx, uid, created, "cainiao", said.Events)
	case said == nil || !said.Found:
		s.aliSteps(ctx, uid, created, o)
	}
	return created, nil
}

// aliUpdate brings a parcel up to date with its order; it reports whether
// anything changed.
func (s *Server) aliUpdate(ctx context.Context, uid int64, st store.Settings, p *store.Parcel, o track.AliOrder) bool {
	before := *p
	if len(s.aliChanges(ctx, uid, p, o)) == 0 {
		return false
	}
	p.Provider = s.providerFor(st, *p)
	if err := s.store.UpdateParcel(ctx, uid, p); err != nil {
		s.log.Debug("aliexpress: update", "parcel", p.ID, "err", err)
		return false
	}
	s.aliSteps(ctx, uid, p, o)
	s.aliFold(ctx, uid, p, o)
	have, _ := s.store.ListItems(ctx, uid, p.ID)
	keep, _ := aliItemsNow(have, o)
	if err := s.store.SetOrderItems(ctx, uid, p.ID, keep); err != nil {
		s.log.Debug("aliexpress: items", "parcel", p.ID, "err", err)
	}
	if p.TrackingNumber != before.TrackingNumber && p.Provider != "" {
		s.checkSoon(uid, p.ID)
	}
	return true
}

func firstN(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

var aliDoneText = map[string]string{"completed": "Completed on AliExpress", "delivered": "Delivered (AliExpress)"}

// aliLatest is the moment of an order's latest AliExpress step, "" without one.
func aliLatest(o track.AliOrder) string {
	var last time.Time
	for _, e := range o.Events {
		if t := track.ParseTime(e.At); t.After(last) {
			last = t
		}
	}
	if last.IsZero() {
		return ""
	}
	return last.UTC().Format(time.RFC3339)
}

// aliOwnNotes reports whether notes are only what Parcels wrote into them
// before 0.5.6 (store, shipping service, orders sent together), so they
// may be cleared: Parcels no longer writes notes.
func aliOwnNotes(notes string) bool {
	if !strings.Contains(notes, "AliExpress store: ") && !strings.Contains(notes, "Shipped with: ") && !strings.Contains(notes, "In this package: ") {
		return false
	}
	for _, l := range strings.Split(notes, "\n") {
		if l != "" && !strings.HasPrefix(l, "AliExpress store: ") && !strings.HasPrefix(l, "Shipped with: ") && !strings.HasPrefix(l, "In this package: ") && !strings.HasPrefix(l, "• ") {
			return false
		}
	}
	return true
}

// aliFold moves the orders of a package that waited in parcels of their
// own (no tracking number yet) into the package's parcel: those parcels
// leave the list and are kept in the archive, saying where they went.
func (s *Server) aliFold(ctx context.Context, uid int64, keep *store.Parcel, o track.AliOrder) {
	if len(o.Parts) < 2 {
		return
	}
	for _, q := range o.Parts {
		ps, _ := s.store.ParcelsByOrder(ctx, uid, q.Order)
		for i := range ps {
			x := &ps[i]
			if x.ID == keep.ID || x.TrackingNumber != "" || !x.Active() || x.Archived || x.Source != "aliexpress" {
				continue
			}
			x.Archived, x.StatusText = true, "Sent together with other orders: see "+keep.Title
			if err := s.store.UpdateParcel(ctx, uid, x); err != nil {
				s.log.Debug("aliexpress: fold", "parcel", x.ID, "err", err)
			}
		}
	}
}

// safeLink is a web address to show or link to: https only (AliExpress
// writes them as "//host/…"), nothing else.
func safeLink(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "//") {
		s = "https:" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" || u.Host == "" || len(s) > 1000 {
		return ""
	}
	return u.String()
}

// aliItemsNow are the items to write for an order into a parcel that
// holds have, and whether that says something new. The order's lines
// replace what the parcel holds of it; a pasted page (no lines) only adds
// orders it does not hold yet, so pictures and links are never lost; a
// shipping service once known stays.
func aliItemsNow(have []store.Item, o track.AliOrder) ([]store.Item, bool) {
	held := map[string][]store.Item{}
	service := map[string]string{}
	paid := map[string]bool{}
	linePaid := map[string]bool{}
	for _, it := range have {
		linePaid[it.Order] = linePaid[it.Order] || it.LinePaid != nil
		held[it.Order] = append(held[it.Order], it)
		if it.Service != "" {
			service[it.Order] = it.Service
		}
		paid[it.Order] = paid[it.Order] || it.Paid != nil
	}
	var out []store.Item
	changed := false
	done := map[string]bool{}
	for _, it := range aliItems(o) {
		was, holds := held[it.Order]
		switch {
		case !holds:
			changed = true
		case it.Service != "" && it.Service != service[it.Order]:
			changed = true
		case it.Paid != nil && !paid[it.Order] && len(o.Items) > 0:
			// what the order cost, for items kept before it was
			changed = true
		case it.LinePaid != nil && !linePaid[it.Order] && len(o.Items) > 0:
			// what each line cost, newly told
			changed = true
		}
		if it.Service == "" {
			it.Service = service[it.Order]
		}
		if it.LinePaid == nil {
			for _, h := range was {
				if h.Title == it.Title && h.Variant == it.Variant && h.LinePaid != nil {
					it.LinePaid = h.LinePaid
					break
				}
			}
		}
		if holds && len(o.Items) == 0 {
			// what a pasted page knows is less than what the parcel holds
			if done[it.Order] {
				continue
			}
			done[it.Order] = true
			for _, h := range was {
				h.Service = it.Service
				out = append(out, h)
			}
			continue
		}
		out = append(out, it)
	}
	return out, changed
}

// aliItems are an order's items as the parcel keeps them.
// Without the lines (a pasted page), each order is one item: its name,
// store and price.
func aliItems(o track.AliOrder) []store.Item {
	out := make([]store.Item, 0, len(o.Items))
	paid := map[string]track.AliPart{}
	for _, q := range track.AliParts(o) {
		paid[q.Order] = q
	}
	for _, it := range o.Items {
		x := store.Item{Order: it.Order, Store: it.Store, Title: it.Title, Variant: it.Variant, Quantity: it.Quantity, Price: it.Price, Currency: it.Currency, Image: it.Image, URL: it.URL, Service: o.Service, LinePaid: it.Paid}
		if q, ok := paid[it.Order]; ok && q.Price != nil && (it.Currency == "" || q.Currency == "" || it.Currency == q.Currency) {
			v := *q.Price
			x.Paid = &v
		}
		out = append(out, x)
	}
	if len(out) == 0 {
		for _, q := range track.AliParts(o) {
			if q.Title != "" {
				out = append(out, store.Item{Order: q.Order, Store: q.Store, Title: q.Title, Quantity: 1, Price: q.Price, Currency: q.Currency, Service: o.Service})
			}
		}
		if len(o.Parts) < 2 && len(out) == 1 && o.Package > 1 {
			out[0].Price = nil // the order's price is on its first package
		}
	}
	return out
}
