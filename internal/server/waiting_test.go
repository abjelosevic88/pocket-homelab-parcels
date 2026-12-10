package server

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	core "github.com/abjelosevic88/pocket-homelab-core/sdk"
	"github.com/abjelosevic88/pocket-homelab-parcels/internal/store"
)

// found keeps a shipping email for a person, as the email scan does, and
// returns its id as the waiting list names it.
func (a *app) found(who string, f store.Find) string {
	a.t.Helper()
	if fresh, err := a.st.SaveFind(context.Background(), a.ids[who], &f); err != nil || !fresh {
		a.t.Fatalf("find %q: fresh=%v err=%v", f.Subject, fresh, err)
	}
	return itoa(f.ID)
}

// daysAgo is a time that many days back, as the email scan keeps it.
func daysAgo(n int) string {
	return time.Now().AddDate(0, 0, -n).UTC().Format(time.RFC3339)
}

// quiet makes a parcel one nobody has heard of for 20 days, and returns since when.
func (a *app) quiet(parcel map[string]any) string {
	a.t.Helper()
	at := daysAgo(20)
	if _, err := a.st.DB.Exec(`UPDATE parcels SET created_at = ?, status_at = ? WHERE id = ?`, at, at, int64(num(parcel, "id"))); err != nil {
		a.t.Fatal(err)
	}
	return at
}

// decide sends one decision and expects that status.
func (a *app) decide(want int, auth, requestID, kind, id, action string) map[string]any {
	a.t.Helper()
	return a.expect(want, auth, "POST", "/api/v1/pocket/waiting", map[string]any{"request_id": requestID, "kind": kind, "id": id, "action": action})
}

// waitingIDs are the rows of a waiting list as "kind:id".
func waitingIDs(t *testing.T, m map[string]any) []string {
	t.Helper()
	out := []string{}
	for _, it := range items(t, m) {
		out = append(out, it["kind"].(string)+":"+it["id"].(string))
	}
	return out
}

func (a *app) parcelCount(auth string) int {
	a.t.Helper()
	return len(a.ok(auth, "GET", "/api/v1/parcels?view=all", nil)["parcels"].([]any))
}

func (a *app) findState(auth, id string) (state string, parcel float64) {
	a.t.Helper()
	for _, f := range a.ok(auth, "GET", "/api/v1/finds?state=all", nil)["finds"].([]any) {
		if m := f.(map[string]any); itoa(int64(num(m, "id"))) == id {
			return m["state"].(string), num(m, "parcel_id")
		}
	}
	return "", 0
}

