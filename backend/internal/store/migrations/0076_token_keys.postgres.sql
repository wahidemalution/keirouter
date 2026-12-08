-- Token Package keys become many per portal user. token_keys holds one row
-- per token key (keyed by its api key id), copied from token_subscriptions,
-- which held one key per user. Family balances become owned by a token key:
-- key_id is filled from the user's subscription key. A balance whose user
-- has no subscription keeps an empty key_id, and the per-key unique index
-- skips those rows so a restored older backup still loads.
CREATE TABLE IF NOT EXISTS token_keys (
  key_id            TEXT PRIMARY KEY REFERENCES api_keys(id) ON DELETE CASCADE,
  google_sub        TEXT NOT NULL REFERENCES portal_users(google_sub) ON DELETE CASCADE,
  name              TEXT NOT NULL DEFAULT '',
  sealed_dek        TEXT NOT NULL DEFAULT '',
  sealed_ct         TEXT NOT NULL DEFAULT '',
  expires_at        TEXT NOT NULL,
  rpm_limit         BIGINT,
  concurrency_limit BIGINT,
  created_at        TEXT NOT NULL,
  updated_at        TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_token_keys_sub ON token_keys(google_sub);

INSERT INTO token_keys (key_id, google_sub, name, sealed_dek, sealed_ct, expires_at, rpm_limit, concurrency_limit, created_at, updated_at)
  SELECT key_id, google_sub, '', sealed_dek, sealed_ct, expires_at, rpm_limit, concurrency_limit, created_at, updated_at
  FROM token_subscriptions;

CREATE TABLE token_family_balances_new (
  id         TEXT PRIMARY KEY,
  google_sub TEXT NOT NULL,
  key_id     TEXT NOT NULL DEFAULT '',
  family_id  TEXT NOT NULL,
  budget_id  TEXT NOT NULL,
  expires_at TEXT NOT NULL,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
INSERT INTO token_family_balances_new (id, google_sub, key_id, family_id, budget_id, expires_at, created_at, updated_at)
  SELECT b.id, b.google_sub,
         COALESCE((SELECT s.key_id FROM token_subscriptions s WHERE s.google_sub = b.google_sub), ''),
         b.family_id, b.budget_id, b.expires_at, b.created_at, b.updated_at
  FROM token_family_balances b;
DROP TABLE token_family_balances;
ALTER TABLE token_family_balances_new RENAME TO token_family_balances;
CREATE UNIQUE INDEX IF NOT EXISTS idx_token_family_balances_key_family ON token_family_balances(key_id, family_id) WHERE key_id <> '';
CREATE INDEX IF NOT EXISTS idx_token_family_balances_sub ON token_family_balances(google_sub);
CREATE INDEX IF NOT EXISTS idx_token_family_balances_family ON token_family_balances(family_id);

-- Management keys are api keys (scopes 'token_management') that manage a
-- portal user's token keys through the /v1/token-* routes.
CREATE TABLE IF NOT EXISTS management_keys (
  key_id     TEXT PRIMARY KEY REFERENCES api_keys(id) ON DELETE CASCADE,
  google_sub TEXT NOT NULL REFERENCES portal_users(google_sub) ON DELETE CASCADE,
  name       TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_management_keys_sub ON management_keys(google_sub);

-- How an order was made and paid. base_amount_idr holds the normal price,
-- amount_idr the price paid after discount_pct, and balance_micros the PAYG
-- balance taken for a balance-paid order.
ALTER TABLE payment_orders ADD COLUMN IF NOT EXISTS source TEXT NOT NULL DEFAULT 'portal';
ALTER TABLE payment_orders ADD COLUMN IF NOT EXISTS pay_method TEXT NOT NULL DEFAULT 'gateway';
ALTER TABLE payment_orders ADD COLUMN IF NOT EXISTS discount_pct INTEGER NOT NULL DEFAULT 0;
ALTER TABLE payment_orders ADD COLUMN IF NOT EXISTS balance_micros BIGINT NOT NULL DEFAULT 0;
ALTER TABLE payment_orders ADD COLUMN IF NOT EXISTS token_key_id TEXT NOT NULL DEFAULT '';
ALTER TABLE payment_orders ADD COLUMN IF NOT EXISTS token_key_name TEXT NOT NULL DEFAULT '';

-- Per-user token package discount (0..90) and token key limit (0 means the
-- default of 100).
ALTER TABLE portal_users ADD COLUMN IF NOT EXISTS token_discount_pct INTEGER NOT NULL DEFAULT 0;
ALTER TABLE portal_users ADD COLUMN IF NOT EXISTS token_key_limit INTEGER NOT NULL DEFAULT 0;
