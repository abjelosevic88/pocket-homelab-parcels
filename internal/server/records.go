package server

import (
	"net/http"
	"strconv"

	core "github.com/abjelosevic88/pocket-homelab-core/sdk"
	"github.com/abjelosevic88/pocket-homelab-parcels/internal/store"
)

// Listed fields only (docs/records.md in pocket-homelab-core): a reader that
// analyses, such as Pocket Insights, reads the person's parcels through
// GET /api/v1/pocket/records under its own scope pocket:records, cut down to
// the fields below. Never tracking or order numbers, the carrier's status
// text and locations, notes, papers and links kept with a parcel, or the
// email a parcel came from.

// records is the route's contract (scope, offer); the lists come from
// (*Server).records, bound to the store.
var records = &core.Records{Schema: "1"}

var parcelRecordFields = []string{"id", "title", "carrier", "direction", "shop", "ordered_on", "shipped_at", "delivered_at", "expected_on",
	"status", "status_at", "price", "extra_cost", "currency", "return_by", "return_state", "archived", "source", "event_count",
	"money_tx_id", "extra_tx_id", "wish_id", "inventory_item_id", "contact_id", "contact_name", "task_id", "mail_message_id", "created_at", "updated_at"}

// shippedStatuses are the steps that say the carrier has the parcel.
var shippedStatuses = map[string]bool{"in_transit": true, "out_for_delivery": true, "pickup": true, "delivered": true, "exception": true, "returned": true}

func (s *Server) records() *core.Records {
	return &core.Records{Schema: records.Schema,
		Meta: func(r *http.Request) (map[string]any, error) {
			st, err := s.store.GetSettings(r.Context(), actorID(r.Context()))
			if err != nil {
				return nil, err
			}
			return map[string]any{"app": "pocket-parcels", "version": Version, "exported_at": store.Now(), "currency": st.Currency,
				"money": "minor units (cents) of each parcel's currency"}, nil
		},
		Kinds: []core.RecordKind{{Kind: "parcel", Fields: parcelRecordFields, List: func(r *http.Request) (map[string]any, error) {
			ctx, uid := r.Context(), actorID(r.Context())
			st, err := s.store.GetSettings(ctx, uid)
			if err != nil {
				return nil, err
			}
			ps, err := s.store.AllParcels(ctx, uid)
			if err != nil {
				return nil, err
			}
			evs, err := s.store.AllEvents(ctx, uid)
			if err != nil {
				return nil, err
			}
			// the first step the carrier had it (events come oldest first), and how many steps
			shipped, steps := map[int64]string{}, map[int64]int{}
			for _, e := range evs {
				steps[e.ParcelID]++
				if shippedStatuses[e.Status] && shipped[e.ParcelID] == "" {
					shipped[e.ParcelID] = e.At
				}
			}
			out := make(map[string]any, len(ps))
			for _, p := range ps {
				if p.Currency == "" {
					p.Currency = st.Currency
				}
				out[strconv.FormatInt(p.ID, 10)] = struct {
					store.Parcel
					ShippedAt  string `json:"shipped_at"`
					EventCount int    `json:"event_count"`
				}{p, shipped[p.ID], steps[p.ID]}
			}
			return out, nil
		}}},
	}
}
