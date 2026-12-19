package services

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/lib/pq"
	"github.com/pharma-crm-backend/domain"
	"github.com/pharma-crm-backend/domain/constants"
	"gorm.io/gorm"
)

// Rezerv hujjatlari: reserves (hujjat) + reserve_details (qatorlar), imports/import_details kabi.
// Status oqimi: new -> (checking) -> checked -> done. Kassir/zaveduyushiy faqat 'new' hujjatga
// qo'shadi, menejer 'checked' qiladi, 1C 'checked' hujjatni olib 'done' qiladi.
// done bo'lgan hujjat va uning qatorlari o'zgarmaydi.

// reserveSelectSQL — hujjat qatorini do'kon va xodim nomlari bilan o'qish uchun.
const reserveSelectSQL = `
	SELECT
		r.id,
		r.dok_number,
		r.store_id,
		COALESCE(s.name, '')            AS store_name,
		COALESCE(s.store_code, 0)       AS store_code,
		r.status,
		r.total_quantity,
		r.total_product_count,
		COALESCE(r.comment, '')         AS comment,
		COALESCE(r.created_by::text, '') AS created_by,
		COALESCE(ce.full_name, '')       AS created_by_name,
		COALESCE(r.updated_by::text, '') AS updated_by,
		COALESCE(ue.full_name, '')       AS updated_by_name,
		r.completed_at,
		r.created_at,
		r.updated_at
	FROM reserves r
	LEFT JOIN stores s     ON s.id = r.store_id
	LEFT JOIN employees ce ON ce.id = r.created_by
	LEFT JOIN employees ue ON ue.id = r.updated_by
`

// reserveDetailSelectSQL — qatorlar; available_quantity hujjat do'konidagi qoldiq (birlikda).
const reserveDetailSelectSQL = `
	SELECT
		d.id,
		d.reserve_id,
		d.product_id,
		COALESCE(d.reserved_product_id::text, '') AS reserved_product_id,
		d.material_code,
		d.product_name,
		COALESCE(p.barcode, '')          AS barcode,
		COALESCE(p.unit_per_pack, 1)     AS unit_per_pack,
		d.quantity,
		d.checked_quantity,
		COALESCE(st.available_quantity, 0) AS available_quantity,
		COALESCE(d.created_by::text, '')  AS created_by,
		COALESCE(d.updated_by::text, '')  AS updated_by,
		COALESCE(ue.full_name, '')        AS updated_by_name,
		d.created_at,
		d.updated_at
	FROM reserve_details d
	JOIN reserves r        ON r.id = d.reserve_id
	LEFT JOIN products p   ON p.id = d.product_id
	LEFT JOIN employees ue ON ue.id = d.updated_by
	LEFT JOIN LATERAL (
		SELECT COALESCE(SUM(sp.unit_quantity), 0) AS available_quantity
		FROM store_products sp
		WHERE sp.product_id = d.product_id AND sp.store_id = r.store_id
	) st ON TRUE
`

// region Create

// CreateReserve — hujjat va (berilgan bo'lsa) qatorlarini bitta tranzaksiyada yaratadi.
func (s *Services) CreateReserve(
	ctx context.Context, req *domain.ReserveRequest, userId string,
) (*domain.Reserve, error) {
	if req.StoreId == "" {
		return nil, domain.NewError(http.StatusBadRequest, "reserve.store_id_required")
	}

	var reserveId string
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// dok_number bo'sh bo'lsa bazadagi sequence default'i ishlaydi.
		query := `
			INSERT INTO reserves (dok_number, store_id, comment, created_by, updated_by)
			VALUES (COALESCE(NULLIF(?, ''), 'RZ-' || nextval('reserves_dok_number_seq')), ?, NULLIF(?, ''), NULLIF(?, '')::uuid, NULLIF(?, '')::uuid)
			RETURNING id`

		if err := tx.Raw(query,
			strings.TrimSpace(req.DokNumber), req.StoreId, strings.TrimSpace(req.Comment), userId, userId,
		).Row().Scan(&reserveId); err != nil {
			if isUniqueViolation(err) {
				return domain.AlreadyExistsError
			}
			s.log.Errorf("reserve: could not create: %v", err)
			return domain.InternalServerError
		}

		if err := s.upsertReserveDetails(ctx, tx, reserveId, req.Items, userId); err != nil {
			return err
		}

		return s.refreshReserveTotals(ctx, tx, reserveId, userId)
	})
	if err != nil {
		return nil, err
	}

	return s.GetReserveById(ctx, reserveId)
}

