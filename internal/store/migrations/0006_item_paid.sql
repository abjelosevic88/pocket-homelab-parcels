-- What the line cost after coupons (all its pieces), when AliExpress's
-- order details tell it.
ALTER TABLE parcel_items ADD COLUMN paid INTEGER;