func TestPocketWaiting(t *testing.T) {
	a, cn := newCapTestApp(t, nil)
	// nothing waits: an empty list that still says what could
	if w := a.ok(a.bob, "GET", "/api/v1/pocket/waiting", nil); num(w, "total") != 0 || len(items(t, w)) != 0 || len(w["kinds"].([]any)) != 3 {
		t.Fatalf("nothing waits: %v", w)
	}

	received := daysAgo(2)
	headphones := a.found("Alice", store.Find{MailMessageID: 11, Subject: "Your order has shipped", FromName: "Amazon Shipping", FromAddr: "ship@example.com",
		ReceivedAt: received, TrackingNumber: "RR123456785CN", Carrier: "post-cn", Shop: "Amazon", OrderNumber: "A-1", Title: "Headphones", StatusHint: "in_transit"})
	kettle := a.found("Alice", store.Find{MailMessageID: 12, Subject: "Dispatched: Kettle", FromAddr: "noreply@example.net", ReceivedAt: daysAgo(1), TrackingNumber: "LP00123456789012"})
	a.found("Alice", store.Find{MailMessageID: 13, Subject: "Delivered long ago", ReceivedAt: daysAgo(3), TrackingNumber: "LP00123456789013", State: "dismissed"})
	bobs := a.found("Bob", store.Find{MailMessageID: 11, Subject: "Bob's order has shipped", ReceivedAt: daysAgo(1), TrackingNumber: "RR123456785CN"})

	today := time.Now().Format("2006-01-02")
	pcase := a.ok(a.alice, "POST", "/api/v1/parcels", map[string]any{"title": "Case", "status": "pickup"})
	boots := a.ok(a.alice, "POST", "/api/v1/parcels", map[string]any{"title": "Boots", "shop": "Zalando", "carrier": "dhl-paket"})
	a.ok(a.alice, "POST", "/api/v1/parcels/"+id(boots)+"/events", map[string]any{"description": "Delivery attempt failed", "status": "exception", "location": "Sarajevo"})
	jacket := a.ok(a.alice, "POST", "/api/v1/parcels", map[string]any{"title": "Jacket"})
	quietSince := a.quiet(jacket)
	// what does not wait: on its way, out for delivery, delivered, archived,
	// and a problem that the summary files under today
	a.ok(a.alice, "POST", "/api/v1/parcels", map[string]any{"title": "Book"})
	a.ok(a.alice, "POST", "/api/v1/parcels", map[string]any{"title": "Lamp", "status": "out_for_delivery"})
	a.ok(a.alice, "POST", "/api/v1/parcels", map[string]any{"title": "Mug", "status": "delivered"})
	a.ok(a.alice, "POST", "/api/v1/parcels", map[string]any{"title": "Old", "status": "exception", "archived": true})
	a.ok(a.alice, "POST", "/api/v1/parcels", map[string]any{"title": "Vase", "status": "exception", "expected_on": today})
	bobsParcel := a.ok(a.bob, "POST", "/api/v1/parcels", map[string]any{"title": "Bob's boots", "status": "exception"})

	before := cn.calls.Load()
	w := a.ok(a.alice, "GET", "/api/v1/pocket/waiting", nil)
	if cn.calls.Load() != before {
		t.Fatal("the waiting list asked the tracking service")
	}
	// the emails first (newest first), then the pick-up, then the problems
	want := []string{"email:" + kettle, "email:" + headphones, "pickup:" + id(pcase), "problem:" + id(boots), "problem:" + id(jacket)}
	if got := waitingIDs(t, w); strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("list = %v, want %v", got, want)
	}
	// the totals are the summary's own piles
	sc := a.ok(a.alice, "GET", "/api/v1/summary", nil)["counts"].(map[string]any)
	if num(sc, "emails_to_check") != 2 || num(sc, "pickup") != 1 || num(sc, "problems") != 2 || num(w, "total") != num(sc, "emails_to_check")+num(sc, "pickup")+num(sc, "problems") {
		t.Fatalf("total %v, summary %v", w["total"], sc)
	}
	if w["url"] != "/" {
		t.Errorf("url: %v", w["url"])
	}

	it := item(t, w, "Headphones")
	text, _ := it["text"].(string)
	if it["kind"] != "email" || it["url"] != "/email" || !strings.HasPrefix(it["detail"].(string), "From Amazon · ") || it["since"] != received ||
		text != "“Your order has shipped”\nTracking number RR123456785CN\nOrder A-1\nThe email says: On the way" {
		t.Errorf("email: %v", it)
	}
	// who sent it as the review screen says it: the address only when there is no name
	if it := item(t, w, "Dispatched: Kettle"); !strings.HasPrefix(it["detail"].(string), "From noreply@example.net") || it["text"] != "Tracking number LP00123456789012" {
		t.Errorf("email without a name: %v", it)
	}
	if strings.Contains(text, "example.com") {
		t.Errorf("the sender's address in the text: %q", text)
	}
	it = item(t, w, "Boots")
	if d := it["detail"].(string); it["kind"] != "problem" || it["url"] != "/parcels/"+id(boots) || !strings.HasPrefix(d, "Problem · ") || !strings.Contains(d, "Delivery attempt failed") ||
		it["text"] != "From Zalando\nSarajevo" || !strings.HasSuffix(it["since"].(string), "Z") {
		t.Errorf("problem: %v", it)
	}
	if it := item(t, w, "Jacket"); it["detail"] != "No news for a while" || it["since"] != quietSince {
		t.Errorf("quiet: %v", it)
	}
	if it := item(t, w, "Case"); it["kind"] != "pickup" || it["detail"] != "Ready to pick up" {
		t.Errorf("pick-up: %v", it)
	}
	// what can be done about each kind comes with the answer
	kinds := map[string]string{}
	for _, k := range w["kinds"].([]any) {
		var words []string
		for _, act := range k.(map[string]any)["actions"].([]any) {
			m := act.(map[string]any)
			style, _ := m["style"].(string)
			words = append(words, m["action"].(string)+"/"+m["label"].(string)+"/"+style)
		}
		kinds[k.(map[string]any)["kind"].(string)] = strings.Join(words, " ")
	}
	if kinds["email"] != "add/Track it/primary dismiss/Not a parcel/" || kinds["pickup"] != "delivered/Picked up/primary" || kinds["problem"] != "delivered/It’s here/primary archive/Archive/" {
		t.Errorf("kinds: %v", kinds)
	}

	// the limit cuts the rows, not the total
	if l := a.ok(a.alice, "GET", "/api/v1/pocket/waiting?limit=1", nil); num(l, "total") != 5 || strings.Join(waitingIDs(t, l), " ") != "email:"+kettle {
		t.Errorf("limit 1: %v", l)
	}
	if l := a.ok(a.alice, "GET", "/api/v1/pocket/waiting?limit=3", nil); num(l, "total") != 5 || strings.Join(waitingIDs(t, l), " ") != strings.Join(want[:3], " ") {
		t.Errorf("limit 3: %v", l)
	}

	// Bob has his own, and only his
	bw := a.ok(a.bob, "GET", "/api/v1/pocket/waiting", nil)
	if got := waitingIDs(t, bw); num(bw, "total") != 2 || strings.Join(got, " ") != "email:"+bobs+" problem:"+id(bobsParcel) {
		t.Fatalf("bob: %v", bw)
	}
	// what Alice shares with him shows in his lists, but stays hers to settle
	a.ok(a.alice, "PUT", "/api/v1/sharing", map[string]any{"share_with": "user:" + itoa(a.ids["Bob"])})
	if c := a.ok(a.bob, "GET", "/api/v1/summary", nil)["counts"].(map[string]any); num(c, "problems") != 3 || num(c, "pickup") != 1 {
		t.Fatalf("bob's summary with Alice's parcels: %v", c)
	}
	if bw := a.ok(a.bob, "GET", "/api/v1/pocket/waiting", nil); num(bw, "total") != 2 || len(items(t, bw)) != 2 {
		t.Fatalf("bob with Alice's parcels shared: %v", bw)
	}
	a.decide(404, a.bob, "shared-pickup-00001", "pickup", id(pcase), "delivered")
	// with only emails left, the list opens on their page
	a.decide(200, a.bob, "bob-archive-0000001", "problem", id(bobsParcel), "archive")
	if bw := a.ok(a.bob, "GET", "/api/v1/pocket/waiting", nil); num(bw, "total") != 1 || bw["url"] != "/email" {
		t.Fatalf("bob with an email only: %v", bw)
	}
}