// upsertReserveDetails — qatorlarni bitta statement bilan yozadi: mahsulot nomi va
// material_code products'dan snapshot qilinadi, 1C ro'yxatidagi qator ham bog'lanadi.
// Bitta requestda bir mahsulot ikki marta kelsa oxirgisi qoladi (ON CONFLICT bitta
// qatorga ikki marta tegolmaydi).
func (s *Services) upsertReserveDetails(
	ctx context.Context, tx *gorm.DB, reserveId string, items []domain.ReserveItemRequest, userId string,
) error {
	if len(items) == 0 {
		return nil
	}

	productIds := make([]string, 0, len(items))
	quantities := make([]float64, 0, len(items))
	position := make(map[string]int, len(items))

	for i, item := range items {
		productId := strings.TrimSpace(item.ProductId)
		if productId == "" {
			return domain.NewError(http.StatusBadRequest, fmt.Sprintf("reserve.empty_product_id: position=%d", i+1))
		}
		if item.Quantity < 0 {
			return domain.NewError(http.StatusBadRequest, fmt.Sprintf("reserve.invalid_quantity: position=%d", i+1))
		}

		if idx, ok := position[productId]; ok {
			quantities[idx] = item.Quantity
			continue
		}
		position[productId] = len(productIds)
		productIds = append(productIds, productId)
		quantities = append(quantities, item.Quantity)
	}

	query := `
		INSERT INTO reserve_details (
			reserve_id, product_id, reserved_product_id, material_code, product_name, quantity, created_by, updated_by
		)
		SELECT
			?::uuid,
			p.id,
			rp.id,
			COALESCE(p.material_code::text, ''),
			COALESCE(p.name, ''),
			t.quantity,
			NULLIF(?, '')::uuid,
			NULLIF(?, '')::uuid
		FROM unnest(?::uuid[], ?::numeric[]) AS t(product_id, quantity)
		JOIN products p ON p.id = t.product_id AND p.deleted_at IS NULL
		LEFT JOIN reserved_products rp ON rp.material_code = p.material_code::text
		ON CONFLICT (reserve_id, product_id) DO UPDATE SET
			quantity   = EXCLUDED.quantity,
			updated_by = EXCLUDED.updated_by,
			updated_at = NOW()
		RETURNING 1`

	var written []int
	result := tx.WithContext(ctx).Raw(query,
		reserveId, userId, userId, pq.Array(productIds), pq.Array(quantities),
	).Scan(&written)
	if result.Error != nil {
		s.log.Errorf("reserve: could not upsert %d details: %v", len(productIds), result.Error)
		return domain.InternalServerError
	}
	// JOIN products topilmagan qatorni tashlab ketadi — bunday holatda hujjat yarim qolmasligi
	// uchun butun tranzaksiya bekor qilinadi.
	if len(written) != len(productIds) {
		return domain.NewError(http.StatusBadRequest, "reserve.product_not_found")
	}

	return nil
}

// refreshReserveTotals — jami miqdor va mahsulot soni har doim qatorlardan hisoblanadi.
func (s *Services) refreshReserveTotals(ctx context.Context, tx *gorm.DB, reserveId, userId string) error {
	query := `
		UPDATE reserves SET
			total_quantity      = COALESCE((SELECT SUM(quantity) FROM reserve_details WHERE reserve_id = reserves.id), 0),
			total_product_count = (SELECT COUNT(*) FROM reserve_details WHERE reserve_id = reserves.id),
			updated_by          = COALESCE(NULLIF(?, '')::uuid, updated_by),
			updated_at          = NOW()
		WHERE id = ?`

	if err := tx.WithContext(ctx).Exec(query, userId, reserveId).Error; err != nil {
		s.log.Errorf("reserve: could not refresh totals of %s: %v", reserveId, err)
		return domain.InternalServerError
	}

	return nil
}

// region Get

func (s *Services) GetReserves(
	ctx context.Context, params *domain.ReserveQueryParams,
) ([]domain.Reserve, int64, error) {
	where := []string{"1 = 1"}
	args := []any{}

	if len(params.StoreIds) > 0 {
		where = append(where, "r.store_id IN (?)")
		args = append(args, params.StoreIds)
	} else if params.StoreId != "" {
		where = append(where, "r.store_id = ?")
		args = append(args, params.StoreId)
	}
	if params.CompanyId != "" {
		where = append(where, "EXISTS (SELECT 1 FROM stores cs WHERE cs.id = r.store_id AND cs.company_id = ?)")
		args = append(args, params.CompanyId)
	}
	if params.Status != "" {
		where = append(where, "r.status = ?")
		args = append(args, params.Status)
	}
	if params.Search != "" {
		where = append(where, "(r.dok_number ILIKE ? OR r.comment ILIKE ?)")
		args = append(args, "%"+params.Search+"%", "%"+params.Search+"%")
	}
	// Sana filtri Toshkent kunida: created_at timestamptz, UTC'da kesilsa kechqurungi
	// hujjatlar keyingi kunga tushib qolardi.
	if params.StartDate != "" {
		where = append(where, "(r.created_at AT TIME ZONE 'Asia/Tashkent')::date >= ?::date")
		args = append(args, params.StartDate)
	}
	if params.EndDate != "" {
		where = append(where, "(r.created_at AT TIME ZONE 'Asia/Tashkent')::date <= ?::date")
		args = append(args, params.EndDate)
	}
	condition := strings.Join(where, " AND ")

	var totalCount int64
	countQuery := `SELECT COUNT(*) FROM reserves r WHERE ` + condition
	if err := s.db.WithContext(ctx).Raw(countQuery, args...).Row().Scan(&totalCount); err != nil {
		s.log.Errorf("reserve: could not count: %v", err)
		return nil, 0, domain.InternalServerError
	}

	listArgs := append(append([]any{}, args...), params.Limit, params.Offset)
	listQuery := reserveSelectSQL + ` WHERE ` + condition + ` ORDER BY r.created_at DESC LIMIT ? OFFSET ?`

	var reserves []domain.Reserve
	if err := s.db.WithContext(ctx).Raw(listQuery, listArgs...).Scan(&reserves).Error; err != nil {
		s.log.Errorf("reserve: could not get list: %v", err)
		return nil, 0, domain.InternalServerError
	}

	return reserves, totalCount, nil
}

