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
// so the person brings the page they already see: the bookmarklet on
// AliExpress (one click on "My orders" or an order's tracking page) or the
// page copied and pasted. Parcels reads the orders on it, shows what it
// would do — add the new ones, give known ones their tracking number, mark
// finished ones delivered — and does it once the person says so. Orders
// come in by their order number, so reading the same page again only adds
// what is new; a shipping email that names the order later fills in its
// tracking number (mailscan.go).

const aliShop = "AliExpress"

var aliOrderNumber = regexp.MustCompile(`^\d{10,20}$`)

// aliView is one order on the page and what importing it would do.
type aliView struct {
	track.AliOrder
	CarrierName string `json:"carrier_name"`
	Action      string `json:"action"` // add | update | same | skip
	Why         string `json:"why"`
	ParcelID    *int64 `json:"parcel_id"`
	ParcelTitle string `json:"parcel_title"`
	URL         string `json:"url"`
	// shipped, and neither the page nor Parcels has its tracking number:
	// the bookmarklet looks it up on the order's tracking page
	WantsTracking bool   `json:"wants_tracking"`
	TrackingURL   string `json:"tracking_url"`
}

// handleAliRead reads the orders on an AliExpress page and says what would
// happen to each; nothing is saved.
func (s *Server) handleAliRead(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := actorID(ctx)
	var in struct {
		Text  string   `json:"text"`
		URL   string   `json:"url"`
		Cards []string `json:"cards"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	in.Text = firstN(in.Text, 1<<20)
	if len(in.Cards) > 500 {
		in.Cards = in.Cards[:500]
	}
	for i := range in.Cards {
		in.Cards[i] = firstN(in.Cards[i], 20000)
	}
	orders := track.ReadAliExpress(in.Text, firstN(in.URL, 2000), in.Cards)
	out := make([]aliView, 0, len(orders))
	for _, o := range orders {
		out = append(out, s.aliPlan(ctx, uid, o))
	}
	// what arrived, so a page that gives nothing can be told apart: no text
	// at all (the bookmarklet never ran on the orders page), text without
	// order numbers, or order numbers Parcels could not read
	seen := map[string]any{"chars": len(in.Text), "cards": len(in.Cards), "numbers": len(track.AliBareIDs(in.Text + "\n" + strings.Join(in.Cards, "\n"))), "page": ""}
	if u, err := url.Parse(in.URL); err == nil && u.Host != "" {
		seen["page"] = u.Host + u.Path
	}
	writeJSON(w, http.StatusOK, map[string]any{"orders": out, "seen": seen})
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
	for _, o := range in.Orders {
		o, ok := cleanAli(o)
		if !ok {
			res.Skipped++
			continue
		}
		v := s.aliPlan(ctx, uid, o)
		switch v.Action {
		case "add":
			p, err := s.aliAdd(ctx, uid, st, o)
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
		case "same":
			res.Unchanged++
		default:
			res.Skipped++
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
	if o.Number != "" && !track.ValidNumber(o.Number) {
		o.Number, o.Carrier = "", ""
	}
	if o.Order == "" && o.Number == "" {
		return o, false
	}
	if o.Carrier != "" {
		if _, ok := track.Lookup(o.Carrier); !ok {
			o.Carrier = ""
		}
	}
	if o.Number != "" && o.Carrier == "" {
		o.Carrier = firstNonEmpty(track.Detect(o.Number), "cainiao")
	}
	if o.Status != "" && !track.ValidStatus(o.Status) {
		o.Status = ""
	}
	if o.OrderedOn != "" && !validDate(o.OrderedOn) {
		o.OrderedOn = ""
	}
	if o.Price != nil && *o.Price < 0 {
		o.Price = nil
	}
	o.Currency = cleanCurrency(o.Currency)
	o.Title = strings.TrimSpace(firstN(o.Title, 200))
	o.Store = strings.TrimSpace(firstN(o.Store, 120))
	o.State = strings.TrimSpace(firstN(o.State, 60))
	return o, true
}

// aliParcel is the parcel an order already is: by its order number, else
// by its tracking number.
func (s *Server) aliParcel(ctx context.Context, uid int64, o track.AliOrder) *store.Parcel {
	if o.Order != "" {
		if p, err := s.store.ParcelByOrder(ctx, uid, o.Order, false); err == nil {
			return p
		}
	}
	if o.Number != "" {
		if p, err := s.store.ParcelByNumber(ctx, uid, o.Number); err == nil {
			return p
		}
	}
	return nil
}

// aliPlan says what importing an order would do.
func (s *Server) aliPlan(ctx context.Context, uid int64, o track.AliOrder) aliView {
	v := aliView{AliOrder: o, CarrierName: track.Name(o.Carrier), URL: track.AliExpressURL(o.Order)}
	if o.Carrier == "" {
		v.CarrierName = ""
	}
	p := s.aliParcel(ctx, uid, o)
	if o.Order != "" && o.Number == "" && !o.Closed && o.Status == track.StatusInTransit && (p == nil || p.TrackingNumber == "" && p.Active()) {
		v.WantsTracking, v.TrackingURL = true, track.AliExpressTrackingURL(o.Order)
	}
	if p != nil {
		v.ParcelID, v.ParcelTitle = &p.ID, p.Title
		cp := *p
		if changes := s.aliChanges(ctx, uid, &cp, o); len(changes) > 0 {
			v.Action, v.Why = "update", strings.Join(changes, ", ")
		} else {
			v.Action, v.Why = "same", "Already followed"
		}
		return v
	}
	switch {
	case o.Closed:
		v.Action, v.Why = "skip", "Closed or not paid"
	case o.Status == track.StatusDelivered:
		v.Action, v.Why = "skip", "Already finished"
	case o.Number != "":
		v.Action, v.Why = "add", "On its way"
	case o.Status == track.StatusInTransit:
		v.Action, v.Why = "add", "Shipped, no tracking number on this page"
	default:
		v.Action, v.Why = "add", "Not shipped yet"
	}
	return v
}

// aliChanges copies onto p what the order adds to it and says what that is
// in a few words; nothing when the order adds nothing.
func (s *Server) aliChanges(ctx context.Context, uid int64, p *store.Parcel, o track.AliOrder) []string {
	var out []string
	if p.TrackingNumber == "" && o.Number != "" {
		if other, err := s.store.ParcelByNumber(ctx, uid, o.Number); err != nil || other.ID == p.ID {
			p.TrackingNumber, p.Carrier = o.Number, firstNonEmpty(o.Carrier, track.Detect(o.Number))
			p.ProviderRef, p.CheckError, p.NextCheckAt = "", "", ""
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
	if p.Price == nil && o.Price != nil {
		p.Price = o.Price
		if o.Currency != "" {
			p.Currency = o.Currency
		}
		out = append(out, "the price")
	}
	if p.OrderedOn == "" && o.OrderedOn != "" {
		p.OrderedOn = o.OrderedOn
	}
	now := time.Now().UTC().Format(time.RFC3339)
	switch {
	case o.Status == track.StatusDelivered && p.Active() && p.Direction == "in":
		p.Status, p.StatusText, p.StatusAt = track.StatusDelivered, "AliExpress: "+firstNonEmpty(o.State, "order completed"), now
		if p.DeliveredAt == "" {
			p.DeliveredAt = now
		}
		out = append(out, "delivered")
	case o.Closed && p.Active() && p.TrackingNumber == "" && p.Status == track.StatusPending:
		p.Archived = true
		p.StatusText = "AliExpress: " + firstNonEmpty(o.State, "order closed")
		out = append(out, "closed on AliExpress")
	case o.Status == track.StatusInTransit && p.Status == track.StatusPending && p.Provider == "" && p.CheckedAt == "":
		p.Status, p.StatusText, p.StatusAt = track.StatusInTransit, "AliExpress: "+firstNonEmpty(o.State, "shipped"), now
		out = append(out, "shipped")
	}
	return out
}

// aliAdd adds an order as a parcel.
func (s *Server) aliAdd(ctx context.Context, uid int64, st store.Settings, o track.AliOrder) (*store.Parcel, error) {
	p := store.Parcel{Title: o.Title, TrackingNumber: o.Number, Carrier: o.Carrier, Direction: "in", Shop: aliShop, OrderNumber: o.Order, OrderedOn: o.OrderedOn,
		Price: o.Price, Currency: firstNonEmpty(o.Currency, st.Currency), Status: track.StatusPending, Source: "aliexpress", ExternalID: o.Order}
	if p.Title == "" {
		p.Title = "Order from " + aliShop
	}
	if o.Store != "" {
		p.Notes = "AliExpress store: " + o.Store
	}
	now := time.Now().UTC().Format(time.RFC3339)
	switch {
	case o.Number != "":
		// the tracking service says where it is
	case o.Status == track.StatusInTransit:
		p.Status, p.StatusText, p.StatusAt = track.StatusInTransit, "AliExpress: "+firstNonEmpty(o.State, "shipped")+" — no tracking number yet", now
	default:
		p.StatusText, p.StatusAt = "AliExpress: "+firstNonEmpty(o.State, "not shipped yet")+" — waiting for a tracking number", now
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
	at := now
	if o.OrderedOn != "" {
		if t, err := time.ParseInLocation("2006-01-02", o.OrderedOn, time.Local); err == nil {
			at = t.Add(12 * time.Hour).UTC().Format(time.RFC3339)
		}
	}
	desc := "Ordered on AliExpress"
	if o.Order != "" {
		desc = fmt.Sprintf("Ordered on AliExpress (order %s)", o.Order)
	}
	_, _ = s.addEvents(ctx, uid, created, "aliexpress", []track.Event{{At: at, Status: track.StatusPending, Description: desc}})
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
	if p.Status != before.Status {
		_, _ = s.addEvents(ctx, uid, p, "aliexpress", []track.Event{{At: p.StatusAt, Status: p.Status, Description: p.StatusText}})
		s.afterStatus(ctx, uid, before, p, "aliexpress")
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
