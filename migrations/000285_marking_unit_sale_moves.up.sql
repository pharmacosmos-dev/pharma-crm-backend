-- Har bir savdo/vozvratda markirovkadan nechta dona olingani (ApplyMarkingUnitSale, ReverseMarkingUnitSale).
-- GetMarkingInfo tarixi shundan o'qiladi, vozvrat esa aynan sotilgan markirovkaga qaytadi.
--   kind SALE   — sotuv: from_stock qoldiqdan, from_extra imkoniyatdan, over_units qoplanmagan
--                 (qoldiq ham, imkoniyat ham yetmagan, lekin chek fiskallashgan) donalar;
--   kind RETURN — vozvrat yoki onlayn bekor qilish: from_stock qoldiqqa qaytgani, over_units
--                 qoplanmagan donalardan qaytgani (faqat sold_quantity kamayadi).
-- origin_sale_id — asl SALE savdosi (vozvratda sales.parent_id, bekor qilishda savdoning o'zi).
CREATE TABLE IF NOT EXISTS marking_unit_sale_moves (
    "id"                   UUID PRIMARY KEY DEFAULT uuid_generate_v4(),
    "marking_unit_sale_id" UUID NOT NULL REFERENCES marking_unit_sales (id) ON DELETE CASCADE,
    "sale_id"              UUID NOT NULL REFERENCES sales (id) ON DELETE CASCADE,
    "origin_sale_id"       UUID NOT NULL,
    "cart_item_id"         UUID NOT NULL,
    "kind"                 VARCHAR(10) NOT NULL CHECK ("kind" IN ('SALE', 'RETURN')),
    "units"                INT NOT NULL CHECK ("units" > 0),
    "from_stock"           INT NOT NULL DEFAULT 0 CHECK ("from_stock" >= 0),
    "from_extra"           INT NOT NULL DEFAULT 0 CHECK ("from_extra" >= 0),
    "over_units"           INT NOT NULL DEFAULT 0 CHECK ("over_units" >= 0),
    "created_at"           TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CHECK ("units" = "from_stock" + "from_extra" + "over_units")
);

CREATE INDEX IF NOT EXISTS marking_unit_sale_moves_mus_id_idx ON marking_unit_sale_moves (marking_unit_sale_id);
CREATE INDEX IF NOT EXISTS marking_unit_sale_moves_origin_sale_id_idx ON marking_unit_sale_moves (origin_sale_id);
CREATE INDEX IF NOT EXISTS marking_unit_sale_moves_sale_id_idx ON marking_unit_sale_moves (sale_id);
CREATE INDEX IF NOT EXISTS marking_unit_sale_moves_cart_item_id_idx ON marking_unit_sale_moves (cart_item_id);
