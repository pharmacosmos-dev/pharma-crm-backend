DROP INDEX IF EXISTS idx_xtrace_tokens_store_code;
ALTER TABLE xtrace_tokens DROP COLUMN IF EXISTS owner_tin;
ALTER TABLE xtrace_tokens DROP COLUMN IF EXISTS store_code;
