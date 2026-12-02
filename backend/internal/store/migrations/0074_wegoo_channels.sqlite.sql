ALTER TABLE chain_steps ADD COLUMN account_id TEXT NOT NULL DEFAULT '';
ALTER TABLE custom_providers ADD COLUMN balance_currency TEXT NOT NULL DEFAULT 'USD';
ALTER TABLE custom_providers ADD COLUMN cny_rate REAL NOT NULL DEFAULT 0;
ALTER TABLE custom_providers ADD COLUMN cny_rate_fetched_at TEXT;
ALTER TABLE custom_providers ADD COLUMN cny_rate_buffer_percent REAL NOT NULL DEFAULT 5;
ALTER TABLE custom_providers ADD COLUMN cny_rate_override REAL;
