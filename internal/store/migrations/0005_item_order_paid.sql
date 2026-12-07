-- What the item's whole order cost after coupons and discounts (AliExpress
-- gives each line's price before them, and the order's total after).
ALTER TABLE parcel_items ADD COLUMN order_paid INTEGER;
