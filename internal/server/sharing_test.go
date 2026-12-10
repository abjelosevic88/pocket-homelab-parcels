package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/abjelosevic88/pocket-homelab-parcels/internal/config"
)

// parcelTitles lists the titles in a list answer, with whose they are.
func parcelTitles(t *testing.T, m map[string]any) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, x := range m["parcels"].([]any) {
		p := x.(map[string]any)
		by, _ := p["shared_by"].(string)
		out[p["title"].(string)] = by
	}
	return out
}

// pushCatcher is a push URL that counts what it gets.
type pushCatcher struct {
	*httptest.Server
	mu   sync.Mutex
	msgs []string
}

func newPushCatcher(t *testing.T) *pushCatcher {
	c := &pushCatcher{}
	c.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		c.mu.Lock()
		c.msgs = append(c.msgs, string(b))
		c.mu.Unlock()
	}))
	t.Cleanup(c.Close)
	return c
}

func (c *pushCatcher) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.msgs)
}

func TestSharingWithoutCore(t *testing.T) {
	a, _ := newCapTestApp(t, nil)
	bobID := itoa(a.ids["Bob"])
	lamp := a.ok(a.alice, "POST", "/api/v1/parcels", map[string]any{"tracking_number": "RR123456785CN", "title": "Lamp", "shop": "IKEA", "price": 1999, "extra_cost": 300})
	a.ok(a.alice, "POST", "/api/v1/attachments", map[string]any{"parcel_id": num(lamp, "id"), "kind": "url", "url": "https://example.com/invoice.pdf", "title": "Invoice"})
	gift := a.ok(a.alice, "POST", "/api/v1/parcels", map[string]any{"title": "Present for Bob", "private": true})
	a.ok(a.alice, "POST", "/api/v1/parcels", map[string]any{"tracking_number": "LP00123456789012", "title": "Cable"})
	if gift["private"] != true {
		t.Fatalf("private on create = %v", gift["private"])
	}

	// nothing is shared until Alice says so
	if got := parcelTitles(t, a.ok(a.bob, "GET", "/api/v1/parcels", nil)); len(got) != 0 {
		t.Fatalf("Bob sees %v before sharing", got)
	}
	a.expect(404, a.bob, "GET", "/api/v1/parcels/"+id(lamp), nil)

	// the choices without Pocket Core: the other people on this Parcels
	sh := a.ok(a.alice, "GET", "/api/v1/sharing", nil)
	var values []string
	for _, c := range sh["choices"].([]any) {
		values = append(values, c.(map[string]any)["value"].(string))
	}
	if strings.Join(values, ",") != ",user:"+bobID {
		t.Fatalf("choices = %v", values)
	}
	a.expect(400, a.alice, "PUT", "/api/v1/sharing", map[string]any{"share_with": "household"}) // two people: Bob is offered by name
	a.expect(400, a.alice, "PUT", "/api/v1/sharing", map[string]any{"share_with": "user:999"})
	sh = a.ok(a.alice, "PUT", "/api/v1/sharing", map[string]any{"share_with": "user:" + bobID})
	if sees := sh["sees_mine"].([]any); len(sees) != 1 || sees[0] != "Bob" {
		t.Fatalf("sees_mine = %v", sh["sees_mine"])
	}

	// Bob sees Alice's parcels, not the present, with her name on them
	list := a.ok(a.bob, "GET", "/api/v1/parcels", nil)
	if got := parcelTitles(t, list); len(got) != 2 || got["Lamp"] != "Alice" || got["Cable"] != "Alice" {
		t.Fatalf("Bob's list = %v", got)
	}
	if list["shared"] != true {
		t.Error("list should say something is shared with Bob")
	}
	a.expect(404, a.bob, "GET", "/api/v1/parcels/"+id(gift), nil)
	seen := a.ok(a.bob, "GET", "/api/v1/parcels/"+id(lamp), nil)
	if seen["shared_by"] != "Alice" || seen["price"] != nil || seen["extra_cost"] != nil || seen["attachments"] != nil || seen["shared_with"] != nil {
		t.Fatalf("Bob's view of the lamp = %v", seen)
	}
	if evs := a.ok(a.bob, "GET", "/api/v1/parcels/"+id(lamp)+"/events", nil); evs["events"] == nil {
		t.Error("Bob cannot read the journey")
	}
	// the rest stays with Alice
	for _, c := range []struct{ method, path string }{
		{"PUT", "/api/v1/parcels/" + id(lamp)}, {"DELETE", "/api/v1/parcels/" + id(lamp)}, {"POST", "/api/v1/parcels/" + id(lamp) + "/events"},
		{"POST", "/api/v1/parcels/" + id(lamp) + "/task"}, {"POST", "/api/v1/parcels/" + id(lamp) + "/money"},
	} {
		if code, m, _ := a.call(a.bob, c.method, c.path, map[string]any{"title": "Mine now", "description": "x", "private": true}); code != 404 {
			t.Errorf("Bob %s %s → %d %v, want 404", c.method, c.path, code, m)
		}
	}
	a.expect(404, a.bob, "POST", "/api/v1/attachments", map[string]any{"parcel_id": num(lamp, "id"), "kind": "url", "url": "https://example.com/x"})
	// Alice's page says who sees it
	if mine := a.ok(a.alice, "GET", "/api/v1/parcels/"+id(lamp), nil); mine["shared_with"] == nil || mine["shared_by"] != nil {
		t.Errorf("Alice's view = shared_with %v shared_by %v", mine["shared_with"], mine["shared_by"])
	}

	// a number Bob follows himself shows once, as his
	a.ok(a.bob, "POST", "/api/v1/parcels", map[string]any{"tracking_number": "LP00123456789012", "title": "My cable"})
	if got := parcelTitles(t, a.ok(a.bob, "GET", "/api/v1/parcels", nil)); len(got) != 2 || got["My cable"] != "" || got["Lamp"] != "Alice" {
		t.Fatalf("Bob's list with his own cable = %v", got)
	}
	if got := parcelTitles(t, a.ok(a.bob, "GET", "/api/v1/parcels?whose=mine", nil)); len(got) != 1 || got["My cable"] != "" {
		t.Errorf("whose=mine = %v", got)
	}
	if got := parcelTitles(t, a.ok(a.bob, "GET", "/api/v1/parcels?whose=shared", nil)); len(got) != 1 || got["Lamp"] != "Alice" {
		t.Errorf("whose=shared = %v", got)
	}
	if got := parcelTitles(t, a.ok(a.bob, "GET", "/api/v1/search?q=lamp", nil)); got["Lamp"] != "Alice" {
		t.Errorf("Bob's search = %v", got)
	}
	ov := a.ok(a.bob, "GET", "/api/v1/overview", nil)
	if ov["shared"] != true || num(ov["counts"].(map[string]any), "active") != 2 {
		t.Errorf("Bob's overview = %v", ov["counts"])
	}
	// what Bob exports is his own
	if ex := a.ok(a.bob, "GET", "/api/v1/export.json", nil); len(ex["parcels"].([]any)) != 1 {
		t.Errorf("Bob's export has %d parcels", len(ex["parcels"].([]any)))
	}

	// prices when Alice says so
	a.ok(a.alice, "PUT", "/api/v1/sharing", map[string]any{"share_prices": true})
	if seen := a.ok(a.bob, "GET", "/api/v1/parcels/"+id(lamp), nil); num(seen, "price") != 1999 || seen["attachments"] != nil {
		t.Errorf("with prices: price %v attachments %v", seen["price"], seen["attachments"])
	}

	// Bob takes it in: Alice's parcel is delivered, and the step says who
	got := a.ok(a.bob, "POST", "/api/v1/parcels/"+id(lamp)+"/delivered", nil)
	if got["status"] != "delivered" || got["shared_by"] != "Alice" {
		t.Fatalf("after Bob marked it = %v", got)
	}
	mine := a.ok(a.alice, "GET", "/api/v1/parcels/"+id(lamp), nil)
	if mine["status"] != "delivered" || !strings.Contains(mine["status_text"].(string), "marked by Bob") {
		t.Errorf("Alice's lamp = %v %v", mine["status"], mine["status_text"])
	}

	// one parcel kept private, then sharing off
	a.ok(a.alice, "PUT", "/api/v1/parcels/"+id(lamp), map[string]any{"private": true})
	a.expect(404, a.bob, "GET", "/api/v1/parcels/"+id(lamp), nil)
	a.ok(a.alice, "PUT", "/api/v1/sharing", map[string]any{"share_with": ""})
	if got := parcelTitles(t, a.ok(a.bob, "GET", "/api/v1/parcels?view=all", nil)); len(got) != 1 {
		t.Errorf("after sharing off Bob sees %v", got)
	}
	// the settings form saving everything does not touch sharing
	a.ok(a.alice, "PUT", "/api/v1/sharing", map[string]any{"share_with": "user:" + bobID})
	a.ok(a.alice, "PUT", "/api/v1/settings", map[string]any{"share_with": "", "currency": "EUR"})
	if sh := a.ok(a.alice, "GET", "/api/v1/sharing", nil); sh["share_with"] != "user:"+bobID {
		t.Errorf("PUT /settings changed sharing: %v", sh["share_with"])
	}
}

