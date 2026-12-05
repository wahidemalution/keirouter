-- Token families: token packages are sold per model family, and each family
-- keeps its own token balance. A chain belongs to at most one family; its
-- allowed_steps (a JSON list of provider/model/account refs) narrows which
-- chain steps a family balance may use, empty meaning all of them.
CREATE TABLE IF NOT EXISTS token_families (
  id         TEXT PRIMARY KEY,
  tenant_id  TEXT NOT NULL,
  name       TEXT NOT NULL,
  enabled    INTEGER NOT NULL DEFAULT 1,
  sort       INTEGER NOT NULL DEFAULT 0,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS token_family_chains (
  family_id      TEXT NOT NULL,
  chain_id       TEXT NOT NULL UNIQUE,
  allowed_steps  TEXT NOT NULL DEFAULT '[]',
  allow_fallback INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_token_family_chains_family ON token_family_chains(family_id);

-- One balance per portal user and family. budget_id is the token budget
-- (scope token_family, scope id = this row's id) that enforces it.
CREATE TABLE IF NOT EXISTS token_family_balances (
  id         TEXT PRIMARY KEY,
  google_sub TEXT NOT NULL,
  family_id  TEXT NOT NULL,
  budget_id  TEXT NOT NULL,
  expires_at TEXT NOT NULL,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  UNIQUE (google_sub, family_id)
);

ALTER TABLE token_packages ADD COLUMN family_id TEXT;
ALTER TABLE payment_orders ADD COLUMN token_family_id TEXT;
ALTER TABLE usage_records ADD COLUMN token_balance_id TEXT;
CREATE INDEX IF NOT EXISTS idx_usage_token_balance ON usage_records(token_balance_id, created_at);
ALTER TABLE key_token_adjustments ADD COLUMN family_id TEXT NOT NULL DEFAULT '';
