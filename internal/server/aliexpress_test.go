package server

import (
	"context"
	"testing"

	"github.com/abjelosevic88/pocket-homelab-parcels/internal/pocket"
)

const aliPage = `Awaiting delivery
Order date: Nov 12, 2026
Order ID: 8187654321098765
Copy
Baseus Official Store
USB C Cable 100W Fast Charging
€4.21
x2
Total:€8.42
Track order
Awaiting shipment
Order date: Nov 20, 2026
Order ID: 8188000011112222
Copy
Camping Lantern Rechargeable LED
Total:€12.00
Completed
Order date: Oct 30, 2026
Order ID: 3036123456789012
Copy
UGREEN USB C Hub 6 in 1
Total:€23.50
Closed
Order date: Oct 2, 2026
Order ID: 3035999988887777
Copy
Phone case clear
Total:€1.99`

func aliActions(t *testing.T, r map[string]any) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, o := range r["orders"].([]any) {
		m := o.(map[string]any)
		out[m["order_number"].(string)] = m["action"].(string)
	}
	return out
}

func TestAliExpressImport(t *testing.T) {
	a := newApp(t, nil)
	ctx := context.Background()
	// no tracking service in tests
	a.ok(a.alice, "PUT", "/api/v1/settings", map[string]any{"track_cainiao": false})

	read := a.ok(a.alice, "POST", "/api/v1/import/aliexpress/read", map[string]any{"text": aliPage, "url": "https://www.aliexpress.com/p/order/index.html"})
	want := map[string]string{"8187654321098765": "add", "8188000011112222": "add", "3036123456789012": "skip", "3035999988887777": "skip"}
	if got := aliActions(t, read); len(got) != 4 || got["8187654321098765"] != "add" || got["8188000011112222"] != "add" || got["3036123456789012"] != "skip" || got["3035999988887777"] != "skip" {
		t.Fatalf("plan = %v, want %v", got, want)
	}
	// the browser sends back what it read; skipped ones stay out
	res := a.ok(a.alice, "POST", "/api/v1/import/aliexpress", map[string]any{"orders": read["orders"]})
	if num(res, "added") != 2 || num(res, "skipped") != 2 {
		t.Fatalf("import = %v", res)
	}
	list := a.ok(a.alice, "GET", "/api/v1/parcels?view=all", nil)["parcels"].([]any)
	if len(list) != 2 {
		t.Fatalf("want 2 parcels, got %d", len(list))
	}
	first, err := a.st.ParcelByOrder(ctx, a.ids["Alice"], "8187654321098765", false)
	if err != nil {
		t.Fatal(err)
	}
	if first.Title != "USB C Cable 100W Fast Charging" || first.Shop != "AliExpress" || first.Price == nil || *first.Price != 842 || first.Currency != "EUR" ||
		first.OrderedOn != "2026-11-12" || first.Status != "in_transit" || first.Source != "aliexpress" || first.TrackingNumber != "" {
		t.Errorf("first order = %+v", first)
	}
	if second, _ := a.st.ParcelByOrder(ctx, a.ids["Alice"], "8188000011112222", false); second == nil || second.Status != "pending" {
		t.Errorf("second order = %+v", second)
	}

	// the same page again adds nothing
	again := a.ok(a.alice, "POST", "/api/v1/import/aliexpress/read", map[string]any{"text": aliPage})
	if got := aliActions(t, again); got["8187654321098765"] != "same" || got["8188000011112222"] != "same" {
		t.Errorf("second read = %v", got)
	}
	if res := a.ok(a.alice, "POST", "/api/v1/import/aliexpress", map[string]any{"orders": again["orders"]}); num(res, "added") != 0 {
		t.Errorf("second import added %v", res)
	}

	// the order's tracking page gives it its number
	trackPage := "Tracking number: LP00712345678901\nCopy\nNov 28, 2026 Departed from country of origin"
	tr := a.ok(a.alice, "POST", "/api/v1/import/aliexpress/read", map[string]any{"text": trackPage, "url": "https://www.aliexpress.com/p/tracking/index.html?tradeOrderId=8187654321098765"})
	if got := aliActions(t, tr); got["8187654321098765"] != "update" {
		t.Fatalf("tracking page plan = %v", tr)
	}
	if res := a.ok(a.alice, "POST", "/api/v1/import/aliexpress", map[string]any{"orders": tr["orders"]}); num(res, "updated") != 1 {
		t.Errorf("tracking page import = %v", res)
	}
	if p, _ := a.st.GetParcel(ctx, a.ids["Alice"], first.ID); p.TrackingNumber != "LP00712345678901" || p.Carrier != "cainiao" {
		t.Errorf("after the tracking page: %+v", p)
	}

	// a shipping email naming the other order gives it its number
	st, _ := a.st.GetSettings(ctx, a.ids["Alice"])
	var sr scanResult
	a.s.readEmail(ctx, a.ids["Alice"], st, pocket.MessageFull{
		Message: pocket.Message{ID: 41, Subject: "Order 8188000011112222: shipped", From: pocket.Address{Name: "AliExpress", Addr: "transaction@notice.aliexpress.com"}, Date: "2026-11-25T10:00:00Z"},
		Text:    "Your order has shipped.\nOrder ID: 8188000011112222\nTracking number: RR123456785CN\nTrack order",
	}, &sr)
	if sr.Updated != 1 || sr.Found != 0 {
		t.Errorf("email scan = %+v", sr)
	}
	if p, _ := a.st.ParcelByOrder(ctx, a.ids["Alice"], "8188000011112222", false); p == nil || p.TrackingNumber != "RR123456785CN" {
		t.Errorf("after the email: %+v", p)
	}

	// the order finished on AliExpress: delivered
	done := `Completed
Order date: Nov 12, 2026
Order ID: 8187654321098765
USB C Cable 100W Fast Charging
Total:€8.42`
	d := a.ok(a.alice, "POST", "/api/v1/import/aliexpress/read", map[string]any{"text": done})
	a.ok(a.alice, "POST", "/api/v1/import/aliexpress", map[string]any{"orders": d["orders"]})
	if p, _ := a.st.GetParcel(ctx, a.ids["Alice"], first.ID); p.Status != "delivered" || p.DeliveredAt == "" {
		t.Errorf("after Completed: %+v", p)
	}

	// Bob's orders are his own: Alice's order is new to him
	if got := aliActions(t, a.ok(a.bob, "POST", "/api/v1/import/aliexpress/read", map[string]any{"text": aliPage})); got["8187654321098765"] != "add" {
		t.Errorf("Bob's plan = %v", got)
	}
	// nonsense from the browser is left out
	if res := a.ok(a.alice, "POST", "/api/v1/import/aliexpress", map[string]any{"orders": []any{map[string]any{"order_number": "drop table"}, map[string]any{}}}); num(res, "skipped") != 2 {
		t.Errorf("bad orders = %v", res)
	}
}