func TestPocketDecideEmail(t *testing.T) {
	a, _ := newCapTestApp(t, nil)
	headphones := a.found("Alice", store.Find{MailMessageID: 11, Subject: "Your order has shipped", FromAddr: "ship@example.com", ReceivedAt: daysAgo(2),
		TrackingNumber: "RR123456785CN", Shop: "Amazon", Title: "Headphones"})
	kettle := a.found("Alice", store.Find{MailMessageID: 12, Subject: "Dispatched: Kettle", ReceivedAt: daysAgo(1), TrackingNumber: "LP00123456789012"})
	cable := a.found("Alice", store.Find{MailMessageID: 13, Subject: "Cable on its way", ReceivedAt: daysAgo(1), TrackingNumber: "JJD0012345678901234"})
	followed := a.ok(a.alice, "POST", "/api/v1/parcels", map[string]any{"title": "USB cable", "tracking_number": "JJD0012345678901234"})

	// Track it: the parcel the email names, added as Add in the app adds it
	d := a.decide(200, a.alice, "add-headphones-00001", "email", headphones, "add")
	url, _ := d["url"].(string)
	if d["line"] != "Added: Headphones" || !strings.HasPrefix(url, "/parcels/") || d["waiting"] != nil {
		t.Fatalf("add: %v", d)
	}
	p := a.ok(a.alice, "GET", "/api/v1"+url, nil)
	if p["title"] != "Headphones" || p["tracking_number"] != "RR123456785CN" || p["shop"] != "Amazon" || p["source"] != "mail" || num(p, "mail_message_id") != 11 {
		t.Fatalf("parcel: %v", p)
	}
	if steps := p["events"].([]any); len(steps) != 1 || !strings.Contains(steps[0].(map[string]any)["description"].(string), "Your order has shipped") {
		t.Fatalf("steps: %v", p["events"])
	}
	if st, pid := a.findState(a.alice, headphones); st != "added" || pid != num(p, "id") {
		t.Fatalf("find: %s %v", st, pid)
	}
	// the same request again: the same answer, still one parcel
	if again := a.decide(200, a.alice, "add-headphones-00001", "email", headphones, "add"); again["url"] != d["url"] || again["line"] != d["line"] {
		t.Fatalf("again: %v", again)
	}
	if n := a.parcelCount(a.alice); n != 2 {
		t.Fatalf("%d parcels after a retry", n)
	}
	// the same request id for something else is refused; a new one finds nothing waiting
	if e := a.decide(400, a.alice, "add-headphones-00001", "email", headphones, "dismiss"); !strings.Contains(e["error"].(string), "already used") {
		t.Fatalf("same id, other decision: %v", e)
	}
	if e := a.decide(404, a.alice, "add-headphones-00002", "email", headphones, "add"); e["error"] != core.ErrNotWaiting.Error() {
		t.Fatalf("answered already: %v", e)
	}
	a.decide(404, a.alice, "add-headphones-00003", "email", headphones, "dismiss")
	if st, _ := a.findState(a.alice, headphones); st != "added" || a.parcelCount(a.alice) != 2 {
		t.Fatalf("an answered email changed: %s", st)
	}

	// Not a parcel: ignored, nothing added, and it can still be added in the app
	if d := a.decide(200, a.alice, "dismiss-kettle-00001", "email", kettle, "dismiss"); d["line"] != "Ignored" {
		t.Fatalf("dismiss: %v", d)
	}
	if st, pid := a.findState(a.alice, kettle); st != "dismissed" || pid != 0 || a.parcelCount(a.alice) != 2 {
		t.Fatalf("dismissed: %s %v", st, pid)
	}
	a.decide(200, a.alice, "dismiss-kettle-00001", "email", kettle, "dismiss")
	a.decide(404, a.alice, "dismiss-kettle-00002", "email", kettle, "add")
	a.expect(201, a.alice, "POST", "/api/v1/finds/"+kettle+"/add", nil)

	// a number followed already: the email goes with that parcel, none is added
	n := a.parcelCount(a.alice)
	if d := a.decide(200, a.alice, "add-cable-0000001", "email", cable, "add"); d["line"] != "You already follow it: USB cable" || d["url"] != "/parcels/"+id(followed) {
		t.Fatalf("followed already: %v", d)
	}
	if st, pid := a.findState(a.alice, cable); st != "added" || pid != num(followed, "id") || a.parcelCount(a.alice) != n {
		t.Fatalf("followed already: %s %v", st, pid)
	}
	if w := a.ok(a.alice, "GET", "/api/v1/pocket/waiting", nil); num(w, "total") != 0 {
		t.Fatalf("still waiting: %v", w)
	}
}