func TestSharedPushes(t *testing.T) {
	a, _ := newCapTestApp(t, nil)
	ctx := context.Background()
	bobID, aliceID := a.ids["Bob"], a.ids["Alice"]
	catch := newPushCatcher(t)
	a.ok(a.alice, "PUT", "/api/v1/sharing", map[string]any{"share_with": "user:" + itoa(bobID)})
	lamp := a.ok(a.alice, "POST", "/api/v1/parcels", map[string]any{"tracking_number": "RR123456785CN", "title": "Lamp"})
	p, err := a.st.GetParcel(ctx, aliceID, int64(num(lamp, "id")))
	if err != nil {
		t.Fatal(err)
	}
	p.Status = "out_for_delivery"

	// Bob asked for nothing yet
	if n := a.s.pushShared(ctx, aliceID, *p, 0); n != 0 {
		t.Fatalf("pushed %d without notify_shared", n)
	}
	a.ok(a.bob, "PUT", "/api/v1/settings", map[string]any{"notify_url": catch.URL, "notify_format": "json"})
	a.ok(a.bob, "PUT", "/api/v1/sharing", map[string]any{"notify_shared": true})
	if n := a.s.pushShared(ctx, aliceID, *p, 0); n != 1 || catch.count() != 1 {
		t.Fatalf("pushed %d (%d arrived), want 1", n, catch.count())
	}
	if !strings.Contains(catch.msgs[0], "Alice") {
		t.Errorf("push does not say whose: %s", catch.msgs[0])
	}
	if n := a.s.pushShared(ctx, aliceID, *p, 0); n != 0 {
		t.Error("the same status was pushed twice")
	}
	// the one who caused it hears nothing; a private parcel nobody hears of
	p.Status = "pickup"
	if n := a.s.pushShared(ctx, aliceID, *p, bobID); n != 0 {
		t.Error("Bob was told about what he did himself")
	}
	p.Status, p.Private = "exception", true
	if n := a.s.pushShared(ctx, aliceID, *p, 0); n != 0 {
		t.Error("a private parcel was pushed")
	}
	// Bob's own parcel with the number tells him itself
	p.Private = false
	a.ok(a.bob, "POST", "/api/v1/parcels", map[string]any{"tracking_number": "RR123456785CN"})
	if n := a.s.pushShared(ctx, aliceID, *p, 0); n != 0 {
		t.Error("pushed although Bob follows the number himself")
	}
}