// GetReserveById — hujjat va uning barcha qatorlari.
func (s *Services) GetReserveById(ctx context.Context, id string) (*domain.Reserve, error) {
	var reserve domain.Reserve
	result := s.db.WithContext(ctx).Raw(reserveSelectSQL+` WHERE r.id = ?`, id).Scan(&reserve)
	if result.Error != nil {
		s.log.Errorf("reserve: could not get %s: %v", id, result.Error)
		return nil, domain.InternalServerError
	}
	if result.RowsAffected == 0 {
		return nil, domain.NotFoundError
	}

	// Hujjat ichidagi qatorlar statistikasiz: ular faqat detail ro'yxatida kerak.
	if err := s.db.WithContext(ctx).
		Raw(reserveDetailSelectSQL+` WHERE d.reserve_id = ? ORDER BY d.created_at ASC, d.id ASC`, id).
		Scan(&reserve.Details).Error; err != nil {
		s.log.Errorf("reserve: could not read details of %s: %v", id, err)
		return nil, domain.InternalServerError
	}

	return &reserve, nil
}

// GetReserveDetails — hujjat qatorlari
func (s *Services) GetReserveDetails(
	ctx context.Context, params *domain.ReserveDetailQueryParams,
) ([]domain.ReserveDetailListItem, int64, error) {
	where := []string{"d.reserve_id = ?"}
	args := []any{params.ReserveId}

	if params.Search != "" {
		where = append(where, "(d.product_name ILIKE ? OR d.material_code ILIKE ?)")
		args = append(args, "%"+params.Search+"%", "%"+params.Search+"%")
	}
	condition := strings.Join(where, " AND ")

	var totalCount int64
	countQuery := `SELECT COUNT(*) FROM reserve_details d WHERE ` + condition
	if err := s.db.WithContext(ctx).Raw(countQuery, args...).Row().Scan(&totalCount); err != nil {
		s.log.Errorf("reserve detail: could not count: %v", err)
		return nil, 0, domain.InternalServerError
	}

	pageQuery := reserveDetailSelectSQL + ` WHERE ` + condition + ` ORDER BY d.created_at ASC, d.id ASC`
	if params.Limit > 0 {
		pageQuery += ` LIMIT ? OFFSET ?`
		args = append(args, params.Limit, params.Offset)
	}

	// sold_* — hujjat do'konining oxirgi 15 / oldingi 15 kunlik savdosi, so'rov paytida
	// (storeSoldCTE). WITH so'rov boshida, shuning uchun uning argumentlari birinchi.
	soldCTE, soldArgs := storeSoldCTE(`(SELECT store_id FROM reserves WHERE id = ?::uuid)`, params.ReserveId)
	args = append(soldArgs, args...)

	listQuery := `
		WITH ` + soldCTE + `
		SELECT
			x.*,
			EXISTS (
				SELECT 1 FROM store_products h
				WHERE h.product_id = x.product_id AND h.store_id = r.store_id
			)                                              AS has_history,
			COALESCE(ss.last_window, 0)                    AS sold_quantity_15d,
			COALESCE(ss.prev_window, 0)                    AS sold_quantity_prev_15d,
			ROUND(COALESCE(ss.last_window, 0)::numeric
				/ COALESCE(NULLIF(x.unit_per_pack, 0), 1), 2)      AS sold_packs_15d,
			ROUND(COALESCE(ss.prev_window, 0)::numeric
				/ COALESCE(NULLIF(x.unit_per_pack, 0), 1), 2)      AS sold_packs_prev_15d,
			COALESCE(lprice.retail_price_vat, 0)           AS retail_price_vat,
			ROUND(COALESCE(ss.last_window, 0)::numeric
				/ COALESCE(NULLIF(x.unit_per_pack, 0), 1)
				* COALESCE(lprice.retail_price_vat, 0), 2)         AS sold_amount_15d,
			` + storeSoldChangePercentSQL + `                AS sold_change_percent,
			-- 1C ro'yxatida yo'q (qo'lda kiritilgan) mahsulot reserved-products'dagi kabi aktiv.
			COALESCE(rp.is_active, TRUE)                   AS is_active
		FROM (` + pageQuery + `) x
		JOIN reserves r ON r.id = x.reserve_id
		LEFT JOIN reserved_products rp ON rp.material_code = x.material_code
		LEFT JOIN ss ON ss.product_id = x.product_id
		LEFT JOIN LATERAL (
			SELECT idd.retail_price_vat
			FROM import_details idd
			WHERE idd.product_id = x.product_id
			ORDER BY idd.created_at DESC
			LIMIT 1
		) lprice ON TRUE
		ORDER BY x.created_at ASC, x.id ASC`

	var details []domain.ReserveDetailListItem
	if err := s.db.WithContext(ctx).Raw(listQuery, args...).Scan(&details).Error; err != nil {
		s.log.Errorf("reserve detail: could not get list: %v", err)
		return nil, 0, domain.InternalServerError
	}

	return details, totalCount, nil
}

