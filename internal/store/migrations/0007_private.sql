-- Sharing (Settings → Sharing): a person shares all their parcels by one
-- rule, the personal setting share_with. private = 1 keeps one parcel out of
-- it (a present for the person it would be shared with).
ALTER TABLE parcels ADD COLUMN private INTEGER NOT NULL DEFAULT 0;
