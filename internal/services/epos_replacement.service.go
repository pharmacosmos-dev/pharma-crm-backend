package services

import (
	"context"
	"strings"
	"time"

	"github.com/pharma-crm-backend/domain"
)

// EPOS chekida almashtirilgan tovarlar hisoboti. Manba — onec_requests dagi epos_body loglari
// (EposResult yozadi, /sale/final dagilari — avvalgi FinalizeSale loglari). epos_body.items[] ning
// har bir elementi — bitta qator. Bir savdo uchun epos-result bir necha marta kelgan bo'lsa,
// (sale_id, cart_item_id, marking) bo'yicha eng oxirgi log olinadi.
//
// onec_requests.created_at — ilova seansidagi NOW(), prod'da UTC vaqti (zonasiz). Tekshirilgan:
// chek 15:56:12 (Toshkent) — log created_at 10:56:12. Shuning uchun javobda UTC deb o'qiladi,
// sana filtri esa Toshkent sanasi bo'yicha (UTC+5, yozgi vaqt yo'q) UTC ga o'girib qo'llanadi.

// tashkentOffset: Asia/Tashkent — doimiy UTC+5
const tashkentOffset = 5 * time.Hour

const uuidPattern = `^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`

// parseEposReplacementTime: RFC3339 (2026-12-12T00:00:00+05:00) yoki YYYY-MM-DD (Toshkent sanasi).
// Bo'sh qiymat — nol vaqt. dateOnly=true bo'lsa qiymat Toshkent kunining 00:00 i.
func parseEposReplacementTime(value string) (t time.Time, dateOnly bool, err error) {
	if value == "" {
		return time.Time{}, false, nil
	}
	if t, err = time.Parse(time.RFC3339, value); err == nil {
		return t, false, nil
	}
	if t, err = time.Parse(time.DateOnly, value); err == nil {
		return t.Add(-tashkentOffset), true, nil
	}
	return time.Time{}, false, domain.InvalidTimeFormatError
}

// eposReplacementRows: filtrlangan qatorlar uchun CTE ("rows") va uning argumentlari.
func (s *Services) eposReplacementRows(params *domain.EposReplacementParams) (string, []any, error) {
	args := []any{eposResultLogMethod, eposRequestLogMethod}
	dateWhere := ""

	start, startDateOnly, err := parseEposReplacementTime(params.StartDate)
	if err != nil {
		return "", nil, err
	}
	end, endDateOnly, err := parseEposReplacementTime(params.EndDate)
	if err != nil {
		return "", nil, err
	}
	// Eski xatti-harakat: faqat start_date (YYYY-MM-DD) berilsa — shu bir kun.
	if end.IsZero() && startDateOnly {
		end, endDateOnly = start, true
	}
	if endDateOnly {
		// YYYY-MM-DD — shu kun ham kiradi (keyingi kun 00:00 gacha)
		end = end.AddDate(0, 0, 1)
	} else if !end.IsZero() {
		// RFC3339 — ko'rsatilgan soniya ham kiradi (23:59:59.xxx)
		end = end.Add(time.Second)
	}
	// o.created_at — UTC vaqti (zonasiz), shuning uchun chegaralar UTC da beriladi
	if !start.IsZero() {
		dateWhere += " AND o.created_at >= ?"
		args = append(args, start.UTC().Format(time.DateTime))
	}
	if !end.IsZero() {
		dateWhere += " AND o.created_at < ?"
		args = append(args, end.UTC().Format(time.DateTime))
	}

	var where []string
	if params.StoreId != "" {
		where = append(where, "store_id = ?")
		args = append(args, params.StoreId)
	}
	if params.SellerId != "" {
		where = append(where, "seller_id = ?")
		args = append(args, params.SellerId)
	}
	if params.Reason != "" {
		// "?" operatori gorm parametri bilan to'qnashadi — jsonb_exists ishlatiladi
		where = append(where, "jsonb_exists(COALESCE(it->'reasons', '[]'::jsonb), ?)")
		args = append(args, params.Reason)
	}
	if params.Product != "" {
		where = append(where, "it->'original'->>'name' ILIKE ?")
		args = append(args, "%"+params.Product+"%")
	}
	if params.Marking != "" {
		where = append(where, "it->>'marking' ILIKE ?")
		args = append(args, "%"+params.Marking+"%")
	}
	if params.SaleNumber != "" {
		where = append(where, "sale_number = ?")
		args = append(args, params.SaleNumber)
	}

	filter := ""
	if len(where) > 0 {
		filter = "WHERE " + strings.Join(where, " AND ")
	}

	query := `
	WITH items AS (
		SELECT DISTINCT ON (o.payload->>'sale_id', it->>'cart_item_id', it->>'marking')
			o.id::text                            AS log_id,
			o.created_at AT TIME ZONE 'UTC'         AS created_at, -- UTC vaqti -> aniq vaqt (timestamptz)
			COALESCE(o.payload->>'sale_id', '')     AS sale_id,
			COALESCE(o.payload->>'sale_number', '') AS payload_sale_number,
			COALESCE(o.payload->>'seller_id', '')   AS payload_seller_id,
			it
		FROM onec_requests o
		CROSS JOIN LATERAL jsonb_array_elements(
			CASE WHEN jsonb_typeof(o.payload->'items') = 'array' THEN o.payload->'items' ELSE '[]'::jsonb END
		) it
		WHERE o.method IN (?, ?)` + dateWhere + `
		ORDER BY o.payload->>'sale_id', it->>'cart_item_id', it->>'marking', o.created_at DESC
	),
	joined AS (
		SELECT
			i.log_id,
			i.created_at,
			i.sale_id,
			COALESCE(s.sale_number::text, NULLIF(i.payload_sale_number, ''), '')        AS sale_number,
			s.stage                                                                     AS sale_stage,
			s.store_id::text                                                            AS store_id,
			st.name                                                                     AS store_name,
			COALESCE(NULLIF(i.payload_seller_id, ''), s.employee_id::text, '')          AS seller_id,
			i.it
		FROM items i
		LEFT JOIN sales s  ON s.id = CASE WHEN i.sale_id ~ '` + uuidPattern + `' THEN i.sale_id::uuid END
		LEFT JOIN stores st ON st.id = s.store_id
	),
	enriched AS (
		SELECT j.*, e.full_name AS seller_name
		FROM joined j
		LEFT JOIN employees e ON e.id = CASE WHEN j.seller_id ~ '` + uuidPattern + `' THEN j.seller_id::uuid END
	),
	filtered AS (
		SELECT * FROM enriched ` + filter + `
	)`

	return query, args, nil
}

