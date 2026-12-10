package server

import (
	"context"
	"encoding/json"
	"fmt"

	core "github.com/abjelosevic88/pocket-homelab-core/sdk"
	"github.com/abjelosevic88/pocket-homelab-parcels/internal/ai"
)

// Pocket AI runs what Parcels does by itself (the email scan every half
// hour) only on the person's Anthropic API key. Without one it refuses;
// Parcels then leaves those emails for later and keeps a note, so
// Settings can say where to add a key.

type aiKeyNotice struct {
	Message  string `json:"message"`
	SetupURL string `json:"setup_url"`
}

func aiKeyNoticeKey(uid int64) string { return fmt.Sprintf("ai:keynotice:%d", uid) }

// noteAIKeyNeeded keeps Pocket AI's refusal for the person.
func (s *Server) noteAIKeyNeeded(ctx context.Context, uid int64, e *core.APIKeyRequiredError) {
	b, _ := json.Marshal(aiKeyNotice{Message: e.Message, SetupURL: e.SetupURL})
	_ = s.store.CachePut(ctx, aiKeyNoticeKey(uid), string(b))
}

// clearAIKeyNotice forgets the refusal (a key was added).
func (s *Server) clearAIKeyNotice(ctx context.Context, uid int64) {
	if v, _, ok := s.store.CacheGet(ctx, aiKeyNoticeKey(uid)); ok && v != "" {
		_ = s.store.CachePut(ctx, aiKeyNoticeKey(uid), "")
	}
}

// aiKeyNotice is the person's last refusal, if any.
func (s *Server) aiKeyNotice(ctx context.Context, uid int64) *aiKeyNotice {
	v, _, ok := s.store.CacheGet(ctx, aiKeyNoticeKey(uid))
	if !ok || v == "" {
		return nil
	}
	var n aiKeyNotice
	if json.Unmarshal([]byte(v), &n) != nil {
		return nil
	}
	return &n
}

// aiKeyNeeded asks Pocket AI whether the person has an API key for apps;
// it reports whether one is missing and where to add it. A Pocket AI too
// old to say (no setup address) runs everything as before: nothing is
// missing. When Pocket AI can't be asked, the last refusal decides.
func (s *Server) aiKeyNeeded(ctx context.Context, uid int64, c *ai.Client) (bool, string) {
	if c == nil || c.Pocket == nil {
		return false, ""
	}
	m, err := c.Pocket.Models(ctx)
	if err != nil {
		if n := s.aiKeyNotice(ctx, uid); n != nil {
			return true, n.SetupURL
		}
		return false, ""
	}
	if m.APIKey || m.SetupURL == "" {
		s.clearAIKeyNotice(ctx, uid)
		return false, ""
	}
	return true, m.SetupURL
}