// region Update

// UpdateReserveStatus — new -> checking -> done. done bo'lgan hujjat qayta o'zgarmaydi.
func (s *Services) UpdateReserveStatus(
	ctx context.Context, id, status, userId string,
) (*domain.Reserve, error) {
	if !isValidReserveStatus(status) {
		return nil, domain.NewError(http.StatusBadRequest, "reserve.invalid_status")
	}

	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		current, err := s.lockReserveStatus(ctx, tx, id)
		if err != nil {
			return err
		}
		if current == constants.GeneralStatusDone {
			return domain.AlreadyCompletedError
		}

		// done bo'lganda completed_at yoziladi, orqaga qaytarilsa tozalanadi.
		query := `
			UPDATE reserves SET
				status       = ?,
				completed_at = CASE WHEN ? = 'done' THEN NOW() ELSE NULL END,
				updated_by   = COALESCE(NULLIF(?, '')::uuid, updated_by),
				updated_at   = NOW()
			WHERE id = ?`

		if err := tx.WithContext(ctx).Exec(query, status, status, userId, id).Error; err != nil {
			s.log.Errorf("reserve: could not update status of %s: %v", id, err)
			return domain.InternalServerError
		}

		return nil
	})
	if err != nil {
		return nil, err
	}

	return s.GetReserveById(ctx, id)
}

// MarkReserveChecked — menejer hujjatni tekshirib bo'lganini belgilaydi: new/checking -> checked.
// Shundan keyin quick-add bu hujjatga qo'shmaydi (yangi 'new' hujjat ochadi), 1C esa uni
// TakeStoreReserveForOnec orqali olib 'done' qiladi.
func (s *Services) MarkReserveChecked(ctx context.Context, id, userId string) (*domain.Reserve, error) {
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		current, err := s.lockReserveStatus(ctx, tx, id)
		if err != nil {
			return err
		}
		switch current {
		case constants.GeneralStatusDone:
			return domain.AlreadyCompletedError
		case constants.GeneralStatusChecked:
			return domain.NewError(http.StatusConflict, "reserve.already_checked")
		}

		query := `
			UPDATE reserves SET
				status     = ?,
				updated_by = COALESCE(NULLIF(?, '')::uuid, updated_by),
				updated_at = NOW()
			WHERE id = ?`

		if err := tx.WithContext(ctx).Exec(query, constants.GeneralStatusChecked, userId, id).Error; err != nil {
			s.log.Errorf("reserve: could not mark %s as checked: %v", id, err)
			return domain.InternalServerError
		}

		return nil
	})
	if err != nil {
		return nil, err
	}

	return s.GetReserveById(ctx, id)
}

// UpsertReserveDetail — hujjatga mahsulot qo'shadi yoki miqdorini yangilaydi.
func (s *Services) UpsertReserveDetail(
	ctx context.Context, req *domain.ReserveDetailRequest, userId string,
) (*domain.ReserveDetail, error) {
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := s.checkReserveEditable(ctx, tx, req.ReserveId); err != nil {
			return err
		}

		items := []domain.ReserveItemRequest{{ProductId: req.ProductId, Quantity: req.Quantity}}
		if err := s.upsertReserveDetails(ctx, tx, req.ReserveId, items, userId); err != nil {
			return err
		}

		return s.refreshReserveTotals(ctx, tx, req.ReserveId, userId)
	})
	if err != nil {
		return nil, err
	}

	return s.getReserveDetailByProduct(ctx, req.ReserveId, req.ProductId)
}

// UpdateReserveDetail — faqat berilgan maydonlarni yangilaydi (quantity, checked_quantity).
func (s *Services) UpdateReserveDetail(
	ctx context.Context, id string, req *domain.ReserveDetailUpdateRequest, userId string,
) (*domain.ReserveDetail, error) {
	if req.Quantity == nil && req.CheckedQuantity == nil {
		return nil, domain.NewError(http.StatusBadRequest, "reserve.nothing_to_update")
	}
	if (req.Quantity != nil && *req.Quantity < 0) || (req.CheckedQuantity != nil && *req.CheckedQuantity < 0) {
		return nil, domain.NewError(http.StatusBadRequest, "reserve.invalid_quantity")
	}

	var reserveId string
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.WithContext(ctx).
			Raw(`SELECT reserve_id FROM reserve_details WHERE id = ?`, id).
			Row().Scan(&reserveId); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return domain.NotFoundError
			}
			s.log.Errorf("reserve detail: could not get %s: %v", id, err)
			return domain.InternalServerError
		}

		if err := s.checkReserveEditable(ctx, tx, reserveId); err != nil {
			return err
		}

		query := `
			UPDATE reserve_details SET
				quantity         = COALESCE(?::numeric, quantity),
				checked_quantity = COALESCE(?::numeric, checked_quantity),
				updated_by       = COALESCE(NULLIF(?, '')::uuid, updated_by),
				updated_at       = NOW()
			WHERE id = ?`

		if err := tx.WithContext(ctx).Exec(query, req.Quantity, req.CheckedQuantity, userId, id).Error; err != nil {
			s.log.Errorf("reserve detail: could not update %s: %v", id, err)
			return domain.InternalServerError
		}

		return s.refreshReserveTotals(ctx, tx, reserveId, userId)
	})
	if err != nil {
		return nil, err
	}

	var detail domain.ReserveDetail
	if err := s.db.WithContext(ctx).Raw(reserveDetailSelectSQL+` WHERE d.id = ?`, id).Scan(&detail).Error; err != nil {
		s.log.Errorf("reserve detail: could not read %s: %v", id, err)
		return nil, domain.InternalServerError
	}

	return &detail, nil
}