// GetEposReplacements: almashtirilgan tovarlar ro'yxati va filtrlangan natija bo'yicha umumiy ko'rsatkichlar.
func (s *Services) GetEposReplacements(ctx context.Context, params *domain.EposReplacementParams) ([]domain.EposReplacement, *domain.EposReplacementSummary, error) {
	cte, args, err := s.eposReplacementRows(params)
	if err != nil {
		return nil, nil, err
	}

	var summary domain.EposReplacementSummary
	err = s.db.WithContext(ctx).Raw(cte+`
	SELECT
		COUNT(*)                   AS total_count,
		COALESCE(SUM(CASE WHEN jsonb_typeof(it->'original'->'price') = 'number'
			THEN (it->'original'->>'price')::float8 END), 0) AS total_price,
		COUNT(DISTINCT sale_id)    AS sale_count,
		COUNT(DISTINCT store_id)   AS store_count
	FROM filtered`, args...).Scan(&summary).Error
	if err != nil {
		s.log.Errorf("could not get epos replacements summary: %v", err)
		return nil, nil, domain.InternalServerError
	}

	summary.ByReason = []domain.EposReplacementReasonCount{}
	err = s.db.WithContext(ctx).Raw(cte+`
	SELECT r AS reason, COUNT(*) AS count
	FROM filtered
	CROSS JOIN LATERAL jsonb_array_elements_text(
		CASE WHEN jsonb_typeof(it->'reasons') = 'array' THEN it->'reasons' ELSE '[]'::jsonb END
	) r
	GROUP BY r
	ORDER BY count DESC, reason`, args...).Scan(&summary.ByReason).Error
	if err != nil {
		s.log.Errorf("could not get epos replacements by reason: %v", err)
		return nil, nil, domain.InternalServerError
	}

	res := []domain.EposReplacement{}
	err = s.db.WithContext(ctx).Raw(cte+`
	SELECT
		log_id,
		created_at,
		sale_id,
		sale_number,
		sale_stage,
		store_id,
		store_name,
		seller_id,
		seller_name,
		COALESCE(it->>'cart_item_id', '')               AS cart_item_id,
		COALESCE(it->>'product_id', '')                 AS product_id,
		COALESCE(it->'original'->>'name', '')           AS product_name,
		COALESCE(it->>'marking', '')                    AS marking,
		CASE WHEN jsonb_typeof(it->'original'->'amount') = 'number'
			THEN (it->'original'->>'amount')::float8 END AS original_amount,
		CASE WHEN jsonb_typeof(it->'original'->'price') = 'number'
			THEN (it->'original'->>'price')::float8 END  AS original_price,
		COALESCE(it->'original'->>'barcode', '')        AS original_barcode,
		COALESCE(it->'original'->>'class_code', '')     AS original_class_code,
		COALESCE(it->'reasons', '[]'::jsonb)            AS reasons,
		COALESCE(it->'replacements', '[]'::jsonb)       AS replacements
	FROM filtered
	ORDER BY created_at DESC
	LIMIT ? OFFSET ?`, append(args, params.Limit, params.Offset)...).Scan(&res).Error
	if err != nil {
		s.log.Errorf("could not get epos replacements: %v", err)
		return nil, nil, domain.InternalServerError
	}

	return res, &summary, nil
}

