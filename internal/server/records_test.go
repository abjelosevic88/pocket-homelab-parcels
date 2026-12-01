package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	core "github.com/abjelosevic88/pocket-homelab-core/sdk"
	"github.com/abjelosevic88/pocket-homelab-parcels/internal/config"
)

// newRecordsApp is newApp behind a Pocket Core that vouches for link tokens
// pcx_<alice|bob>_<records|out> (pocket:records / move:export) from Pocket Insights.
func newRecordsApp(t *testing.T) *app {
	t.Helper()
	coreSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != "/api/v1/auth/introspect" {
			io.WriteString(w, `{}`)
			return
		}
		var in struct{ Token string }
		_ = json.NewDecoder(r.Body).Decode(&in)
		parts := strings.Split(in.Token, "_")
		scope := map[string]string{"records": core.ScopeRecords, "out": core.ScopeMoveExport}
		if len(parts) != 3 || parts[0] != "pcx" || scope[parts[2]] == "" {
			io.WriteString(w, `{"active":false}`)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"active": true, "kind": "delegated", "audience": "parcels", "scope": scope[parts[2]],
			"user": map[string]any{"id": 1, "sub": parts[1] + "@example.com", "email": parts[1] + "@example.com", "name": parts[1], "role": "member"},
			"app":  map[string]any{"id": 12, "slug": "insights", "name": "Pocket Insights"}})
	}))
	t.Cleanup(coreSrv.Close)
	return newApp(t, func(c *config.Config) { c.CoreURL = coreSrv.URL })
}

// recordsAnswer reads the route as that token.
func (a *app) recordsAnswer(tok string) (core.RecordList, string) {
	a.t.Helper()
	code, raw := a.moveRaw(tok, "GET", core.RecordsPath, "", nil)
	if code != 200 {
		a.t.Fatalf("GET %s → %d %s", core.RecordsPath, code, raw)
	}
	var out core.RecordList
	if err := json.Unmarshal(raw, &out); err != nil {
		a.t.Fatal(err)
	}
	return out, string(raw)
}

func TestRecordsContract(t *testing.T) {
	a := newRecordsApp(t)
	ctx := context.Background()
	const private = "PRIVATE-c0ffee"
	al := id(a.ok(a.alice, "POST", "/api/v1/parcels", map[string]any{"tracking_number": "RR123456785CN", "title": "Lamp", "shop": "AliExpress", "price": 1999}))
	bo := id(a.ok(a.bob, "POST", "/api/v1/parcels", map[string]any{"tracking_number": "LP00123456789012", "title": "Bob's book", "shop": "Bookshop", "price": 900}))
	a.ok(a.alice, "POST", "/api/v1/parcels/"+al+"/events", map[string]any{"at": "2026-03-02T08:00:00Z", "status": "in_transit", "description": private, "location": private})
	a.ok(a.alice, "POST", "/api/v1/parcels/"+al+"/events", map[string]any{"at": "2026-03-09T15:00:00Z", "status": "delivered", "description": private})
	a.ok(a.alice, "POST", "/api/v1/attachments", map[string]any{"parcel_id": json.Number(al), "kind": "url", "url": "https://example.com/" + private, "title": private})
	// fill every listed field, and put private things where they must not go out
	if _, err := a.st.DB.ExecContext(ctx, `UPDATE parcels SET ordered_on = '2026-02-28', extra_cost = 300, expected_on = '2026-03-10', return_by = '2026-04-09',
		return_state = 'open', money_tx_id = 41, extra_tx_id = 42, wish_id = 43, inventory_item_id = 44, contact_id = 45, contact_name = 'Ana', task_id = 46,
		mail_message_id = 47, notes = ?, status_text = ?, location = ?, order_number = ?, check_error = ?, external_id = ? WHERE id = ?`,
		private, private, private, private, private, private, al); err != nil {
		t.Fatal(err)
	}

	out, raw := a.recordsAnswer("pcx_alice_records")
	if out.Format != "pocket-records/1" || out.Meta["schema_version"] != "1" || !out.Filtered || !out.Full || out.Meta["app"] != "pocket-parcels" || out.Meta["currency"] != "EUR" {
		t.Fatalf("answer: %+v", out)
	}
	seen, filled, ids := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, c := range out.Changes {
		if c.Kind != "parcel" {
			t.Fatalf("kind %q", c.Kind)
		}
		ids[c.ID] = true
		for _, p := range core.RecordPaths(c.Record) {
			seen[p] = true
		}
		for k, v := range c.Record.(map[string]any) {
			if v != nil && v != "" {
				filled[k] = true
			}
		}
	}
	for _, f := range a.s.records().Contract()["parcel"] {
		if !seen[f] || !filled[f] {
			t.Errorf("parcel.%s is listed but not sent with a value", f)
		}
	}
	if !ids[al] || ids[bo] || len(ids) != 1 {
		t.Errorf("ids %v (alice %s, bob %s)", ids, al, bo)
	}
	rec := out.Changes[0].Record.(map[string]any)
	if rec["shipped_at"] != "2026-03-02T08:00:00Z" || rec["event_count"] != float64(2) || rec["status"] != "delivered" || rec["price"] != float64(1999) || rec["currency"] != "EUR" {
		t.Errorf("record %v", rec)
	}
	for _, bad := range []string{private, "RR123456785CN", "tracking", "order_number", "status_text", "location", "notes", "description", "attachments", "events", "url"} {
		if strings.Contains(raw, bad) {
			t.Errorf("%q went out: %s", bad, raw)
		}
	}

	// pocket:records reaches the route and nothing else; move:export does not reach it
	for _, c := range []struct {
		tok, method, path string
		want              int
	}{
		{"pcx_alice_records", "GET", core.RecordsPath, 200},
		{"pcx_alice_records", "POST", core.RecordsPath, 405},
		{"pcx_alice_records", "GET", "/api/v1/export.json", 403},
		{"pcx_alice_records", "GET", "/api/v1/export.csv", 403},
		{"pcx_alice_records", "GET", core.PortablePath, 403},
		{"pcx_alice_records", "GET", "/api/v1/parcels", 403},
		{"pcx_alice_records", "GET", "/api/v1/parcels/" + al, 403},
		{"pcx_alice_records", "GET", "/api/v1/pocket/search?q=lamp", 403},
		{"pcx_alice_out", "GET", core.RecordsPath, 403},
		{"pcx_alice_out", "GET", "/api/v1/export.json", 200},
		{"", "GET", core.RecordsPath, 401},
	} {
		if code, body := a.moveRaw(c.tok, c.method, c.path, "", nil); code != c.want {
			t.Errorf("%s %s %s → %d, want %d (%s)", c.tok, c.method, c.path, code, c.want, body)
		}
	}
	// a person signed in reads their own
	if got, _ := a.recordsAnswer(a.bob); got.Meta["count"].(float64) != 1 || got.Changes[0].ID != bo {
		t.Errorf("bob: %v", got)
	}
}

func TestRecordsOffer(t *testing.T) {
	_, fc := newCapApp(t)
	var m map[string]any
	for i := 0; i < 200 && m == nil; i++ {
		fc.mu.Lock()
		m = fc.manifest
		fc.mu.Unlock()
		if m == nil {
			time.Sleep(10 * time.Millisecond)
		}
	}
	offers, _ := m["offers"].([]any)
	for _, o := range offers {
		if o.(map[string]any)["scope"] == core.ScopeRecords {
			return
		}
	}
	t.Fatalf("no pocket:records offer in %v", offers)
}