// fakeSpacesCore is a Pocket Core with spaces: the household (Alice, Bob,
// Carol) and "Us two" (space:4, Alice and Bob, or only Bob once Alice left).
type fakeSpacesCore struct {
	*httptest.Server
	mu        sync.Mutex
	aliceLeft bool
}

func TestSharingWithCoreSpaces(t *testing.T) {
	fc := &fakeSpacesCore{}
	fc.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != "/api/v1/spaces" {
			io.WriteString(w, `{}`)
			return
		}
		who := r.URL.Query().Get("user")
		m := func(n string) map[string]string {
			return map[string]string{"email": strings.ToLower(n) + "@example.com", "name": n + " Smith"}
		}
		fc.mu.Lock()
		left := fc.aliceLeft
		fc.mu.Unlock()
		out := []map[string]any{{"id": "household", "name": "Everyone at home", "kind": "household", "members": []any{m("Alice"), m("Bob"), m("Carol")}}}
		us := []any{m("Alice"), m("Bob")}
		if left {
			us = []any{m("Bob")}
		}
		if who == "bob@example.com" || who == "alice@example.com" && !left {
			out = append(out, map[string]any{"id": "space:4", "name": "Us two", "kind": "partner", "members": us})
		}
		_ = json.NewEncoder(w).Encode(out)
	}))
	t.Cleanup(fc.Close)
	a, _ := newCapTestApp(t, func(c *config.Config) { c.CoreURL, c.CoreRegistrationKey = fc.URL, "key" })
	a.ok(a.alice, "POST", "/api/v1/parcels", map[string]any{"title": "Sofa", "shop": "IKEA"})

	sh := a.ok(a.alice, "GET", "/api/v1/sharing", nil)
	var got []string
	for _, c := range sh["choices"].([]any) {
		c := c.(map[string]any)
		detail, _ := c["detail"].(string)
		got = append(got, c["value"].(string)+"="+c["label"].(string)+"/"+detail)
	}
	if strings.Join(got, " ") != "=Nobody/ household=Everyone at home/Bob, Carol space:4=Us two/Bob" {
		t.Fatalf("choices = %v", got)
	}
	a.expect(400, a.alice, "PUT", "/api/v1/sharing", map[string]any{"share_with": "space:9"})
	a.ok(a.alice, "PUT", "/api/v1/sharing", map[string]any{"share_with": "space:4"})
	if got := parcelTitles(t, a.ok(a.bob, "GET", "/api/v1/parcels", nil)); got["Sofa"] != "Alice" {
		t.Fatalf("Bob's list = %v", got)
	}

	// Alice leaves the space: her parcels reach nobody there any more
	fc.mu.Lock()
	fc.aliceLeft = true
	fc.mu.Unlock()
	a.s.core.ForgetSpaces()
	if got := parcelTitles(t, a.ok(a.bob, "GET", "/api/v1/parcels", nil)); len(got) != 0 {
		t.Errorf("after Alice left, Bob sees %v", got)
	}
	if sh := a.ok(a.alice, "GET", "/api/v1/sharing", nil); len(sh["sees_mine"].([]any)) != 0 {
		t.Errorf("sees_mine after leaving = %v", sh["sees_mine"])
	}

	// the household reaches everyone at home
	a.ok(a.alice, "PUT", "/api/v1/sharing", map[string]any{"share_with": "household"})
	if got := parcelTitles(t, a.ok(a.bob, "GET", "/api/v1/parcels", nil)); got["Sofa"] != "Alice" {
		t.Errorf("household: Bob's list = %v", got)
	}
}