// eposAmountExpr: EPOS amount (1000 = 1 pochka) — son bo'lsa numeric, aks holda NULL.
func eposAmountExpr(obj string) string {
	return "CASE WHEN jsonb_typeof(" + obj + "->'amount') = 'number' THEN (" + obj + "->>'amount')::numeric END"
}

// eposPackUnitSelect: grp.amount_sum (EPOS amount yig'indisi) ni donaga o'girib (amount / 1000 * unit_per_pack),
// butun pochka (pack_qty) va qoldiq dona (unit_qty) ga ajratadi. unit_per_pack 0/NULL bo'lsa 1 deb olinadi.
func eposPackUnitSelect(upp string) string {
	u := "COALESCE(NULLIF(" + upp + ", 0), 1)"
	units := "ROUND(COALESCE(amount_sum, 0) * " + u + " / 1000)::bigint"
	return units + " / " + u + " AS pack_qty, " + units + " % " + u + " AS unit_qty"
}

// GetEposReplacementNameCounts: Excel eksport uchun — filtrlangan natija bo'yicha
// muammoli tovarlar (original.name: soni, cheklar soni, unit_per_pack) va o'rniga berilgan tovarlar (replacements[].name)
// necha marta uchragani. Limit/offset qo'llanmaydi.
func (s *Services) GetEposReplacementNameCounts(ctx context.Context, params *domain.EposReplacementParams) (originals, replacements []domain.EposReplacementNameCount, err error) {
	cte, args, err := s.eposReplacementRows(params)
	if err != nil {
		return nil, nil, err
	}

	originals = []domain.EposReplacementNameCount{}
	err = s.db.WithContext(ctx).Raw(cte+`
	, grp AS (
		SELECT
			COALESCE(NULLIF(f.it->'original'->>'name', ''), '-') AS name,
			COUNT(*)                                            AS count,
			COUNT(DISTINCT NULLIF(f.sale_id, ''))               AS sale_count,
			MAX(p.unit_per_pack)                                AS unit_per_pack,
			MAX(p.material_code)                                AS material_code,
			SUM(` + eposAmountExpr("f.it->'original'") + `)    AS amount_sum
		FROM filtered f
		LEFT JOIN products p ON p.id = CASE WHEN f.it->>'product_id' ~ '` + uuidPattern + `' THEN (f.it->>'product_id')::uuid END
		GROUP BY 1
	)
	SELECT name, count, sale_count, unit_per_pack, material_code, ` + eposPackUnitSelect("unit_per_pack") + `
	FROM grp
	ORDER BY sale_count DESC, count DESC, name`, args...).Scan(&originals).Error
	if err != nil {
		s.log.Errorf("could not get epos replacement original counts: %v", err)
		return nil, nil, domain.InternalServerError
	}

	replacements = []domain.EposReplacementNameCount{}
	err = s.db.WithContext(ctx).Raw(cte+`
	, grp AS (
		SELECT
			COALESCE(NULLIF(r->>'name', ''), '-') AS name,
			COUNT(*)                              AS count,
			COUNT(DISTINCT NULLIF(sale_id, ''))   AS sale_count,
			MAX(NULLIF(r->>'barcode', ''))        AS barcode,
			SUM(` + eposAmountExpr("r") + `)     AS amount_sum
		FROM filtered
		CROSS JOIN LATERAL jsonb_array_elements(
			CASE WHEN jsonb_typeof(it->'replacements') = 'array' THEN it->'replacements' ELSE '[]'::jsonb END
		) r
		GROUP BY 1
	)
	SELECT g.name, g.count, g.sale_count, p.unit_per_pack, p.material_code, ` + eposPackUnitSelect("p.unit_per_pack") + `
	FROM grp g
	LEFT JOIN products p ON p.id = COALESCE(
		(SELECT p1.id FROM products p1
			WHERE g.barcode IS NOT NULL AND p1.barcode = g.barcode AND p1.deleted_at IS NULL LIMIT 1),
		(SELECT pb.product_id FROM product_barcodes pb
			WHERE g.barcode IS NOT NULL AND pb.barcode = g.barcode LIMIT 1),
		(SELECT p3.id FROM products p3
			WHERE g.name <> '-' AND p3.name = g.name AND p3.deleted_at IS NULL LIMIT 1)
	)
	ORDER BY g.sale_count DESC, g.count DESC, g.name`, args...).Scan(&replacements).Error
	if err != nil {
		s.log.Errorf("could not get epos replacement replacement counts: %v", err)
		return nil, nil, domain.InternalServerError
	}

	return originals, replacements, nil
}
