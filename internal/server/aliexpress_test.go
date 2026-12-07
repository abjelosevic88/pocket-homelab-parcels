package server

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/abjelosevic88/pocket-homelab-parcels/internal/pocket"
	"github.com/abjelosevic88/pocket-homelab-parcels/internal/track"
)

func aliRows(t *testing.T, r map[string]any) map[string]map[string]any {
	t.Helper()
	out := map[string]map[string]any{}
	for _, o := range r["orders"].([]any) {
		m := o.(map[string]any)
		key := m["order_number"].(string)
		if n, _ := m["tracking_number"].(string); n != "" && out[key] != nil {
			key += "/" + n
		}
		out[key] = m
	}
	return out
}

// ticked are the rows the page would send back: offered ticked, to add or update.
func ticked(r map[string]any) []any {
	var out []any
	for _, o := range r["orders"].([]any) {
		if m := o.(map[string]any); m["tick"] == true {
			out = append(out, m)
		}
	}
	return out
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for i := 0; i < 100; i++ {
		if ok() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("never happened: %s", what)
}

// Orders come from AliExpress as data, their tracking numbers from
// AliExpress's own tracking data, and where each parcel is from the
// carrier. No word AliExpress shows is read: the same orders in any
// language import the same.
func TestAliExpressImport(t *testing.T) {
	a := newApp(t, nil)
	ctx := context.Background()
	uid := a.ids["Alice"]
	day := func(ago int) string { return time.Now().AddDate(0, 0, -ago).Format("2006-01-02") }
	ms := func(ago int) int64 { return time.Now().AddDate(0, 0, -ago).UnixMilli() }
	at := func(ago int) string { return time.Now().AddDate(0, 0, -ago).UTC().Format(time.RFC3339) }
	// the carrier knows two of the parcels: one on its way, one that came
	a.s.cainiao = &fakeCainiao{res: map[string]*track.Result{
		"LP00712345678901": {Number: "LP00712345678901", Found: true, Status: track.StatusInTransit, Text: "Departed from country of origin", At: at(2),
			Events: []track.Event{{At: at(4), Status: track.StatusInTransit, Description: "Received by logistics company"}, {At: at(2), Status: track.StatusInTransit, Description: "Departed from country of origin"}}},
		"LP00700000000002": {Number: "LP00700000000002", Found: true, Status: track.StatusDelivered, Text: "Delivered", At: at(60),
			Events: []track.Event{{At: at(70), Status: track.StatusInTransit, Description: "Departed"}, {At: at(60), Status: track.StatusDelivered, Description: "Delivered"}}},
	}}
	orders := []map[string]any{
		// shipped, the carrier follows it
		{"order_number": "3077643681796097", "title": "Guitar Luthier Tools Kit", "store": "Shop1104699029 Store", "total": "US $30.64", "currency": "USD", "ordered_ms": ms(20)},
		// not shipped yet, placed yesterday; its day comes as words in French
		{"order_number": "3078307379366097", "title": "Powerbank", "items": 2, "total": "28,42 $CA", "currency": "CAD", "date": time.Now().AddDate(0, 0, -1).Format("2006-01-02")},
		// came two months ago
		{"order_number": "3075898066656097", "title": "USB cable", "total": "US $2.00", "ordered_ms": ms(75)},
		// cancelled last spring: no tracking number, long ago
		{"order_number": "3070000000000001", "title": "Phone case", "total": "US $1.99", "ordered_ms": ms(200)},
		// shipped by a carrier Cainiao knows nothing of; AliExpress shows its steps
		{"order_number": "3079000000000005", "title": "Desk lamp", "total": "€12.00", "ordered_ms": ms(10)},
		{"order_number": "not an order", "title": "junk"},
	}
	page := map[string]any{"url": "https://www.aliexpress.com/p/order/index.html", "orders": orders}

	// first the orders alone: AliExpress is still to be asked for the numbers
	first := aliRows(t, a.ok(a.alice, "POST", "/api/v1/import/aliexpress/read", page))
	if len(first) != 5 {
		t.Fatalf("want 5 orders, got %v", first)
	}
	for k, m := range first {
		if m["wants_tracking"] != true || m["action"] != "add" {
			t.Errorf("%s before asking: %v", k, m)
		}
	}

	// then with what AliExpress answered
	page["tracking"] = []map[string]any{
		{"order_number": "3077643681796097", "packages": []map[string]any{{"number": "LP00712345678901", "service": "AliExpress Selection Standard"}}},
		{"order_number": "3078307379366097", "packages": []any{}},
		{"order_number": "3075898066656097", "packages": []map[string]any{{"number": "lp 0070 0000 0000 02"}}},
		{"order_number": "3070000000000001", "packages": []any{}},
		{"order_number": "3079000000000005", "packages": []map[string]any{{"number": "SELLER123456789", "service": "Seller's Shipping Method",
			"events": []map[string]any{{"ms": ms(3), "text": "Arrived at sorting center", "place": "Liège"}, {"ms": ms(6), "text": "Shipped"}, {"ms": 12, "text": "nonsense time"}}}}},
	}
	read := a.ok(a.alice, "POST", "/api/v1/import/aliexpress/read", page)
	rows := aliRows(t, read)
	check := func(order string, tick bool, why, status string) {
		t.Helper()
		m := rows[order]
		if m == nil || m["action"] != "add" || m["tick"] != tick || m["why"] != why || m["status"] != status || m["wants_tracking"] == true {
			t.Errorf("%s = %v, want tick=%v why=%q status=%q", order, m, tick, why, status)
		}
	}
	check("3077643681796097", true, "On its way", "in_transit")
	check("3078307379366097", true, "No tracking number yet", "")
	check("3075898066656097", false, "Already delivered", "delivered")
	check("3070000000000001", false, "No tracking number yet", "")
	check("3079000000000005", true, "Has a tracking number", "")
	if m := rows["3078307379366097"]; m["title"] != "Powerbank + 1 more" || num(m, "price") != 2842 || m["currency"] != "CAD" || m["ordered_on"] != day(1) {
		t.Errorf("powerbank = %v", m)
	}
	if m := rows["3075898066656097"]; m["tracking_number"] != "LP00700000000002" {
		t.Errorf("number not normalized: %v", m)
	}

	// the ticked ones come in
	res := a.ok(a.alice, "POST", "/api/v1/import/aliexpress", map[string]any{"orders": ticked(read)})
	if num(res, "added") != 3 || num(res, "skipped") != 0 {
		t.Fatalf("import = %v", res)
	}
	guitar, err := a.st.ParcelByOrder(ctx, uid, "3077643681796097", false)
	if err != nil {
		t.Fatal(err)
	}
	if guitar.Title != "Guitar Luthier Tools Kit" || guitar.Shop != "AliExpress" || guitar.Price == nil || *guitar.Price != 3064 || guitar.Currency != "USD" ||
		guitar.OrderedOn != day(20) || guitar.Source != "aliexpress" || guitar.TrackingNumber != "LP00712345678901" || guitar.Carrier != "cainiao" || guitar.Provider != "cainiao" {
		t.Errorf("guitar = %+v", guitar)
	}
	// the carrier's steps arrive by themselves
	waitFor(t, "the carrier's steps", func() bool {
		p, _ := a.st.GetParcel(ctx, uid, guitar.ID)
		return p.Status == track.StatusInTransit && p.StatusText == "Departed from country of origin"
	})
	if bank, _ := a.st.ParcelByOrder(ctx, uid, "3078307379366097", false); bank == nil || bank.Status != "pending" || bank.TrackingNumber != "" {
		t.Errorf("powerbank = %+v", bank)
	}
	// no carrier knows the lamp: AliExpress's own steps are its journey
	lamp, _ := a.st.ParcelByOrder(ctx, uid, "3079000000000005", false)
	if lamp == nil || lamp.Status != track.StatusInTransit || lamp.StatusText != "Arrived at sorting center" || lamp.Location != "Liège" {
		t.Fatalf("lamp = %+v", lamp)
	}
	if evs, _ := a.st.ListEvents(ctx, uid, lamp.ID); len(evs) != 3 {
		t.Errorf("lamp steps = %+v", evs)
	}

	// the same page again changes nothing; only the powerbank is still asked about
	delete(page, "tracking")
	again := aliRows(t, a.ok(a.alice, "POST", "/api/v1/import/aliexpress/read", page))
	if again["3077643681796097"]["action"] != "same" || again["3077643681796097"]["wants_tracking"] == true || again["3078307379366097"]["action"] != "same" || again["3078307379366097"]["wants_tracking"] != true {
		t.Errorf("second read = %v", again)
	}

	// it shipped in two packages: the parcel gets the first number, the second is a new parcel
	page["tracking"] = []map[string]any{{"order_number": "3078307379366097", "packages": []map[string]any{{"number": "LP00799999999991"}, {"number": "LP00799999999992"}}}}
	shipped := a.ok(a.alice, "POST", "/api/v1/import/aliexpress/read", page)
	sr := aliRows(t, shipped)
	if sr["3078307379366097"]["action"] != "update" || sr["3078307379366097/LP00799999999992"]["action"] != "add" || num(sr["3078307379366097/LP00799999999992"], "packages") != 2 {
		t.Fatalf("two packages = %v", sr)
	}
	if res := a.ok(a.alice, "POST", "/api/v1/import/aliexpress", map[string]any{"orders": ticked(shipped)}); num(res, "updated") != 1 || num(res, "added") != 1 {
		t.Fatalf("two packages import = %v", res)
	}
	both, _ := a.st.ParcelsByOrder(ctx, uid, "3078307379366097")
	if len(both) != 2 || both[0].TrackingNumber != "LP00799999999991" || both[1].TrackingNumber != "LP00799999999992" || both[1].Title != "Powerbank + 1 more (package 2 of 2)" || both[1].Price != nil || both[0].Price == nil {
		t.Errorf("two packages = %+v", both)
	}
	// and once more: nothing new, nothing doubled
	third := a.ok(a.alice, "POST", "/api/v1/import/aliexpress/read", page)
	if n := len(ticked(third)); n != 0 {
		t.Errorf("third read still offers %d: %v", n, third)
	}
	if res := a.ok(a.alice, "POST", "/api/v1/import/aliexpress", map[string]any{"orders": []any{aliRows(t, third)["3078307379366097"], aliRows(t, third)["3077643681796097"]}}); num(res, "added") != 0 || num(res, "updated") != 0 || num(res, "unchanged") != 2 {
		t.Errorf("third import = %v", res)
	}

	// the parcel that came long ago, ticked by hand: added as delivered, with its journey
	old := rows["3075898066656097"]
	if res := a.ok(a.alice, "POST", "/api/v1/import/aliexpress", map[string]any{"orders": []any{old}}); num(res, "added") != 1 {
		t.Fatalf("old parcel import = %v", res)
	}
	cable, _ := a.st.ParcelByOrder(ctx, uid, "3075898066656097", false)
	if cable == nil || cable.Status != track.StatusDelivered || cable.DeliveredAt == "" || cable.Provider != "" {
		t.Fatalf("cable = %+v", cable)
	}
	if evs, _ := a.st.ListEvents(ctx, uid, cable.ID); len(evs) != 3 {
		t.Errorf("cable steps = %+v", evs)
	}

	// Bob's orders are his own: Alice's order is new to him
	if got := aliRows(t, a.ok(a.bob, "POST", "/api/v1/import/aliexpress/read", page)); got["3077643681796097"]["action"] != "add" {
		t.Errorf("Bob's plan = %v", got)
	}
	// nonsense from the browser is left out
	if res := a.ok(a.alice, "POST", "/api/v1/import/aliexpress", map[string]any{"orders": []any{map[string]any{"order_number": "drop table"}, map[string]any{}}}); num(res, "skipped") != 2 {
		t.Errorf("bad orders = %v", res)
	}
}

// A page pasted in (a phone, no bookmarks bar): orders are found by their
// numbers, in a language Parcels knows no word of, and nothing is claimed
// about where they are.
func TestAliExpressPaste(t *testing.T) {
	a := newApp(t, nil)
	ctx := context.Background()
	a.ok(a.alice, "PUT", "/api/v1/settings", map[string]any{"track_cainiao": false})
	today := time.Now().Format("02.01.2006")
	text := "Narudžbe\nIsporučeno\n12.03.2025\n8190123456789012 Kopiraj\nBežične slušalice s kutijom za punjenje\n€9.99\nNa putu\n" + today + "\n8190123456789999 Kopiraj\nUSB kabel dva metra brzo punjenje\n€2.10\n"
	read := a.ok(a.alice, "POST", "/api/v1/import/aliexpress/read", map[string]any{"text": text})
	rows := aliRows(t, read)
	if len(rows) != 2 || rows["8190123456789012"]["tick"] != false || rows["8190123456789999"]["tick"] != true || rows["8190123456789999"]["why"] != "No tracking number on this page" {
		t.Fatalf("plan = %v", rows)
	}
	if res := a.ok(a.alice, "POST", "/api/v1/import/aliexpress", map[string]any{"orders": ticked(read)}); num(res, "added") != 1 {
		t.Fatalf("import = %v", res)
	}
	// a shipping email naming the order gives it its number
	st, _ := a.st.GetSettings(ctx, a.ids["Alice"])
	var sr scanResult
	a.s.readEmail(ctx, a.ids["Alice"], st, pocket.MessageFull{
		Message: pocket.Message{ID: 41, Subject: "Order 8190123456789999: shipped", From: pocket.Address{Name: "AliExpress", Addr: "transaction@notice.aliexpress.com"}, Date: "2026-11-25T10:00:00Z"},
		Text:    "Your order has shipped.\nOrder ID: 8190123456789999\nTracking number: RR123456785CN\nTrack order",
	}, &sr)
	if sr.Updated != 1 || sr.Found != 0 {
		t.Errorf("email scan = %+v", sr)
	}
	if p, _ := a.st.ParcelByOrder(ctx, a.ids["Alice"], "8190123456789999", false); p == nil || p.TrackingNumber != "RR123456785CN" {
		t.Errorf("after the email: %+v", p)
	}
	// an order's tracking page pasted: its number is known by its shape
	tr := aliRows(t, a.ok(a.alice, "POST", "/api/v1/import/aliexpress/read", map[string]any{"text": "Broj za praćenje\nLP00712345678901\nKopiraj", "url": "https://www.aliexpress.com/p/tracking/index.html?tradeOrderId=8190123456789012"}))
	if m := tr["8190123456789012"]; m == nil || m["tracking_number"] != "LP00712345678901" || m["tick"] != true {
		t.Errorf("tracking page = %v", tr)
	}
}

// An order AliExpress itself calls done, by its codes (never its words),
// is offered as arrived; so is a parcel whose carrier news stopped long
// ago, as Cainiao's does at the hand-over to the destination's post.
func TestAliExpressDone(t *testing.T) {
	a := newApp(t, nil)
	ctx := context.Background()
	uid := a.ids["Alice"]
	ms := func(ago int) int64 { return time.Now().AddDate(0, 0, -ago).UnixMilli() }
	at := func(ago int) string { return time.Now().AddDate(0, 0, -ago).UTC().Format(time.RFC3339) }
	handedOver := func(n string, ago int) *track.Result {
		return &track.Result{Number: n, Found: true, Status: track.StatusInTransit, Text: "Arrived at linehaul office", At: at(ago),
			Events: []track.Event{{At: at(ago + 10), Status: track.StatusInTransit, Description: "Departed"}, {At: at(ago), Status: track.StatusInTransit, Description: "Arrived at linehaul office"}}}
	}
	a.s.cainiao = &fakeCainiao{res: map[string]*track.Result{
		"UW930064755KG": handedOver("UW930064755KG", 90), "UW930062003KG": handedOver("UW930062003KG", 90),
		"UW930002248KG": handedOver("UW930002248KG", 5), "UO255652395DO": handedOver("UO255652395DO", 5),
	}}
	pkg := func(n string, codes ...string) []map[string]any {
		return []map[string]any{{"number": n, "codes": codes}}
	}
	page := map[string]any{
		"orders": []map[string]any{
			{"order_number": "3075898066656097", "title": "Completed, carrier quiet", "ordered_ms": ms(110), "codes": []string{"FINISH", "COMMON"}},
			{"order_number": "3075606517026097", "title": "No codes, carrier quiet", "ordered_ms": ms(110)},
			{"order_number": "3075189641536097", "title": "Package says signed", "ordered_ms": ms(20)},
			{"order_number": "3072816127586097", "title": "Cancelled", "ordered_ms": ms(20), "codes": []string{"IN_CANCEL"}},
			{"order_number": "3078307379366097", "title": "On its way", "ordered_ms": ms(10), "codes": []string{"WAIT_BUYER_ACCEPT_GOODS", "TRACKING"}},
			// as the real orders page gives it: buttons' codes, the status a number
			{"order_number": "3071111111111097", "title": "Over, shipped", "ordered_ms": ms(60), "codes": []string{"REPURCHASE", "DELETE", "ORDER_STATUS_8"}},
			{"order_number": "3071111111112097", "title": "Over, never shipped", "ordered_ms": ms(60), "codes": []string{"REPURCHASE", "DELETE"}},
			{"order_number": "3071111111113097", "title": "Awaiting delivery", "ordered_ms": ms(8), "codes": []string{"TRACKING", "CONFIRM_GOODS"}},
		},
		"tracking": []map[string]any{
			{"order_number": "3075898066656097", "packages": pkg("UW930064755KG")},
			{"order_number": "3075606517026097", "packages": pkg("UW930062003KG")},
			{"order_number": "3075189641536097", "packages": pkg("UW930002248KG", "SIGN")},
			{"order_number": "3072816127586097", "packages": []any{}},
			{"order_number": "3078307379366097", "packages": pkg("UO255652395DO", "LH_ARRIVE")},
			{"order_number": "3071111111111097", "packages": pkg("LV901133189KG")},
			{"order_number": "3071111111112097", "packages": []any{}},
			{"order_number": "3071111111113097", "packages": pkg("LP00712345678901")},
		},
	}
	read := a.ok(a.alice, "POST", "/api/v1/import/aliexpress/read", page)
	rows := aliRows(t, read)
	want := map[string]struct {
		tick bool
		why  string
	}{
		"3075898066656097": {false, "Completed on AliExpress"},
		"3075606517026097": {false, "No news since " + time.Now().AddDate(0, 0, -90).Format("2 Jan 2006")},
		"3075189641536097": {false, "Already delivered"},
		"3072816127586097": {false, "Cancelled on AliExpress"},
		"3078307379366097": {true, "On its way"},
		"3071111111111097": {false, "Completed on AliExpress"},
		"3071111111112097": {false, "Order closed on AliExpress"},
		"3071111111113097": {true, "Has a tracking number"},
	}
	for order, w := range want {
		if m := rows[order]; m == nil || m["tick"] != w.tick || m["why"] != w.why {
			t.Errorf("%s = %v, want tick=%v why=%q", order, m, w.tick, w.why)
		}
	}

	// ticked anyway, a completed order comes in as arrived, with the carrier's steps
	var done []any
	for _, o := range read["orders"].([]any) {
		if m := o.(map[string]any); m["order_number"] == "3075898066656097" || m["order_number"] == "3078307379366097" {
			done = append(done, m)
		}
	}
	if res := a.ok(a.alice, "POST", "/api/v1/import/aliexpress", map[string]any{"orders": done}); num(res, "added") != 2 {
		t.Fatalf("import = %v", res)
	}
	p, _ := a.st.ParcelByOrder(ctx, uid, "3075898066656097", false)
	if p == nil || p.Status != track.StatusDelivered || p.StatusText != "Completed on AliExpress" || p.DeliveredAt == "" || track.ParseTime(p.DeliveredAt).After(time.Now().AddDate(0, 0, -89)) {
		t.Fatalf("completed = %+v", p)
	}
	if evs, _ := a.st.ListEvents(ctx, uid, p.ID); len(evs) < 2 {
		t.Errorf("completed has %d steps", len(evs))
	}

	// the one on its way completes later: reading again marks it arrived
	page["orders"].([]map[string]any)[4]["codes"] = []string{"FINISH"}
	rows = aliRows(t, a.ok(a.alice, "POST", "/api/v1/import/aliexpress/read", page))
	m := rows["3078307379366097"]
	if m["action"] != "update" || m["tick"] != true || m["why"] != "marks it arrived" {
		t.Fatalf("completed later = %v", m)
	}
	a.ok(a.alice, "POST", "/api/v1/import/aliexpress", map[string]any{"orders": []any{m}})
	if p, _ := a.st.ParcelByOrder(ctx, uid, "3078307379366097", false); p == nil || p.Status != track.StatusDelivered || p.StatusText != "Completed on AliExpress" {
		t.Errorf("after update = %+v", p)
	}
}

// Parcels already followed when their orders end on AliExpress: the one
// that was shipped arrived, the one never shipped leaves the list.
func TestAliExpressEndedLater(t *testing.T) {
	a := newApp(t, nil)
	ctx := context.Background()
	uid := a.ids["Alice"]
	a.s.cainiao = &fakeCainiao{res: map[string]*track.Result{}}
	ms := time.Now().AddDate(0, 0, -20).UnixMilli()
	orders := []map[string]any{
		{"order_number": "3072222222221097", "title": "Shipped", "ordered_ms": ms, "codes": []string{"TRACKING", "CONFIRM_GOODS"}},
		{"order_number": "3072222222222097", "title": "Not shipped", "ordered_ms": ms, "codes": []string{"MODIFY_ADDRESS"}},
	}
	page := map[string]any{"orders": orders, "tracking": []map[string]any{
		{"order_number": "3072222222221097", "packages": []map[string]any{{"number": "LV901133189KG"}}},
		{"order_number": "3072222222222097", "packages": []any{}},
	}}
	if res := a.ok(a.alice, "POST", "/api/v1/import/aliexpress", map[string]any{"orders": ticked(a.ok(a.alice, "POST", "/api/v1/import/aliexpress/read", page))}); num(res, "added") != 2 {
		t.Fatalf("first import = %v", res)
	}
	// both orders are over now; the page asks nothing more of AliExpress
	orders[0]["codes"], orders[1]["codes"] = []string{"REPURCHASE", "DELETE"}, []string{"REPURCHASE", "DELETE"}
	delete(page, "tracking")
	read := a.ok(a.alice, "POST", "/api/v1/import/aliexpress/read", page)
	rows := aliRows(t, read)
	if m := rows["3072222222221097"]; m["action"] != "update" || m["tick"] != true || m["why"] != "marks it arrived" {
		t.Errorf("shipped = %v", m)
	}
	if m := rows["3072222222222097"]; m["action"] != "update" || m["tick"] != true || m["why"] != "closes it: the order ended on AliExpress without a tracking number" {
		t.Errorf("not shipped = %v", m)
	}
	if res := a.ok(a.alice, "POST", "/api/v1/import/aliexpress", map[string]any{"orders": ticked(read)}); num(res, "updated") != 2 {
		t.Fatalf("second import = %v", res)
	}
	if p, _ := a.st.ParcelByOrder(ctx, uid, "3072222222221097", false); p == nil || p.Status != track.StatusDelivered || p.Archived {
		t.Errorf("shipped after = %+v", p)
	}
	if p, _ := a.st.ParcelByOrder(ctx, uid, "3072222222222097", true); p == nil || !p.Archived || p.Status == track.StatusDelivered {
		t.Errorf("not shipped after = %+v", p)
	}
	// and reading once more changes nothing
	for k, m := range aliRows(t, a.ok(a.alice, "POST", "/api/v1/import/aliexpress/read", page)) {
		if m["action"] != "same" {
			t.Errorf("third read %s = %v", k, m)
		}
	}
}

// AliExpress often sends several orders in one package, under one tracking
// number: that is one parcel, named after what it holds, and no order is lost.
func TestAliExpressSharedPackage(t *testing.T) {
	a := newApp(t, nil)
	ctx := context.Background()
	uid := a.ids["Alice"]
	a.s.cainiao = &fakeCainiao{res: map[string]*track.Result{}}
	ms := time.Now().AddDate(0, 0, -6).UnixMilli()
	box := func(order string) map[string]any {
		return map[string]any{"order_number": order, "packages": []map[string]any{{"number": "CAINIAO123456789012"}}}
	}
	page := map[string]any{
		"orders": []map[string]any{
			{"order_number": "3073333333331097", "title": "Screwdriver", "store": "Tools Store", "total": "US $3.10", "currency": "USD", "ordered_ms": ms, "codes": []string{"TRACKING", "CONFIRM_GOODS"}},
			{"order_number": "3073333333332097", "title": "Bits set", "store": "Bits Store", "total": "US $1.25", "currency": "USD", "ordered_ms": ms, "codes": []string{"TRACKING", "CONFIRM_GOODS"}},
			{"order_number": "3073333333333097", "title": "Lamp", "total": "US $9.00", "ordered_ms": ms, "codes": []string{"MODIFY_ADDRESS"}},
		},
		"tracking": []map[string]any{box("3073333333331097"), box("3073333333332097"), {"order_number": "3073333333333097", "packages": []any{}}},
	}
	read := a.ok(a.alice, "POST", "/api/v1/import/aliexpress/read", page)
	if n := len(read["orders"].([]any)); n != 2 {
		t.Fatalf("want 2 rows (one package + the lamp), got %d: %v", n, read["orders"])
	}
	m := aliRows(t, read)["3073333333331097"]
	if m == nil || m["title"] != "Screwdriver + Bits set" || num(m, "price") != 435 || m["tick"] != true || len(m["parts"].([]any)) != 2 {
		t.Fatalf("package = %v", m)
	}
	if res := a.ok(a.alice, "POST", "/api/v1/import/aliexpress", map[string]any{"orders": ticked(read)}); num(res, "added") != 2 {
		t.Fatalf("import = %v", res)
	}
	p, err := a.st.ParcelByNumber(ctx, uid, "CAINIAO123456789012")
	if err != nil {
		t.Fatal(err)
	}
	if p.Title != "Screwdriver + Bits set" || p.Price == nil || *p.Price != 435 || p.Notes != "" {
		t.Errorf("parcel = %+v", p)
	}
	// what it holds is its contents, order by order, not words in its notes
	if items, _ := a.st.ListItems(ctx, uid, p.ID); len(items) != 2 || items[1].Order != "3073333333332097" || items[1].Store != "Bits Store" || items[1].Title != "Bits set" || items[1].Price == nil || *items[1].Price != 125 {
		t.Errorf("items = %+v", items)
	}
	for k, m := range aliRows(t, a.ok(a.alice, "POST", "/api/v1/import/aliexpress/read", page)) {
		if m["action"] != "same" {
			t.Errorf("again %s = %v", k, m)
		}
	}
}

// Imported before Parcels knew packages could be shared: the parcel holds
// the first order only. Reading again adds the other order to it, and the
// other order's own parcel, waiting for a number, leaves the list.
func TestAliExpressSharedPackageLater(t *testing.T) {
	a := newApp(t, nil)
	ctx := context.Background()
	uid := a.ids["Alice"]
	a.s.cainiao = &fakeCainiao{res: map[string]*track.Result{}}
	ms := time.Now().AddDate(0, 0, -6).UnixMilli()
	one := map[string]any{"order_number": "3074444444441097", "title": "Screwdriver", "store": "Tools Store", "total": "US $3.10", "ordered_ms": ms}
	two := map[string]any{"order_number": "3074444444442097", "title": "Bits set", "store": "Bits Store", "total": "US $1.25", "ordered_ms": ms}
	// first the two orders apart: one shipped, one waiting
	first := map[string]any{"orders": []map[string]any{one, two}, "tracking": []map[string]any{
		{"order_number": "3074444444441097", "packages": []map[string]any{{"number": "CAINIAO123456789012"}}},
		{"order_number": "3074444444442097", "packages": []any{}},
	}}
	if res := a.ok(a.alice, "POST", "/api/v1/import/aliexpress", map[string]any{"orders": ticked(a.ok(a.alice, "POST", "/api/v1/import/aliexpress/read", first))}); num(res, "added") != 2 {
		t.Fatalf("first = %v", res)
	}
	// now AliExpress gives the second order the same number
	second := map[string]any{"orders": []map[string]any{one, two}, "tracking": []map[string]any{
		{"order_number": "3074444444441097", "packages": []map[string]any{{"number": "CAINIAO123456789012"}}},
		{"order_number": "3074444444442097", "packages": []map[string]any{{"number": "CAINIAO123456789012"}}},
	}}
	read := a.ok(a.alice, "POST", "/api/v1/import/aliexpress/read", second)
	rows := aliRows(t, read)
	if len(rows) != 1 {
		t.Fatalf("rows = %v", rows)
	}
	m := rows["3074444444441097"]
	if m["action"] != "update" || m["tick"] != true || m["why"] != "the order sent in the same package (3074444444442097)" {
		t.Fatalf("row = %v", m)
	}
	a.ok(a.alice, "POST", "/api/v1/import/aliexpress", map[string]any{"orders": ticked(read)})
	p, _ := a.st.ParcelByNumber(ctx, uid, "CAINIAO123456789012")
	if p == nil || p.Title != "Screwdriver + Bits set" || p.Notes != "" || p.StatusText == aliNoNumber {
		t.Errorf("parcel = %+v", p)
	}
	if items, _ := a.st.ListItems(ctx, uid, p.ID); len(items) != 2 || items[0].Order != "3074444444441097" || items[1].Order != "3074444444442097" {
		t.Errorf("items = %+v", items)
	}
	if w, _ := a.st.ParcelByOrder(ctx, uid, "3074444444442097", true); w == nil || !w.Archived {
		t.Errorf("waiting parcel = %+v", w)
	}
}

// An order added before it had a tracking number: when the number and
// AliExpress's steps come, the parcel shows them, not "no tracking number
// yet" (that placeholder is newer than every real step). What it holds is
// a list of items, not words in its notes.
func TestAliExpressNumberAndItemsLater(t *testing.T) {
	a := newApp(t, nil)
	ctx := context.Background()
	uid := a.ids["Alice"]
	a.s.cainiao = &fakeCainiao{res: map[string]*track.Result{}}
	ms := func(ago int) int64 { return time.Now().AddDate(0, 0, -ago).UnixMilli() }
	order := map[string]any{"order_number": "3075555555551097", "title": "HDMI-CEC board", "store": "Smlight Store", "total": "16,63 $CA", "currency": "CAD", "ordered_ms": ms(4),
		"codes": []string{"TRACKING", "CONFIRM_GOODS"},
		"lines": []map[string]any{
			{"title": "SLWF-08 HDMI-CEC controller", "variant": "Board only", "quantity": 1, "price": "12,40 $CA", "image": "//ae01.alicdn.com/kf/S1.jpg", "url": "//www.aliexpress.com/item/1005001.html", "product_id": "1005001"},
			{"title": "USB cable", "quantity": 2, "price": "2,11 $CA", "image": "javascript:alert(1)", "url": "http://evil.example/x", "product_id": "1005002"},
		}}
	first := map[string]any{"orders": []map[string]any{order}, "tracking": []map[string]any{{"order_number": "3075555555551097", "packages": []any{}}}}
	if res := a.ok(a.alice, "POST", "/api/v1/import/aliexpress", map[string]any{"orders": ticked(a.ok(a.alice, "POST", "/api/v1/import/aliexpress/read", first))}); num(res, "added") != 1 {
		t.Fatalf("first = %v", res)
	}
	p, _ := a.st.ParcelByOrder(ctx, uid, "3075555555551097", false)
	items, _ := a.st.ListItems(ctx, uid, p.ID)
	if len(items) != 2 || items[0].Title != "SLWF-08 HDMI-CEC controller" || items[0].Variant != "Board only" || items[0].Image != "https://ae01.alicdn.com/kf/S1.jpg" ||
		items[0].URL != "https://www.aliexpress.com/item/1005001.html" || items[0].Price == nil || *items[0].Price != 1240 || items[0].Currency != "CAD" || items[0].Store != "Smlight Store" ||
		items[1].Quantity != 2 || items[1].Image != "" || items[1].URL != "" || items[0].Paid == nil || *items[0].Paid != 1663 || *items[1].Paid != 1663 {
		t.Fatalf("items = %+v", items)
	}
	if p.Notes != "" {
		t.Errorf("notes = %q", p.Notes)
	}
	// notes an older Parcels wrote go when the order is read again
	p.Notes = "AliExpress store: Smlight Store\nShipped with: AliExpress Standard Shipping"
	if err := a.st.UpdateParcel(ctx, uid, p); err != nil {
		t.Fatal(err)
	}
	// the number and the steps arrive
	second := map[string]any{"orders": []map[string]any{order}, "tracking": []map[string]any{{"order_number": "3075555555551097", "packages": []map[string]any{{
		"number": "CAINIAO123456789012", "service": "Expédition standard AliExpress",
		"events": []map[string]any{{"ms": ms(1), "text": "Arrivé à l'aéroport d'origine", "place": "Shenzhen"}, {"ms": ms(2), "text": "A quitté le centre de tri"}}}}}}}
	read := a.ok(a.alice, "POST", "/api/v1/import/aliexpress/read", second)
	m := aliRows(t, read)["3075555555551097"]
	if m["action"] != "update" || m["tick"] != true || m["fills"] != true {
		t.Fatalf("second = %v", m)
	}
	a.ok(a.alice, "POST", "/api/v1/import/aliexpress", map[string]any{"orders": ticked(read)})
	p, _ = a.st.GetParcel(ctx, uid, p.ID)
	if p.TrackingNumber != "CAINIAO123456789012" || p.Status != track.StatusInTransit || p.StatusText != "Arrivé à l'aéroport d'origine" || p.Location != "Shenzhen" {
		t.Errorf("after the number = %+v", p)
	}
	if items, _ := a.st.ListItems(ctx, uid, p.ID); len(items) != 2 || items[0].Service != "Expédition standard AliExpress" || items[0].Image == "" {
		t.Errorf("items doubled or lost: %+v", items)
	}
	if p.Notes != "" {
		t.Errorf("old notes kept: %q", p.Notes)
	}
	// the person's own notes are never touched, even beside such a line
	p.Notes = "Gift for Ana\nShipped with: whatever"
	if err := a.st.UpdateParcel(ctx, uid, p); err != nil {
		t.Fatal(err)
	}
	if m := aliRows(t, a.ok(a.alice, "POST", "/api/v1/import/aliexpress/read", second))["3075555555551097"]; m["action"] != "same" {
		t.Errorf("own notes = %v", m)
	}
	if m := aliRows(t, a.ok(a.alice, "POST", "/api/v1/import/aliexpress/read", second))["3075555555551097"]; m["action"] != "same" {
		t.Errorf("third = %v", m)
	}
	// a pasted page later (no lines, no pictures) loses nothing
	pasted := map[string]any{"orders": []map[string]any{{"order_number": "3075555555551097", "title": "HDMI-CEC board", "store": "Smlight Store", "ordered_ms": ms(4)}},
		"tracking": []map[string]any{{"order_number": "3075555555551097", "packages": []map[string]any{{"number": "CAINIAO123456789012", "service": "Other service"}}}}}
	if r := a.ok(a.alice, "POST", "/api/v1/import/aliexpress/read", pasted); len(ticked(r)) > 0 {
		a.ok(a.alice, "POST", "/api/v1/import/aliexpress", map[string]any{"orders": ticked(r)})
	}
	if items, _ := a.st.ListItems(ctx, uid, p.ID); len(items) != 2 || items[0].Image == "" || items[0].Service != "Other service" {
		t.Errorf("after a pasted page: %+v", items)
	}
	if p, _ = a.st.GetParcel(ctx, uid, p.ID); p.Notes != "Gift for Ana\nShipped with: whatever" {
		t.Errorf("own notes changed: %q", p.Notes)
	}
	// and the detail page gets them
	if d := a.ok(a.alice, "GET", fmt.Sprintf("/api/v1/parcels/%d", p.ID), nil); len(d["items"].([]any)) != 2 {
		t.Errorf("detail items = %v", d["items"])
	}
}

// AliExpress is asked only about orders that may still be on their way,
// and an order it refused to answer for says so.
func TestAliExpressAsksLess(t *testing.T) {
	a := newApp(t, nil)
	a.s.cainiao = &fakeCainiao{res: map[string]*track.Result{}}
	ms := time.Now().AddDate(0, 0, -5).UnixMilli()
	page := map[string]any{"orders": []map[string]any{
		{"order_number": "3076666666661097", "title": "Over", "ordered_ms": ms, "codes": []string{"REPURCHASE", "DELETE"}},
		{"order_number": "3076666666662097", "title": "Cancelled", "ordered_ms": ms, "codes": []string{"IN_CANCEL"}},
		{"order_number": "3076666666663097", "title": "Shipped", "ordered_ms": ms, "codes": []string{"TRACKING", "CONFIRM_GOODS"}},
	}}
	rows := aliRows(t, a.ok(a.alice, "POST", "/api/v1/import/aliexpress/read", page))
	if rows["3076666666661097"]["wants_tracking"] == true || rows["3076666666662097"]["wants_tracking"] == true || rows["3076666666663097"]["wants_tracking"] != true {
		t.Fatalf("asked = %v", rows)
	}
	if rows["3076666666661097"]["why"] != "Order over on AliExpress" {
		t.Errorf("over = %v", rows["3076666666661097"])
	}
	page["tracking"] = []map[string]any{{"order_number": "3076666666663097", "packages": []any{}, "error": "FAIL_SYS_USER_VALIDATE::哎哟喂"}}
	m := aliRows(t, a.ok(a.alice, "POST", "/api/v1/import/aliexpress/read", page))["3076666666663097"]
	if m["why"] != "AliExpress gave no tracking number (FAIL_SYS_USER_VALIDATE::哎哟喂)" || m["tick"] != true {
		t.Errorf("refused = %v", m)
	}
}

// The package's parcel was added for the second of its orders: it still
// ends up priced at what both orders cost.
func TestAliExpressSharedPackagePrice(t *testing.T) {
	a := newApp(t, nil)
	ctx := context.Background()
	uid := a.ids["Alice"]
	a.s.cainiao = &fakeCainiao{res: map[string]*track.Result{}}
	ms := time.Now().AddDate(0, 0, -6).UnixMilli()
	one := map[string]any{"order_number": "3074444444441097", "title": "Screwdriver", "total": "US $3.10", "ordered_ms": ms}
	two := map[string]any{"order_number": "3074444444442097", "title": "Bits set", "total": "US $1.25", "ordered_ms": ms}
	first := map[string]any{"orders": []map[string]any{one, two}, "tracking": []map[string]any{
		{"order_number": "3074444444441097", "packages": []any{}},
		{"order_number": "3074444444442097", "packages": []map[string]any{{"number": "CAINIAO123456789012"}}},
	}}
	a.ok(a.alice, "POST", "/api/v1/import/aliexpress", map[string]any{"orders": ticked(a.ok(a.alice, "POST", "/api/v1/import/aliexpress/read", first))})
	second := map[string]any{"orders": []map[string]any{one, two}, "tracking": []map[string]any{
		{"order_number": "3074444444441097", "packages": []map[string]any{{"number": "CAINIAO123456789012"}}},
		{"order_number": "3074444444442097", "packages": []map[string]any{{"number": "CAINIAO123456789012"}}},
	}}
	a.ok(a.alice, "POST", "/api/v1/import/aliexpress", map[string]any{"orders": ticked(a.ok(a.alice, "POST", "/api/v1/import/aliexpress/read", second))})
	p, _ := a.st.ParcelByNumber(ctx, uid, "CAINIAO123456789012")
	if p == nil || p.Price == nil || *p.Price != 435 || p.OrderNumber != "3074444444442097" {
		t.Fatalf("parcel = %+v", p)
	}
	if w, _ := a.st.ParcelByOrder(ctx, uid, "3074444444441097", true); w == nil || !w.Archived {
		t.Errorf("waiting parcel = %+v", w)
	}
	// a package merged before this fix, priced at one order: reading heals it
	p.Price = ptr64(125)
	_ = a.st.UpdateParcel(ctx, uid, p)
	read := a.ok(a.alice, "POST", "/api/v1/import/aliexpress/read", second)
	if m := aliRows(t, read)["3074444444441097"]; m["why"] != "the price of everything in it" || m["fills"] == true {
		t.Fatalf("heal row = %v", m)
	}
	a.ok(a.alice, "POST", "/api/v1/import/aliexpress", map[string]any{"orders": ticked(read)})
	if p, _ = a.st.ParcelByNumber(ctx, uid, "CAINIAO123456789012"); *p.Price != 435 {
		t.Errorf("healed price = %d", *p.Price)
	}
}

func ptr64(v int64) *int64 { return &v }

// What each line cost after coupons, when AliExpress's order details tell
// it, is kept with the items; asking for it is not asking for packages.
func TestAliExpressLinesPaid(t *testing.T) {
	a := newApp(t, nil)
	ctx := context.Background()
	uid := a.ids["Alice"]
	a.s.cainiao = &fakeCainiao{res: map[string]*track.Result{}}
	ms := time.Now().AddDate(0, 0, -4).UnixMilli()
	order := map[string]any{"order_number": "3077777777771097", "title": "Cables", "total": "CA$20.00", "currency": "CAD", "ordered_ms": ms, "codes": []string{"TRACKING", "CONFIRM_GOODS"},
		"lines": []map[string]any{
			{"title": "Cable", "quantity": 2, "price": "CA$8.00", "product_id": "1001", "sku_id": "501"},
			{"title": "Charger", "quantity": 1, "price": "CA$12.00", "product_id": "1002", "sku_id": "502"},
		}}
	page := map[string]any{"orders": []map[string]any{order}}
	if m := aliRows(t, a.ok(a.alice, "POST", "/api/v1/import/aliexpress/read", page))["3077777777771097"]; m["wants_prices"] != true || m["wants_tracking"] != true {
		t.Fatalf("first = %v", m)
	}
	page["tracking"] = []map[string]any{{"order_number": "3077777777771097", "packages": []map[string]any{{"number": "CAINIAO123456789012"}},
		"lines_paid": []map[string]any{{"product_id": "1001", "sku_id": "501", "paid": 1100}, {"product_id": "1002", "sku_id": "502", "paid": 900}}}}
	read := a.ok(a.alice, "POST", "/api/v1/import/aliexpress/read", page)
	if m := aliRows(t, read)["3077777777771097"]; m["wants_prices"] == true {
		t.Fatalf("still wants prices: %v", m)
	}
	a.ok(a.alice, "POST", "/api/v1/import/aliexpress", map[string]any{"orders": ticked(read)})
	p, _ := a.st.ParcelByNumber(ctx, uid, "CAINIAO123456789012")
	items, _ := a.st.ListItems(ctx, uid, p.ID)
	if len(items) != 2 || items[0].LinePaid == nil || *items[0].LinePaid != 1100 || *items[1].LinePaid != 900 || *items[0].Paid != 2000 {
		t.Fatalf("items = %+v", items)
	}
	// later reads without them keep them; an answer about prices only is no
	// answer about packages
	page["tracking"] = []map[string]any{{"order_number": "3077777777771097", "prices_only": true, "packages": []any{}}}
	m := aliRows(t, a.ok(a.alice, "POST", "/api/v1/import/aliexpress/read", page))["3077777777771097"]
	if m["action"] != "same" || m["checked"] == true {
		t.Errorf("prices only = %v", m)
	}
}
