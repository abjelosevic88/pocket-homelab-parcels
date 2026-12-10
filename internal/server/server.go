// Package server wires the HTTP API, auth and the embedded SPA.
package server

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/bcrypt"

	core "github.com/abjelosevic88/pocket-homelab-core/sdk"
	"github.com/abjelosevic88/pocket-homelab-parcels/internal/config"
	"github.com/abjelosevic88/pocket-homelab-parcels/internal/store"
	"github.com/abjelosevic88/pocket-homelab-parcels/internal/track"
)

// Version is injected at build time.
var Version = "dev"

// Server holds dependencies.
type Server struct {
	cfg      *config.Config
	store    *store.Store
	log      *slog.Logger
	webFS    fs.FS
	started  time.Time
	requests atomic.Int64
	errors   atomic.Int64

	calMu   sync.Mutex // one calendar sync at a time
	trackMu sync.Mutex // one tracking round at a time
	mailMu  sync.Mutex // one email scan at a time
	moneyMu sync.Mutex // Pocket Money bookings are serialized
	waitMu  sync.Mutex // one decision from the waiting list at a time

	// tracking services; replaceable in tests
	cainiao   cainiaoAPI
	new17     func(key string) seventeenAPI
	aiExtract func(ctx context.Context, uid int64, e mailText, background bool) ([]track.Shipment, error)

	oidcMu sync.Mutex
	oidc   *oidcProvider // for the issuer in use; rebuilt when it changes

	core     *core.Client
	coreMu   sync.Mutex
	coreOK   bool
	coreErr  string
	resolved map[string]resolvedURL
	modesMu  sync.Mutex // one connection-mode report at a time
}

type resolvedURL struct {
	url, public string
	at          time.Time
}

// New creates a server.
func New(cfg *config.Config, st *store.Store, log *slog.Logger, webFS fs.FS) *Server {
	st.NotifyHour = cfg.NotifyHour
	s := &Server{cfg: cfg, store: st, log: log, webFS: webFS, started: time.Now(), oidc: &oidcProvider{},
		core:     core.New(cfg.CoreURL, core.Options{DB: st.DB, TokenFile: cfg.DataDir + "/core.token", UserAgent: cfg.UserAgent}),
		resolved: map[string]resolvedURL{},
		cainiao:  track.NewCainiao(cfg.UserAgent),
		new17:    func(key string) seventeenAPI { return track.New17Track(key) }}
	s.aiExtract = s.extractWithAI
	if cfg.DemoData {
		// demo parcels have made-up numbers: never ask the real services
		s.cainiao = demoTracker{}
		s.new17 = func(string) seventeenAPI { return demo17{} }
	}
	return s
}

// Bootstrap seeds the first admin (if configured), the owner's integration
// settings from the environment and demo data, then starts the background work.
func (s *Server) Bootstrap(ctx context.Context) error {
	if err := s.core.Start(ctx); err != nil {
		return err
	}
	n, err := s.store.CountUsers(ctx)
	if err != nil {
		return err
	}
	if n == 0 && s.cfg.AuthMode == "local" && s.cfg.AdminEmail != "" && s.cfg.AdminPassword != "" {
		if len(s.cfg.AdminPassword) < 8 {
			return errors.New("ADMIN_PASSWORD must be at least 8 characters")
		}
		h, _ := bcrypt.GenerateFromPassword([]byte(s.cfg.AdminPassword), bcrypt.DefaultCost)
		u := &store.User{Email: s.cfg.AdminEmail, Name: s.cfg.AdminName, PasswordHash: string(h), Role: "admin"}
		if err := s.store.CreateUser(ctx, u); err != nil {
			return err
		}
		st, _ := s.store.GetSettings(ctx, 0)
		st.SetupComplete = true
		if err := s.store.SaveBoxSettings(ctx, st); err != nil {
			return err
		}
		s.log.Info("admin user created from environment", "email", u.Email)
	}
	if owner := s.store.OwnerID(ctx); owner > 0 {
		if err := s.ownerReady(ctx, owner); err != nil {
			return err
		}
	}
	_ = s.store.PurgeSessions(ctx)
	go s.janitor(ctx)
	if s.core.Configured() {
		go s.coreLoop(ctx)
	}
	return nil
}