// QuickAddReserveDetail — bitta so'rov bilan qo'shish: frontend faqat do'kon, mahsulot va
// miqdorni yuboradi. Do'konning ochiq hujjati (status = new) topiladi, bo'lmasa yangisi
// 'new' bilan ochiladi; mahsulot allaqachon bo'lsa miqdor USTIGA QO'SHILADI (almashtirilmaydi).
//
// Butun amal bitta tranzaksiyada va do'kon bo'yicha advisory lock ostida: ikkita parallel
// so'rov bitta do'konga ikkita hujjat ochib yuborishi mumkin emas.
func (s *Services) QuickAddReserveDetail(
	ctx context.Context, req *domain.ReserveQuickDetailRequest, userId string,
) (*domain.ReserveDetail, error) {
	if req.StoreId == "" {
		return nil, domain.NewError(http.StatusBadRequest, "reserve.store_id_required")
	}
	if req.Quantity <= 0 {
		return nil, domain.NewError(http.StatusBadRequest, "reserve.invalid_quantity")
	}

	var reserveId string
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.WithContext(ctx).
			Exec(`SELECT pg_advisory_xact_lock(hashtext(?))`, "reserve_quick:"+req.StoreId).Error; err != nil {
			s.log.Errorf("reserve: could not acquire quick add lock: %v", err)
			return domain.InternalServerError
		}

		// Ochiq hujjat: eng oxirgi yaratilgan 'new' hujjat. Menejer uni 'checked' qilgan
		// bo'lsa (yoki boshqa holatda bo'lsa) unga qo'shilmaydi — pastda yangisi ochiladi.
		// Menejer shu payt statusni o'zgartirayotgan bo'lsa FOR UPDATE kutadi va qatorni
		// qayta tekshiradi: 'new' bo'lmay qolgan hujjat tanlanmaydi.
		err := tx.WithContext(ctx).Raw(`
			SELECT id FROM reserves
			WHERE store_id = ? AND status = ?
			ORDER BY created_at DESC
			LIMIT 1
			FOR UPDATE
		`, req.StoreId, constants.GeneralStatusNew).Row().Scan(&reserveId)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			s.log.Errorf("reserve: could not find open document of store %s: %v", req.StoreId, err)
			return domain.InternalServerError
		}

		if reserveId == "" {
			createQuery := `
				INSERT INTO reserves (dok_number, store_id, created_by, updated_by)
				VALUES ('RZ-' || nextval('reserves_dok_number_seq'), ?, NULLIF(?, '')::uuid, NULLIF(?, '')::uuid)
				RETURNING id`

			if err := tx.WithContext(ctx).Raw(createQuery, req.StoreId, userId, userId).
				Row().Scan(&reserveId); err != nil {
				s.log.Errorf("reserve: could not create document for store %s: %v", req.StoreId, err)
				return domain.InternalServerError
			}
		}

		if err := s.checkQuickAddStockLimit(ctx, tx, req, reserveId); err != nil {
			return err
		}

		addQuery := `
			INSERT INTO reserve_details (
				reserve_id, product_id, reserved_product_id, material_code, product_name, quantity, created_by, updated_by
			)
			SELECT
				?::uuid,
				p.id,
				rp.id,
				COALESCE(p.material_code::text, ''),
				COALESCE(p.name, ''),
				?::numeric,
				NULLIF(?, '')::uuid,
				NULLIF(?, '')::uuid
			FROM products p
			LEFT JOIN reserved_products rp ON rp.material_code = p.material_code::text
			WHERE p.id = ?::uuid AND p.deleted_at IS NULL
			ON CONFLICT (reserve_id, product_id) DO UPDATE SET
				quantity   = reserve_details.quantity + EXCLUDED.quantity,
				updated_by = EXCLUDED.updated_by,
				updated_at = NOW()
			RETURNING id`

		var detailIds []string
		result := tx.WithContext(ctx).Raw(addQuery,
			reserveId, req.Quantity, userId, userId, req.ProductId,
		).Scan(&detailIds)
		if result.Error != nil {
			s.log.Errorf("reserve: could not quick add product %s: %v", req.ProductId, result.Error)
			return domain.InternalServerError
		}
		if len(detailIds) == 0 {
			return domain.NewError(http.StatusBadRequest, "reserve.product_not_found")
		}

		return s.refreshReserveTotals(ctx, tx, reserveId, userId)
	})
	if err != nil {
		return nil, err
	}

	return s.getReserveDetailByProduct(ctx, reserveId, req.ProductId)
}

