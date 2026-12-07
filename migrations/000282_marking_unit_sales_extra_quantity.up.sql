-- extra_quantity: markirovkadan qoldig'idan (stock_quantity) tashqari yana nechta dona sotish mumkin.
-- Bir martalik over_sale_allowed o'rniga: imkoniyat 0 ga tushguncha bir necha savdoda ishlatiladi.
-- Ruxsati bor qatorlarga bir pachkagacha imkoniyat beriladi: stock_quantity + extra_quantity = unit_per_pack.
-- Yangi qatorlar 0 bilan yaratiladi.
ALTER TABLE marking_unit_sales
    ADD COLUMN IF NOT EXISTS "extra_quantity" INT NOT NULL DEFAULT 0;

UPDATE marking_unit_sales
SET extra_quantity = GREATEST(unit_per_pack - stock_quantity, 0)
WHERE over_sale_allowed;

ALTER TABLE marking_unit_sales
    DROP COLUMN IF EXISTS "is_blocked",
    DROP COLUMN IF EXISTS "over_sale_allowed",
    ADD CONSTRAINT marking_unit_sales_extra_quantity_check CHECK ("extra_quantity" >= 0);

-- is_blocked: boshqa sotib bo'lmaydi. Baza o'zi hisoblaydi: vozvratda qoldiq qaytsa false bo'ladi.
ALTER TABLE marking_unit_sales
    ADD COLUMN "is_blocked" BOOLEAN GENERATED ALWAYS AS (stock_quantity = 0 AND extra_quantity = 0) STORED;
