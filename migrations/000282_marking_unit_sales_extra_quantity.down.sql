ALTER TABLE marking_unit_sales
    ADD COLUMN IF NOT EXISTS "over_sale_allowed" BOOLEAN NOT NULL DEFAULT FALSE;

UPDATE marking_unit_sales SET over_sale_allowed = TRUE WHERE extra_quantity > 0;

ALTER TABLE marking_unit_sales
    DROP COLUMN IF EXISTS "is_blocked",
    DROP COLUMN IF EXISTS "extra_quantity";

ALTER TABLE marking_unit_sales
    ADD COLUMN "is_blocked" BOOLEAN GENERATED ALWAYS AS (stock_quantity = 0 AND NOT over_sale_allowed) STORED;
