-- How the package with the item travels ("AliExpress Standard Shipping"):
-- shown with the contents, so nothing is written into the parcel's notes.
ALTER TABLE parcel_items ADD COLUMN service TEXT NOT NULL DEFAULT '';
