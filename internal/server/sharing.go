package server

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	core "github.com/abjelosevic88/pocket-homelab-core/sdk"
	"github.com/abjelosevic88/pocket-homelab-parcels/internal/notify"
	"github.com/abjelosevic88/pocket-homelab-parcels/internal/store"
)

// Sharing (Settings → Sharing). A person shares all their parcels, the ones
// they follow now and every one they add later, by one rule: their
// share_with setting.
//
//	""            nobody (the default)
//	"household"   everyone at home: with Pocket Core everyone with an account
//	              on the box, without it everyone using this Parcels
//	"space:<n>"   a Pocket Core space: a partner, the family (Core docs/spaces.md)
//	"user:<id>"   one person on this Parcels (offered without Pocket Core)
//
// One parcel can be kept out of it (private: a present).
//
// The people it reaches see those parcels in their list, overview, summary,
// search and widget, with the owner's name on them. They may look, ask the
// carrier now and mark one delivered (the owner gets a push). The rest stays
// with the owner: changing or deleting it, its papers, its links into the
// owner's other Pocket apps. What things cost shows only when the owner says
// so (share_prices). A tracking number they follow themselves shows once, as
// their own parcel. Exports, backups, Pocket Day, stats, returns, calendar
// and the daily reminders stay per person.

// sharer is someone whose parcels the person sees.
type sharer struct {
	ID     int64
	Name   string
	Prices bool // they show what things cost
}

// firstName is how a person is called on someone else's screen.
func firstName(u store.User) string {
	if f := strings.Fields(u.Name); len(f) > 0 {
		return f[0]
	}
	local, _, _ := strings.Cut(u.Email, "@")
	return firstNonEmpty(local, "Someone")
}

// fullName is a person in a list to choose from.
func fullName(u store.User) string {
	return firstNonEmpty(strings.TrimSpace(u.Name), u.Email)
}

// validShareWith checks a share_with value's shape.
func validShareWith(v string) bool {
	if n, ok := strings.CutPrefix(v, "user:"); ok {
		id, err := strconv.ParseInt(n, 10, 64)
		return err == nil && id > 0 && strconv.FormatInt(id, 10) == n
	}
	return core.ValidShare(v)
}

// reaches says whether the owner's rule lets viewer see the owner's parcels.
// With Pocket Core the owner has to be in the space too: an owner who left
// it shares with nobody there. Core away and nothing cached: nothing shared.
func (s *Server) reaches(ctx context.Context, owner store.User, rule string, viewer store.User) bool {
	if rule == "" || owner.ID == viewer.ID {
		return false
	}
	if n, ok := strings.CutPrefix(rule, "user:"); ok {
		return n == strconv.FormatInt(viewer.ID, 10)
	}
	if !s.core.Configured() {
		return rule == core.ShareHousehold
	}
	if viewer.Email == "" {
		return false
	}
	for _, m := range s.core.ShareMembers(ctx, owner.Email, rule) {
		if strings.EqualFold(m.Email, viewer.Email) {
			return true
		}
	}
	return false
}

// sharers are the people whose parcels the viewer sees, by user id.
func (s *Server) sharers(ctx context.Context, viewer *store.User) map[int64]sharer {
	out := map[int64]sharer{}
	if viewer == nil {
		return out
	}
	rules, err := s.store.ShareRules(ctx)
	if err != nil {
		return out
	}
	for id, rule := range rules {
		if id == viewer.ID {
			continue
		}
		owner, err := s.store.GetUser(ctx, id)
		if err != nil || !s.reaches(ctx, *owner, rule, *viewer) {
			continue
		}
		st, _ := s.store.GetSettings(ctx, id)
		out[id] = sharer{ID: id, Name: firstName(*owner), Prices: st.SharePrices}
	}
	return out
}