// region Onec

// TakeStoreReserveForOnec — do'konning menejer tekshirgan ('checked') BARCHA hujjatlarini
// qatorlari bilan qaytaradi va o'sha tranzaksiyada 'done' qiladi (eskisi birinchi).
// Tayyor hujjat bo'lmasa 404.
func (s *Services) TakeStoreReserveForOnec(ctx context.Context, storeCode int) ([]domain.Reserve, error) {
	reserves := []domain.Reserve{}

	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var storeId string
		if err := tx.Raw(`SELECT id FROM stores WHERE store_code = ?`, storeCode).Row().Scan(&storeId); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return domain.NewError(http.StatusNotFound, "reserve.store_not_found")
			}
			s.log.Errorf("reserve: could not find store by code %d: %v", storeCode, err)
			return domain.InternalServerError
		}

		// 1C faqat menejer tekshirgan ('checked') hujjatlarni oladi — hammasi birdaniga.
		// SKIP LOCKED: parallel ikki chaqiruv bitta hujjatni ikki marta olmaydi.
		var reserveIds []string
		if err := tx.Raw(`
			SELECT id FROM reserves
			WHERE store_id = ? AND status = ?
			ORDER BY created_at ASC
			FOR UPDATE SKIP LOCKED
		`, storeId, constants.GeneralStatusChecked).Scan(&reserveIds).Error; err != nil {
			s.log.Errorf("reserve: could not find checked documents of store %d: %v", storeCode, err)
			return domain.InternalServerError
		}
		if len(reserveIds) == 0 {
			// Do'konda 1C uchun tayyor (checked) hujjat yo'q.
			return domain.NotFoundError
		}

		if err := tx.Exec(`
			UPDATE reserves
			SET status = ?, completed_at = NOW(), updated_at = NOW()
			WHERE id IN ?
		`, constants.GeneralStatusDone, reserveIds).Error; err != nil {
			s.log.Errorf("reserve: could not complete documents %v: %v", reserveIds, err)
			return domain.InternalServerError
		}

		// Hujjatlar va qatorlari yangilangan holatda (status = done) o'qiladi.
		if err := tx.Raw(reserveSelectSQL+` WHERE r.id IN ? ORDER BY r.created_at ASC`, reserveIds).
			Scan(&reserves).Error; err != nil {
			s.log.Errorf("reserve: could not read documents %v: %v", reserveIds, err)
			return domain.InternalServerError
		}

		var details []domain.ReserveDetail
		if err := tx.Raw(reserveDetailSelectSQL+` WHERE d.reserve_id IN ? ORDER BY d.created_at ASC, d.id ASC`, reserveIds).
			Scan(&details).Error; err != nil {
			s.log.Errorf("reserve: could not read details of %v: %v", reserveIds, err)
			return domain.InternalServerError
		}
		byReserve := make(map[string][]domain.ReserveDetail, len(reserves))
		for _, d := range details {
			byReserve[d.ReserveId] = append(byReserve[d.ReserveId], d)
		}
		for i := range reserves {
			reserves[i].Details = byReserve[reserves[i].Id]
		}

		return nil
	})
	if err != nil {
		return nil, err
	}

	for _, r := range reserves {
		s.log.Infof("reserve %s (store_code=%d) taken by 1C: %d products, %.2f total",
			r.DokNumber, storeCode, r.TotalProductCount, r.TotalQuantity)
	}

	return reserves, nil
}

// region Delete

// DeleteReserve — faqat 'new' holatidagi hujjat o'chiriladi, qatorlar CASCADE bilan ketadi.
func (s *Services) DeleteReserve(ctx context.Context, id string) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		current, err := s.lockReserveStatus(ctx, tx, id)
		if err != nil {
			return err
		}
		if current != constants.GeneralStatusNew {
			return domain.NewError(http.StatusConflict, "reserve.only_new_can_be_deleted")
		}

		if err := tx.WithContext(ctx).Exec(`DELETE FROM reserves WHERE id = ?`, id).Error; err != nil {
			s.log.Errorf("reserve: could not delete %s: %v", id, err)
			return domain.InternalServerError
		}

		return nil
	})
}

func (s *Services) DeleteReserveDetail(ctx context.Context, id, userId string) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var reserveId string
		err := tx.WithContext(ctx).
			Raw(`DELETE FROM reserve_details WHERE id = ? RETURNING reserve_id`, id).
			Row().Scan(&reserveId)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return domain.NotFoundError
			}
			s.log.Errorf("reserve detail: could not delete %s: %v", id, err)
			return domain.InternalServerError
		}

		return s.refreshReserveTotals(ctx, tx, reserveId, userId)
	})
}

