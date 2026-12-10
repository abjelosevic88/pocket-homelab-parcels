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
	"time"

	core "github.com/abjelosevic88/pocket-homelab-core/sdk"
	"github.com/abjelosevic88/pocket-homelab-parcels/internal/config"
	"github.com/abjelosevic88/pocket-homelab-parcels/internal/pocket"
	"github.com/abjelosevic88/pocket-homelab-parcels/internal/track"
)

// fakeAI is a Pocket Core whose Pocket AI has no Anthropic API key for
// apps: it refuses background requests (403 api_key_required) and runs
// the others. It also plays Pocket Mail with one shipping email whose
// number only AI finds.
type fakeAI struct {
	*httptest.Server
	mu    sync.Mutex
	calls []bool // background flag of each inference request
}

const setupURL = "https://ai.test/settings/app-defaults#api-key"

func newFakeAI(t *testing.T) *fakeAI {
	f := &fakeAI{}
	mailDate := time.Now().Add(-2 * time.Hour).UTC().Format(time.RFC3339)
	msg := map[string]any{"id": 7, "subject": "Your order has shipped", "from": map[string]any{"name": "Shop", "addr": "shop@example.com"}, "date": mailDate, "snippet": "your parcel left our store"}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/links/status":
			io.WriteString(w, `[{"app":"ai","scope":"inference:write","on":true,"state":"on"}]`)
		case "/api/v1/links/token":
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "pcx_ai", "url": f.URL})
		case "/api/v1/inference/models":
			_ = json.NewEncoder(w).Encode(map[string]any{"models": []any{}, "api_key": false, "setup_url": setupURL})
		case "/api/v1/inference":
			var in struct{ Background bool }
			_ = json.NewDecoder(r.Body).Decode(&in)
			f.mu.Lock()
			f.calls = append(f.calls, in.Background)
			f.mu.Unlock()
			if in.Background {
				w.WriteHeader(http.StatusForbidden)
				_ = json.NewEncoder(w).Encode(map[string]any{"error": "This runs by itself, so it needs an Anthropic API key.", "code": "api_key_required", "setup_url": setupURL})
				return
			}
			io.WriteString(w, `{"text":"{\"parcels\":[{\"tracking_number\":\"ZX99887766554\",\"shop\":\"Shop\"}]}"}`)
		case "/api/v1/messages":
			_ = json.NewEncoder(w).Encode(map[string]any{"messages": []any{msg}, "more": false})
		case "/api/v1/messages/7":
			_ = json.NewEncoder(w).Encode(map[string]any{"message": msg, "text": "Hello, your parcel ZX99887766554 left our store."})
		default:
			io.WriteString(w, `{}`)
		}
	}))
	t.Cleanup(f.Close)
	return f
}

func (f *fakeAI) seen() []bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]bool(nil), f.calls...)
}

// The half-hourly scan asks Pocket AI as background work; refused for want
// of an API key, the email stays unread (no find, no done mark), a notice
// is kept, and "Look through my email now" (person-triggered) reads it.
func TestMailScanNeedsAPIKeyForBackgroundAI(t *testing.T) {
	f := newFakeAI(t)
	a, _ := newCapTestApp(t, func(c *config.Config) { c.CoreURL, c.CoreRegistrationKey = f.URL, "key" })
	ctx := context.Background()
	uid := a.ids["Alice"]
	st, _ := a.st.GetSettings(ctx, uid)
	st.MailScan, st.MailMode, st.MailURL, st.MailToken = true, modeDirect, f.URL, "tok"
	if err := a.st.SaveUserSettings(ctx, uid, st); err != nil {
		t.Fatal(err)
	}
	bob, _ := a.st.GetSettings(ctx, a.ids["Bob"])
	bob.MailMode = modeOff
	_ = a.st.SaveUserSettings(ctx, a.ids["Bob"], bob)

	// automatic: refused, the email waits
	a.s.scanAllMail(ctx)
	if got := f.seen(); len(got) != 1 || !got[0] {
		t.Fatalf("automatic scan inference calls (background flags) = %v", got)
	}
	if fs, _ := a.st.ListFinds(ctx, uid, "", 0); len(fs) != 0 {
		t.Fatalf("finds after a refused scan = %+v", fs)
	}
	if _, _, done := a.st.CacheGet(ctx, "mailscan:"+itoa(uid)+":msg:7"); done {
		t.Fatal("the email was marked read for good")
	}
	if n := a.s.aiKeyNotice(ctx, uid); n == nil || n.SetupURL != setupURL {
		t.Fatalf("notice = %+v", n)
	}
	status := a.ok(a.alice, "GET", "/api/v1/ai/status", nil)
	if status["api_key"] != false || status["setup_url"] != setupURL {
		t.Fatalf("ai status = %v", status)
	}

	// the person asks: not background, so it runs, and the email is read
	res := a.ok(a.alice, "POST", "/api/v1/mail/scan", nil)
	if res["ok"] != true {
		t.Fatalf("scan now = %v", res)
	}
	if got := f.seen(); len(got) != 2 || got[1] {
		t.Fatalf("scan now inference calls = %v", got)
	}
	fs, _ := a.st.ListFinds(ctx, uid, "", 0)
	if len(fs) != 1 || fs[0].TrackingNumber != "ZX99887766554" {
		t.Fatalf("finds after scan now = %+v", fs)
	}
	if _, _, done := a.st.CacheGet(ctx, "mailscan:"+itoa(uid)+":msg:7"); !done {
		t.Fatal("the email read by hand is not marked read")
	}
}

// Within one automatic run, AI is asked once: after a refusal the other
// emails that need it wait without asking again.
func TestReadEmailStopsAIAfterRefusal(t *testing.T) {
	calls := 0
	a, _ := newCapTestApp(t, nil)
	a.s.aiExtract = func(ctx context.Context, uid int64, e mailText, background bool) ([]track.Shipment, error) {
		calls++
		if !background {
			t.Error("automatic run asked as the person")
		}
		return nil, &core.APIKeyRequiredError{Message: "This runs by itself, so it needs an Anthropic API key.", SetupURL: setupURL}
	}
	ctx := context.Background()
	uid := a.ids["Alice"]
	st, _ := a.st.GetSettings(ctx, uid)
	res := scanResult{auto: true}
	for i := int64(1); i <= 3; i++ {
		if held := a.s.readEmail(ctx, uid, st, pocket.MessageFull{Message: pocket.Message{ID: i, Subject: "Your order has shipped"}, Text: "Hello, your parcel ZX9988776655" + itoa(i) + " left our store."}, &res); !held {
			t.Fatalf("email %d not held", i)
		}
	}
	if calls != 1 || !res.noAIKey {
		t.Fatalf("calls = %d, noAIKey = %v", calls, res.noAIKey)
	}
	if !strings.Contains(a.s.aiKeyNotice(ctx, uid).Message, "API key") {
		t.Fatal("no notice kept")
	}
}