// ownerReady runs once the box owner (the first admin) exists: the
// integration settings from the environment are the owner's — seeded into the
// owner's personal settings only, never into anyone else's — and demo data
// lands in the owner's account.
func (s *Server) ownerReady(ctx context.Context, owner int64) error {
	st, err := s.store.GetSettings(ctx, owner)
	if err != nil {
		return err
	}
	changed := false
	once := func(name string, empty bool, v string, apply func()) {
		key := fmt.Sprintf("seeded:%d:%s", owner, name)
		if _, _, done := s.store.CacheGet(ctx, key); done {
			return
		}
		if empty && v != "" {
			apply()
			changed = true
			empty = false
		}
		if !empty {
			_ = s.store.CachePut(ctx, key, "1")
		}
	}
	set := func(name string, dst *string, v string) {
		once(name, *dst == "", v, func() { *dst = v })
	}
	set("NotifyURL", &st.NotifyURL, s.cfg.NotifyURL)
	set("OpenAIKey", &st.OpenAIKey, s.cfg.OpenAIKey)
	set("OpenAIModel", &st.OpenAIModel, s.cfg.OpenAIModel)
	set("OpenAIBaseURL", &st.OpenAIBaseURL, s.cfg.OpenAIBaseURL)
	set("Track17Key", &st.Track17Key, s.cfg.Track17Key)
	if s.cfg.NotifyFormat != "" && st.NotifyURL == s.cfg.NotifyURL && st.NotifyFormat != s.cfg.NotifyFormat {
		st.NotifyFormat = s.cfg.NotifyFormat
		changed = true
	}
	if changed {
		if err := s.store.SaveUserSettings(ctx, owner, st); err != nil {
			return err
		}
	}
	if s.cfg.DemoData {
		if err := s.seedDemo(ctx, owner); err != nil {
			return err
		}
	}
	return nil
}

// janitor runs the background work: every minute the parcels whose
// tracking check is due and the daily reminders (at each person's own
// hour); every ten minutes the calendar and the email scan; every hour the
// delivered parcels that leave the list.
func (s *Server) janitor(ctx context.Context) {
	first := time.NewTimer(20 * time.Second)
	minute := time.NewTicker(time.Minute)
	ten := time.NewTicker(10 * time.Minute)
	hour := time.NewTicker(time.Hour)
	defer minute.Stop()
	defer ten.Stop()
	defer hour.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-first.C:
			s.trackDue(ctx)
			s.scanAllMail(ctx)
			s.syncAllCalendars(ctx)
			s.archiveAll(ctx)
		case <-minute.C:
			s.trackDue(ctx)
			s.pushes(ctx)
		case <-ten.C:
			s.scanAllMail(ctx)
			s.syncAllCalendars(ctx)
		case <-hour.C:
			s.archiveAll(ctx)
		}
	}
}

// ---- Pocket Core ----