func TestPocketDecideParcel(t *testing.T) {
	a, _ := newCapTestApp(t, nil)
	pcase := a.ok(a.alice, "POST", "/api/v1/parcels", map[string]any{"title": "Case", "status": "pickup"})
	boots := a.ok(a.alice, "POST", "/api/v1/parcels", map[string]any{"title": "Boots", "status": "exception"})
	jacket := a.ok(a.alice, "POST", "/api/v1/parcels", map[string]any{"title": "Jacket"})
	a.quiet(jacket)
	book := a.ok(a.alice, "POST", "/api/v1/parcels", map[string]any{"title": "Book"})

	// what is not in the pile it is named in
	a.decide(404, a.alice, "not-waiting-000001", "problem", id(book), "delivered")
	a.decide(404, a.alice, "not-waiting-000002", "problem", id(pcase), "delivered")
	a.decide(404, a.alice, "not-waiting-000003", "pickup", id(boots), "delivered")
	a.decide(404, a.alice, "not-waiting-000004", "pickup", "9999", "delivered")
	a.decide(404, a.alice, "not-waiting-000005", "pickup", "abc", "delivered")
	a.decide(404, a.alice, "not-waiting-000006", "email", id(pcase), "add")
	// what the kind does not offer, or a request without a proper id
	a.decide(400, a.alice, "not-offered-000001", "pickup", id(pcase), "archive")
	a.decide(400, a.alice, "not-offered-000002", "problem", id(boots), "delete")
	a.decide(400, a.alice, "not-offered-000003", "parcel", id(boots), "delivered")
	a.decide(400, a.alice, "short", "problem", id(boots), "delivered")
	for _, p := range []map[string]any{pcase, boots, jacket, book} {
		if got := a.ok(a.alice, "GET", "/api/v1/parcels/"+id(p), nil); got["status"] != p["status"] || got["archived"] != false {
			t.Fatalf("%v changed: %v", p["title"], got)
		}
	}

	// Picked up: delivered, as "It's here" in the app marks it
	if d := a.decide(200, a.alice, "picked-up-00000001", "pickup", id(pcase), "delivered"); d["line"] != "Marked delivered" || d["url"] != "/parcels/"+id(pcase) || d["waiting"] != nil {
		t.Fatalf("picked up: %v", d)
	}
	got := a.ok(a.alice, "GET", "/api/v1/parcels/"+id(pcase), nil)
	if steps := got["events"].([]any); got["status"] != "delivered" || got["delivered_at"] == "" || len(steps) != 1 || steps[0].(map[string]any)["description"] != "Delivered (marked by you)" {
		t.Fatalf("picked up: %v", got)
	}
	// the same request again answers the same; a new one finds nothing waiting
	if d := a.decide(200, a.alice, "picked-up-00000001", "pickup", id(pcase), "delivered"); d["line"] != "Marked delivered" {
		t.Fatalf("again: %v", d)
	}
	a.decide(404, a.alice, "picked-up-00000002", "pickup", id(pcase), "delivered")
	if again := a.ok(a.alice, "GET", "/api/v1/parcels/"+id(pcase), nil); len(again["events"].([]any)) != 1 || again["delivered_at"] != got["delivered_at"] {
		t.Fatalf("delivered twice: %v", again)
	}

	// Archive: off the list, kept, and it can be put back
	if d := a.decide(200, a.alice, "archive-boots-00001", "problem", id(boots), "archive"); d["line"] != "Archived" {
		t.Fatalf("archive: %v", d)
	}
	if got := a.ok(a.alice, "GET", "/api/v1/parcels/"+id(boots), nil); got["archived"] != true || got["status"] != "exception" {
		t.Fatalf("archived: %v", got)
	}
	a.decide(200, a.alice, "archive-boots-00001", "problem", id(boots), "archive")
	a.decide(404, a.alice, "archive-boots-00002", "problem", id(boots), "archive")
	// It's here on a parcel that went quiet
	a.decide(200, a.alice, "here-jacket-0000001", "problem", id(jacket), "delivered")
	if got := a.ok(a.alice, "GET", "/api/v1/parcels/"+id(jacket), nil); got["status"] != "delivered" {
		t.Fatalf("quiet parcel: %v", got)
	}
	if w := a.ok(a.alice, "GET", "/api/v1/pocket/waiting", nil); num(w, "total") != 0 || len(items(t, w)) != 0 {
		t.Fatalf("still waiting: %v", w)
	}
	// back in the list, it waits again
	a.ok(a.alice, "PUT", "/api/v1/parcels/"+id(boots), map[string]any{"archived": false})
	if w := a.ok(a.alice, "GET", "/api/v1/pocket/waiting", nil); strings.Join(waitingIDs(t, w), " ") != "problem:"+id(boots) {
		t.Fatalf("put back: %v", w)
	}
}

