-- over_sale_allowed: markirovkani bir marta qoldig'idan ortiq sotish mumkin. Ruxsat faqat shu
-- migratsiyagacha yaratilgan qatorlarda bor, yangi qatorlar ruxsatsiz yaratiladi.
-- Ortiqcha sotilgan donalar ham sold_quantity ga yoziladi, shuning uchun u unit_per_pack dan oshishi mumkin.
ALTER TABLE marking_unit_sales
    ADD COLUMN IF NOT EXISTS "over_sale_allowed" BOOLEAN NOT NULL DEFAULT TRUE,
    DROP CONSTRAINT IF EXISTS marking_unit_sales_check;

-- is_blocked: boshqa sotib bo'lmaydi. Baza o'zi hisoblaydi: vozvratda qoldiq qaytsa false bo'ladi.
ALTER TABLE marking_unit_sales
    ALTER COLUMN "over_sale_allowed" SET DEFAULT FALSE,
    ADD COLUMN IF NOT EXISTS "is_blocked" BOOLEAN GENERATED ALWAYS AS (stock_quantity = 0 AND NOT over_sale_allowed) STORED,
    ADD CONSTRAINT marking_unit_sales_check CHECK ("sold_quantity" >= 0);