const (
	// reserveEnoughStockQuantity — do'kondagi qoldiq shundan ko'p PACHKA bo'lsa rezerv
	// qabul qilinmaydi: mahsulot yetarli, buyurtma berish kerak emas.
	reserveEnoughStockQuantity = 5

	// Narx bo'yicha miqdor chegarasi. Qimmat dorini ko'p rezerv qilib qo'yish mumkin emas.
	// Cheklov so'rovdagi miqdorga emas, hujjatdagi YIG'INDIGA qo'yiladi: quick-add miqdorni
	// ustiga qo'shib borgani uchun aks holda bir necha marta chaqirib chetlab o'tish mumkin.
	reserveQuickPriceTierCheap  = 100000.0 // shu narxgacha — 10 ta
	reserveQuickPriceTierMedium = 200000.0 // 100 000 dan 200 000 gacha — 5 ta
	reserveQuickMaxCheap        = 10
	reserveQuickMaxMedium       = 5
	reserveQuickMaxExpensive    = 2
)

// reserveQuickAddMaxQuantity — mahsulot narxiga qarab hujjatga kiritish mumkin bo'lgan
// maksimal miqdor. Narx topilmasa (hech qayerda qoldiq bo'lmagan yangi mahsulot) eng
// yumshoq chegara — 10 ta — qo'llanadi.
func reserveQuickAddMaxQuantity(retailPrice float64) float64 {
	switch {
	case retailPrice >= reserveQuickPriceTierMedium:
		return reserveQuickMaxExpensive
	case retailPrice > reserveQuickPriceTierCheap:
		return reserveQuickMaxMedium
	default:
		return reserveQuickMaxCheap
	}
}

// checkQuickAddStockLimit — do'kondagi qoldiqqa qarab quick-add ga ruxsat beradi.
// Qoldiq PACHKA (upakovka) hisobida solishtiriladi: store_products.unit_quantity donada
// yuritiladi, shuning uchun u products.unit_per_pack ga bo'linadi. Masalan 1 pachka 30 dona
// bo'lsa: 30 dona = 1 pachka (ruxsat), 180 dona = 6 pachka (rad etiladi).
//
//	pachka > 5   — rad etiladi, mahsulot yetarli;
//	pachka 1..5  — oxirgi 1 oyda shu do'konda sotilmagan bo'lsa rad etiladi (qoldiq yetarli);
//	pachka 0     — qoldiq yo'q, rezerv qilish mumkin (savdo tekshiruvi qo'llanmaydi).
//
// Narx chegarasi (10 / 5 / 2) esa YUQORIDAGI holatlarning hammasida ishlaydi — qoldiq
// bor-yo'qligidan, sotilgan-sotilmaganidan va unit_per_pack qiymatidan qat'i nazar.
// Shu sababli bo'linmaydigan (unit_per_pack = 1) dorilar ham cheksiz emas.
//
// So'rovdagi va hujjatdagi miqdor ham pachkada tushuniladi, shuning uchun ular o'girilmaydi.
// sales.completed_at UTC wall-clock da yoziladi, shuning uchun chegara AT TIME ZONE 'UTC'.
func (s *Services) checkQuickAddStockLimit(
	ctx context.Context, tx *gorm.DB, req *domain.ReserveQuickDetailRequest, reserveId string,
) error {
	var row struct {
		AvailableUnits  float64 `gorm:"column:available_units"`
		CurrentQuantity float64 `gorm:"column:current_quantity"`
		UnitPerPack     int     `gorm:"column:unit_per_pack"`
		SoldLastMonth   bool    `gorm:"column:sold_last_month"`
		RetailPrice     float64 `gorm:"column:retail_price"`
	}

	query := `
		SELECT
			COALESCE((
				SELECT SUM(sp.unit_quantity) FROM store_products sp
				WHERE sp.store_id = ?::uuid AND sp.product_id = ?::uuid
			), 0) AS available_units,
			COALESCE((
				SELECT rd.quantity FROM reserve_details rd
				WHERE rd.reserve_id = ?::uuid AND rd.product_id = ?::uuid
			), 0) AS current_quantity,
			COALESCE(NULLIF((
				SELECT p.unit_per_pack FROM products p WHERE p.id = ?::uuid
			), 0), 1) AS unit_per_pack,
			EXISTS (
				SELECT 1 FROM cart_items ci
				JOIN store_products sp ON sp.id = ci.store_product_id
				JOIN sales sl ON sl.id = ci.sale_id
				WHERE sl.store_id = ?::uuid AND sp.product_id = ?::uuid
				  AND sl.stage IN (?)
				  AND sl.completed_at >= (NOW() - INTERVAL '1 month') AT TIME ZONE 'UTC'
			) AS sold_last_month,
			-- Narx shu do'kondagi qoldiqdan olinadi; do'konda qoldiq bo'lmasa boshqa
			-- do'konlardagi narx, u ham bo'lmasa 0 (eng yumshoq chegara).
			COALESCE(
				(SELECT MAX(sp.retail_price) FROM store_products sp
					WHERE sp.store_id = ?::uuid AND sp.product_id = ?::uuid),
				(SELECT MAX(sp.retail_price) FROM store_products sp
					WHERE sp.product_id = ?::uuid),
				0
			) AS retail_price`

	if err := tx.WithContext(ctx).
		Raw(query, req.StoreId, req.ProductId, reserveId, req.ProductId, req.ProductId,
			req.StoreId, req.ProductId, constants.FinishedSaleStages,
			req.StoreId, req.ProductId, req.ProductId).
		Scan(&row).Error; err != nil {
		s.log.Errorf("reserve: could not check stock limit for product %s: %v", req.ProductId, err)
		return domain.InternalServerError
	}

	unitPerPack := row.UnitPerPack
	if unitPerPack <= 0 {
		unitPerPack = 1
	}
	availablePacks := row.AvailableUnits / float64(unitPerPack)

	if availablePacks > reserveEnoughStockQuantity {
		return domain.NewError(http.StatusBadRequest, fmt.Sprintf(
			"reserve.enough_in_stock: available_packs=%.2f, available_units=%.0f, unit_per_pack=%d, threshold=%d",
			availablePacks, row.AvailableUnits, unitPerPack, reserveEnoughStockQuantity))
	}

	// Savdo tekshiruvi faqat qoldiq bor mahsulotga tegishli: qoldiq yo'q bo'lsa
	// "sizda yetarli bor" deyishning ma'nosi yo'q.
	if availablePacks > 0 && !row.SoldLastMonth {
		return domain.NewError(http.StatusBadRequest, fmt.Sprintf(
			"reserve.no_sales_last_month: sizda yetarli bor va oxirgi 1 oyda hech qanday savdo qilmagansiz, available_packs=%.2f, available_units=%.0f",
			availablePacks, row.AvailableUnits))
	}

	// Narx chegarasi har qanday holatda: qoldiq 0 bo'lsa ham, unit_per_pack = 1 bo'lsa ham.
	maxQuantity := reserveQuickAddMaxQuantity(row.RetailPrice)
	if row.CurrentQuantity+req.Quantity > maxQuantity {
		return domain.NewError(http.StatusBadRequest, fmt.Sprintf(
			"reserve.quantity_limit: max=%.0f, current=%.0f, requested=%.0f, retail_price=%.0f, available_packs=%.2f",
			maxQuantity, row.CurrentQuantity, req.Quantity, row.RetailPrice, availablePacks))
	}

	return nil
}

