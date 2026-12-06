-- What a parcel holds, item by item: AliExpress's order lines (picture,
-- name, variant, price, link), grouped by the order each came in. A
-- package AliExpress sent for several orders holds the items of each.
CREATE TABLE parcel_items (
  id           INTEGER PRIMARY KEY AUTOINCREMENT,
  user_id      INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  parcel_id    INTEGER NOT NULL REFERENCES parcels(id) ON DELETE CASCADE,
  position     INTEGER NOT NULL DEFAULT 0,
  order_number TEXT NOT NULL DEFAULT '',
  store        TEXT NOT NULL DEFAULT '',
  title        TEXT NOT NULL DEFAULT '',
  variant      TEXT NOT NULL DEFAULT '',
  quantity     INTEGER NOT NULL DEFAULT 1,
  price        INTEGER,                                      -- minor units, one piece
  currency     TEXT NOT NULL DEFAULT '',
  image_url    TEXT NOT NULL DEFAULT '',
  url          TEXT NOT NULL DEFAULT '',
  created_at   TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now'))
);
CREATE INDEX parcel_items_parcel ON parcel_items(user_id, parcel_id, position);
