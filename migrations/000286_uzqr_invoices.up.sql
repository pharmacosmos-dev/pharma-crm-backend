-- UzQR (Yagona QR) dinamik QR invoyslari. Bitta sotuvda bir nechta urinish bo'lishi mumkin
-- (bekor qilingan / summasi o'zgargan), to'langani — status = 2 va pay_id bor.
--   status: 0 — UzQR'ga so'rov yuborilgan, javob (invoice_id) hali olinmagan;
--           1 — to'lov kutilmoqda; 2 — to'landi; 3 — rad etildi / bekor qilindi.
-- external_id — UzQR talabi: harf-raqam, <= 20 belgi (sales.id UUID sig'maydi).
CREATE SEQUENCE IF NOT EXISTS uzqr_external_id_seq;

CREATE TABLE IF NOT EXISTS uzqr_invoices (
    "id"              UUID PRIMARY KEY DEFAULT uuid_generate_v4(),
    "sale_id"         UUID NOT NULL REFERENCES sales (id) ON DELETE CASCADE,
    "store_id"        UUID NOT NULL,
    "external_id"     VARCHAR(20) NOT NULL UNIQUE DEFAULT ('PC' || nextval('uzqr_external_id_seq')),
    "invoice_id"      VARCHAR(64),
    "amount"          NUMERIC(14, 2) NOT NULL CHECK ("amount" > 0),
    "qr_text"         TEXT,
    "status"          SMALLINT NOT NULL DEFAULT 0 CHECK ("status" IN (0, 1, 2, 3)),
    "pay_id"          VARCHAR(64),
    "payer_phone"     VARCHAR(32),
    "card_type"       VARCHAR(8),
    "card_no"         VARCHAR(32),
    "receipt_url"     TEXT,
    "receipt_sent_at" TIMESTAMPTZ,
    "cancelled_at"    TIMESTAMPTZ,
    "created_at"      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    "updated_at"      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS uzqr_invoices_sale_id_idx ON uzqr_invoices (sale_id);
CREATE UNIQUE INDEX IF NOT EXISTS uzqr_invoices_pay_id_uidx ON uzqr_invoices (pay_id) WHERE pay_id IS NOT NULL;
