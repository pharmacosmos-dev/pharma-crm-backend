UPDATE marking_unit_sales SET sold_quantity = unit_per_pack WHERE sold_quantity > unit_per_pack;

ALTER TABLE marking_unit_sales
    DROP COLUMN IF EXISTS "is_blocked",
    DROP COLUMN IF EXISTS "over_sale_allowed",
    DROP CONSTRAINT IF EXISTS marking_unit_sales_check;

ALTER TABLE marking_unit_sales
    ADD CONSTRAINT marking_unit_sales_check CHECK ("sold_quantity" >= 0 AND "sold_quantity" <= "unit_per_pack");
