-- Token package checkout takes coupons too. Both products share the coupon
-- and redemption tables, so the quota rules live in one place; product keeps
-- their codes apart. For a token coupon, hosting_coupon_redemptions.key_id
-- holds the buyer's google_sub. package_ids is a JSON array of the token
-- packages the coupon applies to ('' = every package).
ALTER TABLE hosting_coupons ADD COLUMN product TEXT NOT NULL DEFAULT 'hosting';
ALTER TABLE hosting_coupons ADD COLUMN package_ids TEXT NOT NULL DEFAULT '';
DROP INDEX IF EXISTS idx_hosting_coupons_code;
CREATE UNIQUE INDEX IF NOT EXISTS idx_hosting_coupons_product_code ON hosting_coupons(product, code);