func TestPocketDecidePerPerson(t *testing.T) {
	a, _ := newCapTestApp(t, nil)
	email := a.found("Alice", store.Find{MailMessageID: 11, Subject: "Your order has shipped", ReceivedAt: daysAgo(1), TrackingNumber: "RR123456785CN", Title: "Headphones"})
	pcase := a.ok(a.alice, "POST", "/api/v1/parcels", map[string]any{"title": "Case", "status": "pickup"})
	boots := a.ok(a.alice, "POST", "/api/v1/parcels", map[string]any{"title": "Boots", "status": "exception"})

	// Bob names Alice's things: they do not wait for him, and stay as they are
	for i, c := range [][3]string{{"email", email, "add"}, {"email", email, "dismiss"}, {"pickup", id(pcase), "delivered"}, {"problem", id(boots), "delivered"}, {"problem", id(boots), "archive"}} {
		if e := a.decide(404, a.bob, "bob-tries-000000"+itoa(int64(i)), c[0], c[1], c[2]); e["error"] != core.ErrNotWaiting.Error() {
			t.Fatalf("bob %v: %v", c, e)
		}
	}
	if st, pid := a.findState(a.alice, email); st != "new" || pid != 0 {
		t.Fatalf("alice's email: %s %v", st, pid)
	}
	if a.parcelCount(a.bob) != 0 || a.parcelCount(a.alice) != 2 {
		t.Fatal("a parcel was added")
	}
	for _, p := range []map[string]any{pcase, boots} {
		if got := a.ok(a.alice, "GET", "/api/v1/parcels/"+id(p), nil); got["status"] != p["status"] || got["archived"] != false || got["events"] != nil {
			t.Fatalf("alice's %v changed: %v", p["title"], got)
		}
	}
	// a request id Alice used is nothing to Bob: he gets no answer of hers
	d := a.decide(200, a.alice, "shared-request-0001", "email", email, "add")
	if e := a.decide(404, a.bob, "shared-request-0001", "email", email, "add"); e["url"] != nil || e["line"] != nil {
		t.Fatalf("bob got alice's answer: %v (hers: %v)", e, d)
	}
	if w := a.ok(a.alice, "GET", "/api/v1/pocket/waiting", nil); num(w, "total") != 2 {
		t.Fatalf("alice after bob: %v", w)
	}
}

