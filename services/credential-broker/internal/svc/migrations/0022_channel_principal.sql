-- contract-of: v0.0.17
ALTER TABLE connector_forms ADD COLUMN principal TEXT NOT NULL DEFAULT '';
ALTER TABLE connector_forms DROP COLUMN telegram_user;
ALTER TABLE connector_forms DROP COLUMN telegram_bot;