// coreLoop registers with Core on start (retrying until it answers) and
// re-registers every 30 minutes so version and last-seen stay fresh; each
// time it also reports how everybody connects (modes.go).
func (s *Server) coreLoop(ctx context.Context) {
	wait := 5 * time.Second
	for {
		err := s.registerWithCore(ctx)
		s.coreMu.Lock()
		s.coreOK, s.coreErr = err == nil, ""
		if err != nil {
			s.coreErr = err.Error()
		}
		s.coreMu.Unlock()
		if err != nil {
			s.log.Warn("pocket core: registration failed, retrying", "err", err, "in", wait.String())
		} else {
			wait = 30 * time.Minute
			s.reportModes(ctx)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		if err != nil && wait < 5*time.Minute {
			wait *= 2
		}
	}
}

// eventTopics are what Parcels publishes on the Core bus.
var eventTopics = []string{"parcels.added", "parcels.status_changed", "parcels.out_for_delivery", "parcels.ready_for_pickup",
	"parcels.delivered", "parcels.problem", "parcels.return_due", "parcels.found_in_mail"}

func (s *Server) registerWithCore(ctx context.Context) error {
	m := core.Manifest{
		Slug: "parcels", Name: "Pocket Parcels",
		Description: "Follow every parcel in one place: paste a tracking number (or let it find them in your email) and see where each parcel is, when it should arrive and a push when it is out for delivery, ready to pick up or delivered. Remembers what you ordered, from where and what it cost, and the last day to send something back.",
		Icon:        "/favicon.svg", Version: Version,
		URL: s.cfg.CoreAppURL, PublicURL: s.cfg.BaseURL, HealthPath: "/healthz", EnvPrefix: "PARCELS", Category: "Home",
		Publishes:    eventTopics,
		Offers:       append(append([]core.Offer{}, linkOffers...), records.Offer()),
		Portable:     portable,
		Capabilities: capabilities,
		Uses:         append(linkUses(), core.InferenceUse()),
	}
	if s.cfg.BaseURL != "" {
		m.OIDC = &core.OIDCRequest{RedirectURIs: []string{s.oidcCallbackURL()}}
	}
	reg, err := s.core.Register(ctx, s.cfg.CoreRegistrationKey, m)
	if err != nil {
		return err
	}
	if reg.Token != "" {
		s.log.Info("pocket core: registered, app token stored", "core", s.cfg.CoreURL)
	} else {
		s.log.Debug("pocket core: re-registered", "core", s.cfg.CoreURL)
	}
	return nil
}

// resolveSibling asks Core where a sibling app lives (cached a minute).
func (s *Server) resolveSibling(ctx context.Context, slug string) string {
	return s.resolve(ctx, slug).url
}

// resolvePublic is the address a person opens a sibling app at.
func (s *Server) resolvePublic(ctx context.Context, slug string) string {
	r := s.resolve(ctx, slug)
	return firstNonEmpty(r.public, r.url)
}

func (s *Server) resolve(ctx context.Context, slug string) resolvedURL {
	if !s.core.Configured() {
		return resolvedURL{}
	}
	s.coreMu.Lock()
	if r, ok := s.resolved[slug]; ok && time.Since(r.at) < time.Minute {
		s.coreMu.Unlock()
		return r
	}
	s.coreMu.Unlock()
	r := resolvedURL{at: time.Now()}
	if res, err := s.core.Resolve(ctx, slug); err == nil {
		r.url, r.public = res.URL, res.PublicURL
	}
	s.coreMu.Lock()
	s.resolved[slug] = r
	s.coreMu.Unlock()
	return r
}

// siblingLink is a page in a person's copy of a sibling app (their own
// public URL setting, else what Core knows), "" when unknown.
func (s *Server) siblingLink(ctx context.Context, uid int64, a pocketApp, path string) string {
	st, _ := s.store.GetSettings(ctx, uid)
	_, base, _, public := connSettings(st, a)
	base = firstNonEmpty(public, s.resolvePublic(ctx, a.slug), base)
	if base == "" {
		return ""
	}
	return strings.TrimRight(base, "/") + path
}

// coreStatus summarises the Pocket Core link for the About page.
func (s *Server) coreStatus() map[string]any {
	s.coreMu.Lock()
	defer s.coreMu.Unlock()
	return map[string]any{"configured": s.core.Configured(), "url": s.cfg.CoreURL, "registered": s.coreOK, "error": s.coreErr}
}

// publish sends an event for a person (fire and forget, through the outbox).
func (s *Server) publish(ctx context.Context, uid int64, topic, subject string, payload map[string]any) {
	if !s.core.Configured() {
		return
	}
	if payload == nil {
		payload = map[string]any{}
	}
	if u, err := s.store.GetUser(ctx, uid); err == nil {
		payload["user_email"] = u.Email
	}
	if err := s.core.Publish(ctx, topic, subject, payload); err != nil {
		s.log.Debug("pocket core: publish failed", "topic", topic, "err", err)
	}
}
