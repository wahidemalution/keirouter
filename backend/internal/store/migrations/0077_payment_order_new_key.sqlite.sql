-- A token order that makes a new token key (1) rather than topping one up.
ALTER TABLE payment_orders ADD COLUMN token_new_key INTEGER NOT NULL DEFAULT 0;
