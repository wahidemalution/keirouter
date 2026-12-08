-- An admin disable of a token key or a management key. The owner cannot
-- enable a key an admin disabled; api_keys.disabled is set alongside.
ALTER TABLE token_keys ADD COLUMN IF NOT EXISTS admin_disabled INTEGER NOT NULL DEFAULT 0;
ALTER TABLE management_keys ADD COLUMN IF NOT EXISTS admin_disabled INTEGER NOT NULL DEFAULT 0;
