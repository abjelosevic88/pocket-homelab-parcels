package server

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	core "github.com/abjelosevic88/pocket-homelab-core/sdk"
	"github.com/abjelosevic88/pocket-homelab-parcels/internal/store"
	"github.com/abjelosevic88/pocket-homelab-parcels/internal/track"
)

// What waits for the person in Parcels, for one list across the apps (Pocket
// Hub's "Needs you"; the Waiting capability in links.go). Three piles, each
// the app's own:
//
//	email    shipping emails found in Pocket Mail that wait for Add or Ignore
//	         (Found in your email; the summary's emails_to_check)
//	pickup   parcels waiting at a pick-up point (the summary's pickup)
//	problem  parcels with a problem or no news for a while (the summary's
//	         problems)
//
// Only the person's own: a parcel someone shares with them is the owner's to
// settle. A decision is one of the app's own buttons, done by the function
// the button uses.
const (
	waitEmail   = "email"
	waitPickup  = "pickup"
	waitProblem = "problem"
)

// waitingKind is the kind a parcel waits as, "" when it does not wait.
func waitingKind(v parcelView) string {
	if !v.Active() {
		return ""
	}
	switch summaryPile(v) {
	case "pickup":
		return waitPickup
	case "problems":
		return waitProblem
	}
	return ""
}