// region Helpers

// getOpenReserveId — do'konning ochiq hujjati: eng oxirgi yaratilgan 'new' hujjat.
// Ochiq hujjat bo'lmasa bo'sh satr qaytadi. QuickAddReserveDetail shu qoidani FOR UPDATE
// bilan takrorlaydi — ikkalasi bir xil hujjatni ko'rsatishi shart.
func (s *Services) getOpenReserveId(ctx context.Context, storeId string) (string, error) {
	if storeId == "" {
		return "", nil
	}

	var reserveId string
	err := s.db.WithContext(ctx).Raw(`
		SELECT id FROM reserves
		WHERE store_id = ? AND status = ?
		ORDER BY created_at DESC
		LIMIT 1
	`, storeId, constants.GeneralStatusNew).Row().Scan(&reserveId)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", nil
		}
		s.log.Errorf("reserve: could not find open document of store %s: %v", storeId, err)
		return "", domain.InternalServerError
	}

	return reserveId, nil
}

// lockReserveStatus — hujjatni FOR UPDATE bilan qulflab statusini o'qiydi: parallel
// so'rovlar bir vaqtda statusni o'zgartirib yubormasligi uchun.
func (s *Services) lockReserveStatus(ctx context.Context, tx *gorm.DB, id string) (string, error) {
	var status string
	err := tx.WithContext(ctx).Raw(`SELECT status FROM reserves WHERE id = ? FOR UPDATE`, id).Row().Scan(&status)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", domain.NotFoundError
		}
		s.log.Errorf("reserve: could not lock %s: %v", id, err)
		return "", domain.InternalServerError
	}

	return status, nil
}

// checkReserveEditable — yakunlangan hujjatning qatorlari o'zgartirilmaydi.
func (s *Services) checkReserveEditable(ctx context.Context, tx *gorm.DB, reserveId string) error {
	status, err := s.lockReserveStatus(ctx, tx, reserveId)
	if err != nil {
		return err
	}
	if status == constants.GeneralStatusDone {
		return domain.AlreadyCompletedError
	}

	return nil
}

func (s *Services) getReserveDetailByProduct(ctx context.Context, reserveId, productId string) (*domain.ReserveDetail, error) {
	var detail domain.ReserveDetail
	err := s.db.WithContext(ctx).
		Raw(reserveDetailSelectSQL+` WHERE d.reserve_id = ? AND d.product_id = ?`, reserveId, productId).
		Scan(&detail).Error
	if err != nil {
		s.log.Errorf("reserve detail: could not read (%s, %s): %v", reserveId, productId, err)
		return nil, domain.InternalServerError
	}

	return &detail, nil
}

func isValidReserveStatus(status string) bool {
	switch status {
	case constants.GeneralStatusNew, constants.GeneralStatusChecking, constants.GeneralStatusChecked, constants.GeneralStatusDone:
		return true
	}

	return false
}