func TestWaitingLinkScopes(t *testing.T) {
	a, _ := newCapApp(t)
	email := a.found("Alice", store.Find{MailMessageID: 11, Subject: "Your order has shipped", ReceivedAt: daysAgo(1), TrackingNumber: "RR123456785CN", Title: "Headphones"})
	boots := a.ok(a.alice, "POST", "/api/v1/parcels", map[string]any{"title": "Boots", "status": "exception"})
	a.ok(a.bob, "POST", "/api/v1/parcels", map[string]any{"title": "Bob's boots", "status": "exception"})
	body := map[string]any{"request_id": "link-decide-0000001", "kind": "problem", "id": id(boots), "action": "archive"}
	cases := []struct {
		tok, method, path string
		want              int
	}{
		// pocket:waiting reads the list and nothing else
		{"pcx_alice_waiting", "GET", "/api/v1/pocket/waiting", 200},
		{"pcx_alice_waiting", "GET", "/api/v1/auth/me", 200},
		{"pcx_alice_waiting", "POST", "/api/v1/pocket/waiting", 403},
		{"pcx_alice_waiting", "GET", "/api/v1/pocket/widget", 403},
		{"pcx_alice_waiting", "GET", "/api/v1/summary", 403},
		{"pcx_alice_waiting", "GET", "/api/v1/parcels", 403},
		{"pcx_alice_waiting", "GET", "/api/v1/parcels/" + id(boots), 403},
		{"pcx_alice_waiting", "GET", "/api/v1/finds", 403},
		{"pcx_alice_waiting", "POST", "/api/v1/finds/" + email + "/add", 403},
		{"pcx_alice_waiting", "POST", "/api/v1/parcels/" + id(boots) + "/delivered", 403},
		// pocket:decide decides and nothing else: not even the list
		{"pcx_alice_decide", "GET", "/api/v1/pocket/waiting", 403},
		{"pcx_alice_decide", "GET", "/api/v1/parcels", 403},
		{"pcx_alice_decide", "GET", "/api/v1/finds", 403},
		{"pcx_alice_decide", "POST", "/api/v1/finds/" + email + "/add", 403},
		{"pcx_alice_decide", "POST", "/api/v1/finds/" + email + "/dismiss", 403},
		{"pcx_alice_decide", "POST", "/api/v1/parcels/" + id(boots) + "/delivered", 403},
		{"pcx_alice_decide", "PUT", "/api/v1/parcels/" + id(boots), 403},
		{"pcx_alice_decide", "DELETE", "/api/v1/parcels/" + id(boots), 403},
		{"pcx_alice_decide", "POST", "/api/v1/parcels", 403},
		{"pcx_alice_decide", "POST", "/api/v1/pocket/capture", 403},
		// the other scopes do not open the list or a decision
		{"pcx_alice_read", "GET", "/api/v1/pocket/waiting", 403},
		{"pcx_alice_write", "POST", "/api/v1/pocket/waiting", 403},
		{"pcx_alice_widget", "GET", "/api/v1/pocket/waiting", 403},
		{"pcx_alice_capture", "POST", "/api/v1/pocket/waiting", 403},
		// through the link as Bob, Alice's parcel does not wait
		{"pcx_bob_decide", "POST", "/api/v1/pocket/waiting", 404},
		{"pcx_alice_decide", "POST", "/api/v1/pocket/waiting", 200},
	}
	for _, c := range cases {
		var b any
		if c.method != "GET" {
			b = body
		}
		if code, m, _ := a.call(c.tok, c.method, c.path, b); code != c.want {
			t.Errorf("%s %s %s → %d, want %d (%v)", c.tok, c.method, c.path, code, c.want, m)
		}
	}
	// nothing but the one decision happened
	if got := a.ok(a.alice, "GET", "/api/v1/parcels/"+id(boots), nil); got["archived"] != true || got["status"] != "exception" {
		t.Fatalf("decided through the link: %v", got)
	}
	if st, _ := a.findState(a.alice, email); st != "new" || a.parcelCount(a.alice) != 1 {
		t.Fatalf("the email was answered: %s", st)
	}
	// through the link, as the person: their own things only
	if w := a.ok("pcx_alice_waiting", "GET", "/api/v1/pocket/waiting", nil); strings.Join(waitingIDs(t, w), " ") != "email:"+email {
		t.Fatalf("alice through the link: %v", w)
	}
	if w := a.ok("pcx_bob_waiting", "GET", "/api/v1/pocket/waiting", nil); len(items(t, w)) != 1 || items(t, w)[0]["title"] != "Bob's boots" {
		t.Fatalf("bob through the link: %v", w)
	}
	// an email accepted through the link is the person's own parcel, added from their email
	d := a.expect(200, "pcx_alice_decide", "POST", "/api/v1/pocket/waiting", map[string]any{"request_id": "link-decide-0000002", "kind": "email", "id": email, "action": "add"})
	if p := a.ok(a.alice, "GET", "/api/v1"+d["url"].(string), nil); p["source"] != "mail" || p["title"] != "Headphones" {
		t.Fatalf("added through the link: %v", p)
	}

	// the same, asked of the rule itself
	req := func(method, path string) bool {
		return linkAllows([]string{core.ScopeWaiting}, httptest.NewRequest(method, path, nil))
	}
	dec := func(method, path string) bool {
		return linkAllows([]string{core.ScopeDecide}, httptest.NewRequest(method, path, nil))
	}
	if !req("GET", core.WaitingPath) || req("POST", core.WaitingPath) || req("GET", "/api/v1/parcels") || req("PUT", core.WaitingPath) {
		t.Error("pocket:waiting opens more than GET " + core.WaitingPath)
	}
	if !dec("POST", core.WaitingPath) || dec("GET", core.WaitingPath) || dec("POST", "/api/v1/parcels") || dec("DELETE", core.WaitingPath) {
		t.Error("pocket:decide opens more than POST " + core.WaitingPath)
	}
}