func sharerIDs(m map[int64]sharer) []int64 {
	ids := make([]int64, 0, len(m))
	for id := range m {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

// sharees are the people who see the owner's parcels.
func (s *Server) sharees(ctx context.Context, ownerID int64) []store.User {
	st, err := s.store.GetSettings(ctx, ownerID)
	if err != nil || st.ShareWith == "" {
		return nil
	}
	owner, err := s.store.GetUser(ctx, ownerID)
	if err != nil {
		return nil
	}
	users, err := s.store.ListUsers(ctx)
	if err != nil {
		return nil
	}
	var out []store.User
	for _, u := range users {
		if s.reaches(ctx, *owner, st.ShareWith, u) {
			out = append(out, u)
		}
	}
	return out
}

func shareeNames(us []store.User) []string {
	out := make([]string, 0, len(us))
	for _, u := range us {
		out = append(out, firstName(u))
	}
	return out
}

// visibleParcel reads a parcel the person may see: their own (sharer nil)
// or one someone shares with them (who). Anything else is not found.
func (s *Server) visibleParcel(ctx context.Context, id int64) (*store.Parcel, *sharer, error) {
	uid := actorID(ctx)
	owner, private, err := s.store.ParcelOwner(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	if owner == uid {
		p, err := s.store.GetParcel(ctx, uid, id)
		return p, nil, err
	}
	me := userFrom(ctx)
	if private || me == nil {
		return nil, nil, store.ErrNotFound
	}
	o, err := s.store.GetUser(ctx, owner)
	if err != nil {
		return nil, nil, store.ErrNotFound
	}
	st, _ := s.store.GetSettings(ctx, owner)
	if !s.reaches(ctx, *o, st.ShareWith, *me) {
		return nil, nil, store.ErrNotFound
	}
	p, err := s.store.GetParcel(ctx, owner, id)
	if err != nil {
		return nil, nil, err
	}
	return p, &sharer{ID: owner, Name: firstName(*o), Prices: st.SharePrices}, nil
}

// asShared turns a view of someone else's parcel into what the people it is
// shared with see: whose it is, and nothing that is the owner's alone.
func asShared(v *parcelView, by sharer) {
	v.SharedBy, v.SharedWith = by.Name, nil
	p := &v.Parcel
	p.MailMessageID, p.WishID, p.MoneyTxID, p.ExtraTxID = nil, nil, nil, nil
	p.InventoryItemID, p.ContactID, p.TaskID, p.ReturnTaskID = nil, nil, nil, nil
	p.WishTitle, p.MoneyTxLabel, p.ExternalID = "", "", ""
	p.Attachments = nil
	v.MailURL, v.WishURL, v.MoneyURL, v.ExtraURL, v.ItemURL, v.TaskURL, v.ReturnURL, v.ContactURL = "", "", "", "", "", "", "", ""
	if !by.Prices {
		p.Price, p.ExtraCost = nil, nil
		items := make([]store.Item, len(p.Items))
		for i, it := range p.Items {
			it.Price, it.Paid, it.LinePaid = nil, nil, nil
			items[i] = it
		}
		if p.Items != nil {
			p.Items = items
		}
	}
	// the owner's tracking follows it; the viewer's own keys do not matter
	v.CheckWith = p.Provider
	v.CanCheck = p.Provider != ""
}

// lister shows lists of parcels to one person: their own and the ones
// shared with them.
type lister struct {
	s   *Server
	uid int64
	st  store.Settings
	now time.Time
	by  map[int64]sharer
}

func (s *Server) lister(ctx context.Context) *lister {
	uid := actorID(ctx)
	st, _ := s.store.GetSettings(ctx, uid)
	return &lister{s: s, uid: uid, st: st, now: time.Now(), by: s.sharers(ctx, userFrom(ctx))}
}

// filter adds the people sharing with this person to a list's filter.
func (l *lister) filter(f store.ParcelFilter) store.ParcelFilter {
	f.Shared = sharerIDs(l.by)
	return f
}

func (l *lister) view(p store.Parcel) parcelView {
	v := l.s.view(p, l.st, l.now)
	if p.UserID != l.uid {
		asShared(&v, l.by[p.UserID])
	}
	return v
}

func (l *lister) views(ps []store.Parcel) []parcelView {
	out := make([]parcelView, 0, len(ps))
	for _, p := range ps {
		out = append(out, l.view(p))
	}
	return out
}

// detailFor is one parcel's page for the person looking: the owner's own
// page, or the shared view of it.
func (s *Server) detailFor(ctx context.Context, p *store.Parcel, by *sharer) parcelView {
	if by == nil {
		return s.detail(ctx, actorID(ctx), p)
	}
	v := s.detail(ctx, by.ID, p)
	asShared(&v, *by)
	return v
}

// ---------------- pushes ----------------

// pushSharedSoon tells the people a parcel is shared with about its new
// status, when they asked for it (notify_shared, then their own choices per
// status) and do not follow the same tracking number themselves (their own
// parcel tells them). Once per person, parcel and status. except is who
// caused it (marked it delivered), told nothing.
func (s *Server) pushSharedSoon(ownerID int64, p store.Parcel, except int64) {
	if p.Private {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		s.pushShared(ctx, ownerID, p, except)
	}()
}

func (s *Server) pushShared(ctx context.Context, ownerID int64, p store.Parcel, except int64) int {
	if p.Private {
		return 0
	}
	owner, err := s.store.GetUser(ctx, ownerID)
	if err != nil {
		return 0
	}
	sent := 0
	for _, u := range s.sharees(ctx, ownerID) {
		if u.ID == except {
			continue
		}
		st, err := s.store.GetSettings(ctx, u.ID)
		if err != nil || !st.NotifyShared || st.NotifyURL == "" || !pushWanted(st, p.Status) {
			continue
		}
		if p.TrackingNumber != "" {
			if _, err := s.store.ParcelByNumber(ctx, u.ID, p.TrackingNumber); err == nil {
				continue
			}
		}
		key := fmt.Sprintf("push:shared:%d:%d:%s", u.ID, p.ID, p.Status)
		if _, _, done := s.store.CacheGet(ctx, key); done {
			continue
		}
		_ = s.store.CachePut(ctx, key, "1")
		m := statusMessage(p, s.parcelURL(p.ID))
		m.Body += "\n" + firstName(*owner) + "’s parcel, shared with you."
		if err := notify.New(st.NotifyURL, st.NotifyFormat).Send(ctx, m); err != nil {
			s.log.Warn("notify shared", "user", u.ID, "err", err)
			continue
		}
		sent++
	}
	return sent
}

// ---------------- Settings → Sharing ----------------

type shareChoice struct {
	Value  string `json:"value"`
	Label  string `json:"label"`
	Detail string `json:"detail,omitempty"`
}

// listNames: "Ana", "Ana, Marko", "Ana, Marko, Iva and 2 more".
func listNames(names []string) string {
	if len(names) > 4 {
		return strings.Join(names[:3], ", ") + " and " + strconv.Itoa(len(names)-3) + " more"
	}
	return strings.Join(names, ", ")
}

// shareChoices are who the person can share with: their Pocket Core spaces
// with someone else in them, or, without Core, the people on this Parcels.
func (s *Server) shareChoices(ctx context.Context, me *store.User) []shareChoice {
	out := []shareChoice{{Value: "", Label: "Nobody"}}
	if s.core.Configured() {
		spaces, _ := s.core.Spaces(ctx, me.Email)
		for _, sp := range spaces {
			var names []string
			for _, m := range sp.Members {
				if strings.EqualFold(m.Email, me.Email) {
					continue
				}
				names = append(names, firstName(store.User{Name: m.Name, Email: m.Email}))
			}
			if len(names) == 0 {
				continue // nobody else in it: sharing there reaches no one
			}
			label := sp.Name
			if sp.ID == core.ShareHousehold || label == "" {
				label = firstNonEmpty(label, "Everyone at home")
			}
			out = append(out, shareChoice{Value: sp.ID, Label: label, Detail: listNames(names)})
		}
		return out
	}
	users, _ := s.store.ListUsers(ctx)
	var others []store.User
	for _, u := range users {
		if u.ID != me.ID {
			others = append(others, u)
		}
	}
	if len(others) > 1 {
		out = append(out, shareChoice{Value: core.ShareHousehold, Label: "Everyone using Parcels here", Detail: listNames(shareeNames(others))})
	}
	for _, u := range others {
		out = append(out, shareChoice{Value: "user:" + strconv.FormatInt(u.ID, 10), Label: fullName(u), Detail: u.Email})
	}
	return out
}

func (s *Server) sharingState(ctx context.Context) map[string]any {
	me := userFrom(ctx)
	st, _ := s.store.GetSettings(ctx, me.ID)
	choices := s.shareChoices(ctx, me)
	known := false
	for _, c := range choices {
		known = known || c.Value == st.ShareWith
	}
	if !known {
		choices = append(choices, shareChoice{Value: st.ShareWith, Label: "No longer there", Detail: "The space or person is gone; your parcels reach nobody"})
	}
	type from struct {
		Name    string `json:"name"`
		Parcels int    `json:"on_the_way"`
		Prices  bool   `json:"prices"`
	}
	by := s.sharers(ctx, me)
	mine := []from{}
	for _, id := range sharerIDs(by) {
		_, n, _ := s.store.ListParcels(ctx, me.ID, store.ParcelFilter{View: "active", Shared: []int64{id}, Whose: "shared", Limit: 1})
		mine = append(mine, from{Name: by[id].Name, Parcels: n, Prices: by[id].Prices})
	}
	sees := shareeNames(s.sharees(ctx, me.ID))
	private := 0
	_ = s.store.DB.QueryRowContext(ctx, `SELECT COUNT(1) FROM parcels WHERE user_id = ? AND private = 1`, me.ID).Scan(&private)
	return map[string]any{
		"share_with": st.ShareWith, "share_prices": st.SharePrices, "notify_shared": st.NotifyShared,
		"choices": choices, "sees_mine": sees, "shared_with_me": mine, "private": private,
		"core": s.core.Configured(), "notify_configured": st.NotifyURL != "",
	}
}

func (s *Server) handleGetSharing(w http.ResponseWriter, r *http.Request) {
	if linkApp(r.Context()) != "" {
		writeErr(w, http.StatusForbidden, "only the person changes who sees their parcels")
		return
	}
	writeJSON(w, http.StatusOK, s.sharingState(r.Context()))
}

func (s *Server) handlePutSharing(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if linkApp(ctx) != "" {
		writeErr(w, http.StatusForbidden, "only the person changes who sees their parcels")
		return
	}
	me := userFrom(ctx)
	var in struct {
		ShareWith    *string `json:"share_with"`
		SharePrices  *bool   `json:"share_prices"`
		NotifyShared *bool   `json:"notify_shared"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	st, err := s.store.GetSettings(ctx, me.ID)
	if err != nil {
		s.fail(w, err, "sharing")
		return
	}
	if in.ShareWith != nil && *in.ShareWith != st.ShareWith {
		v := strings.TrimSpace(*in.ShareWith)
		ok := v == ""
		if !ok && validShareWith(v) {
			for _, c := range s.shareChoices(ctx, me) {
				ok = ok || c.Value == v
			}
		}
		if !ok {
			writeErr(w, http.StatusBadRequest, "choose one of the people or spaces offered")
			return
		}
		st.ShareWith = v
	}
	if in.SharePrices != nil {
		st.SharePrices = *in.SharePrices
	}
	if in.NotifyShared != nil {
		st.NotifyShared = *in.NotifyShared
	}
	if err := s.store.SaveUserSettings(ctx, me.ID, st); err != nil {
		s.fail(w, err, "sharing")
		return
	}
	writeJSON(w, http.StatusOK, s.sharingState(ctx))
}

// ---------------- the shared view of a list ----------------

// sharedSnippet puts the owner's name before a line about a shared parcel.
func sharedSnippet(v parcelView, line string) string {
	if v.SharedBy == "" {
		return line
	}
	return dots(v.SharedBy+"’s", line)
}
