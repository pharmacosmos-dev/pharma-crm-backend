-- Do'konga alohida xTrace (Asl Belgisi) kaliti.
-- store_code NULL — umumiy kalit (hamma do'konlar), to'ldirilgan bo'lsa faqat o'sha do'kon uchun.
-- owner_tin — o'sha kalit egasining STIRi; NULL bo'lsa koddagi firma STIRi olinadi.
ALTER TABLE xtrace_tokens ADD COLUMN IF NOT EXISTS store_code INT;
ALTER TABLE xtrace_tokens ADD COLUMN IF NOT EXISTS owner_tin VARCHAR(20);
CREATE INDEX IF NOT EXISTS idx_xtrace_tokens_store_code ON xtrace_tokens (store_code, created_at DESC);