// utcTime is a kept time as RFC 3339 in UTC, "" when it is not a time.
func utcTime(at string) string {
	t := track.ParseTime(at)
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

// findItem is a shipping email as its row in Found in your email shows it:
// what is coming, who sent the email and when, and the lines read from it.
func findItem(f store.Find, now time.Time) core.WaitingItem {
	title := firstNonEmpty(f.Title, f.Subject, "Shipping email")
	day := ""
	if at := track.ParseTime(f.ReceivedAt); !at.IsZero() {
		day = shortDay(at.In(time.Local), now)
	}
	from := firstNonEmpty(f.Shop, f.FromName, f.FromAddr)
	if from != "" {
		from = "From " + from
	}
	var lines []string
	if f.Subject != "" && f.Subject != title {
		lines = append(lines, "“"+f.Subject+"”")
	}
	if f.TrackingNumber != "" {
		lines = append(lines, "Tracking number "+f.TrackingNumber)
	}
	if f.OrderNumber != "" {
		lines = append(lines, "Order "+f.OrderNumber)
	}
	if f.StatusHint != "" {
		lines = append(lines, "The email says: "+track.StatusLabel(f.StatusHint))
	}
	return core.WaitingItem{ID: itoa(f.ID), Kind: waitEmail, Title: title, Detail: dots(from, track.Name(f.Carrier), day),
		Text: strings.Join(lines, "\n"), Since: utcTime(firstNonEmpty(f.ReceivedAt, f.CreatedAt)), URL: "/email"}
}

// parcelItem is a parcel that waits, as its row shows it: its name, then why
// it waits, the carrier and the latest step with its day; who it is from (or
// goes to), where it is and its number to read before deciding.
func parcelItem(v parcelView, kind string, now time.Time) core.WaitingItem {
	who := v.Shop
	switch {
	case v.Direction == "out" && v.ContactName != "":
		who = "To " + v.ContactName
	case v.Direction == "out":
		who = "Sent by you"
	case who != "":
		who = "From " + who
	}
	var lines []string
	for _, l := range []string{who, v.Location} {
		if l != "" {
			lines = append(lines, l)
		}
	}
	if v.TrackingNumber != "" {
		lines = append(lines, "Tracking number "+v.TrackingNumber)
	}
	return core.WaitingItem{ID: itoa(v.ID), Kind: kind, Title: v.Title, Detail: parcelSnippet(v, now), Text: strings.Join(lines, "\n"),
		Since: utcTime(firstNonEmpty(v.StatusAt, v.CreatedAt)), URL: parcelPath(v.ID)}
}

// pocketWaiting lists what waits for the person: the shipping emails first
// (newest first, as Found in your email lists them), then what waits at a
// pick-up point, then what has a problem or went quiet, in the order of the
// parcel list. It reads only what Parcels keeps; nothing here asks a carrier.
func (s *Server) pocketWaiting(r *http.Request, limit int) (*core.WaitingData, error) {
	ctx := r.Context()
	uid := actorID(ctx)
	finds, err := s.store.ListFinds(ctx, uid, "", limit)
	if err != nil {
		return nil, err
	}
	emails := s.store.CountFinds(ctx, uid)
	active, _, err := s.store.ListParcels(ctx, uid, store.ParcelFilter{View: "active"})
	if err != nil {
		return nil, err
	}
	st, _ := s.store.GetSettings(ctx, uid)
	now := time.Now()
	var pickups, problems []parcelView
	for _, p := range active {
		switch v := s.view(p, st, now); waitingKind(v) {
		case waitPickup:
			pickups = append(pickups, v)
		case waitProblem:
			problems = append(problems, v)
		}
	}
	total := emails + len(pickups) + len(problems)
	if total == 0 {
		return nil, nil
	}
	// the overview lists all of it; with emails only, the page they are on
	out := &core.WaitingData{Total: total, URL: "/"}
	if emails == total {
		out.URL = "/email"
	}
	for _, f := range finds {
		out.Items = append(out.Items, findItem(f, now))
	}
	for _, pile := range []struct {
		kind string
		rows []parcelView
	}{{waitPickup, pickups}, {waitProblem, problems}} {
		for _, v := range pile.rows {
			if len(out.Items) >= limit {
				return out, nil
			}
			out.Items = append(out.Items, parcelItem(v, pile.kind, now))
		}
	}
	return out, nil
}

// pocketDecide does one of the app's own buttons on one thing that waits for
// the person: Add or Ignore on a shipping email, "It's here" or Archive on a
// parcel. Anything that is not theirs or no longer waits (answered, delivered,
// archived, moving again) is core.ErrNotWaiting. The same request_id again
// answers what it answered and does nothing: the receipt of an email's answer
// is written in the transaction that answers it (and adds its parcel), and
// decisions run one at a time.
func (s *Server) pocketDecide(r *http.Request, in core.DecideInput) (*core.DecideResult, error) {
	ctx := r.Context()
	uid := actorID(ctx)
	id, err := strconv.ParseInt(in.ID, 10, 64)
	if err != nil || id <= 0 || itoa(id) != in.ID {
		return nil, core.ErrNotWaiting
	}
	op, err := core.NewOperation(fmt.Sprintf("parcels:user:%d:%s", uid, core.WaitingPath), in.RequestID, in)
	if err != nil {
		return nil, err
	}
	s.waitMu.Lock()
	defer s.waitMu.Unlock()
	var res core.DecideResult
	switch found, err := op.Replay(ctx, s.store.DB, &res); {
	case errors.Is(err, core.ErrOperationConflict):
		return nil, fmt.Errorf("%w: this request was already used for another decision", core.ErrDecide)
	case err != nil:
		return nil, err
	case found:
		return &res, nil
	}
	// done answers a decision: what it did, or that the thing was not there
	// (any more) to decide
	done := func(err error) (*core.DecideResult, error) {
		switch {
		case errors.Is(err, store.ErrNotFound):
			return nil, core.ErrNotWaiting
		case err != nil:
			return nil, err
		}
		return &res, nil
	}

	if in.Kind == waitEmail {
		f, err := s.store.GetFind(ctx, uid, id)
		if err != nil {
			return done(err)
		}
		if f.State != "new" {
			return nil, core.ErrNotWaiting
		}
		switch in.Action {
		case "add":
			_, _, err = s.addFind(ctx, uid, *f, func(tx *sql.Tx, p *store.Parcel, created bool) error {
				if err := store.AnswerFind(ctx, tx, uid, f.ID, "added", &p.ID, true); err != nil {
					return err
				}
				res = core.DecideResult{Line: "Added: " + p.Title, URL: parcelPath(p.ID)}
				if !created {
					res.Line = "You already follow it: " + p.Title
				}
				return op.Save(ctx, tx, res)
			})
		case "dismiss":
			res = core.DecideResult{Line: "Ignored", URL: "/email"}
			err = s.store.InTx(ctx, func(tx *sql.Tx) error {
				if err := store.AnswerFind(ctx, tx, uid, f.ID, "dismissed", nil, true); err != nil {
					return err
				}
				return op.Save(ctx, tx, res)
			})
		default:
			err = fmt.Errorf("%w: this cannot be done to it here", core.ErrDecide)
		}
		return done(err)
	}

	p, err := s.store.GetParcel(ctx, uid, id)
	if err != nil {
		return done(err)
	}
	st, _ := s.store.GetSettings(ctx, uid)
	if waitingKind(s.view(*p, st, time.Now())) != in.Kind {
		return nil, core.ErrNotWaiting
	}
	switch in.Action {
	case "delivered":
		err = s.markDelivered(ctx, p, nil, time.Now())
		res = core.DecideResult{Line: "Marked delivered", URL: parcelPath(p.ID)}
	case "archive":
		before, yes, keys := *p, true, map[string]bool{"archived": true}
		if err = (parcelInput{Archived: &yes}).apply(p, keys); err == nil {
			err = s.saveChanges(ctx, uid, before, p, keys)
		}
		res = core.DecideResult{Line: "Archived", URL: parcelPath(p.ID)}
	default:
		err = fmt.Errorf("%w: this cannot be done to it here", core.ErrDecide)
	}
	if err != nil {
		return done(err)
	}
	return done(s.store.InTx(ctx, func(tx *sql.Tx) error { return op.Save(ctx, tx, res) }))
}
