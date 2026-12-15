package services

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/pharma-crm-backend/domain"
	"github.com/pharma-crm-backend/domain/constants"
	"github.com/lib/pq"
	"github.com/pharma-crm-backend/pkg/utils"
	"gorm.io/gorm"
)

// marking_unit_sales: har bir markirovka bo'yicha nechta dona sotilgan (sold_quantity)
// va nechta qolgan (stock_quantity). Bir markirovka = bitta pachka = unit_per_pack dona.
// Qator markirovka birinchi marta yakunlangan savdoda uchraganda yaratiladi.
//
// Aptekalarda ochilgan pachkaning o'zi bor, lekin markirovkasi sotilgan deb turishi mumkin. Shuning
// uchun eski markirovkalarda imkoniyat (extra_quantity) bor: qoldiqdan tashqari yana shuncha dona
// sotish mumkin. Sotuvda avval qoldiqdan, yetmasa imkoniyatdan olinadi; imkoniyat bir necha savdoda
// ishlatiladi. Qoida: stock_quantity + extra_quantity hech qachon bir pachkadan oshmaydi.
// Yangi markirovkalarda imkoniyat 0.
// is_blocked ni baza hisoblaydi: qoldiq ham, imkoniyat ham 0. Vozvratda qoldiq qaytsa false bo'ladi.
//
// Imkoniyat faqat ofd_type = NEW_EPOS do'konlarda ishlaydi (isNewEposStore). Boshqa do'konlarda
// eski logika: faqat qoldiq bo'yicha sotiladi, extra_quantity ishlatilmaydi va o'zgarmaydi.

type markingUnitSale struct {
	Id            string
	UnitPerPack   int
	SoldQuantity  int
	StockQuantity int
	ExtraQuantity int
}

type markingCartItem struct {
	Id             string
	ProductId      string
	StoreId        string
	StoreProductId string
	ProductName    string
	UnitPerPack    int
	UnitQuantity   int
	Markings       utils.StringArray `gorm:"type:text[]"`
}

// isNewEposStore: do'konda markirovkaning yangi logikasi ishlaydimi (stores.ofd_type = NEW_EPOS).
func (s *Services) isNewEposStore(ctx context.Context, tx *gorm.DB, storeId string) (bool, error) {
	if storeId == "" {
		return false, nil
	}

	var ok bool
	err := tx.WithContext(ctx).
		Raw(`SELECT EXISTS (SELECT 1 FROM stores WHERE id = ? AND ofd_type = ?)`, storeId, constants.OfdTypeNewEpos).
		Scan(&ok).Error
	if err != nil {
		s.log.Errorf("could not get ofd_type of store(%s): %v", storeId, err)
		return false, domain.InternalServerError
	}

	return ok, nil
}

// getMarkingAvailableUnits: har bir markirovkadan yana nechta dona sotish mumkin —
// NEW_EPOS do'konda qoldiq + imkoniyat, boshqalarida faqat qoldiq.
// Jadvalda yo'q markirovka hali ochilmagan pachka — unit_per_pack dona.
func (s *Services) getMarkingAvailableUnits(ctx context.Context, tx *gorm.DB, markings []string, unitPerPack int, newEpos bool) (map[string]int, error) {
	res := make(map[string]int, len(markings))
	if len(markings) == 0 {
		return res, nil
	}

	var rows []struct {
		Marking   string
		Available int
	}
	err := tx.WithContext(ctx).
		Raw(`SELECT marking, stock_quantity + CASE WHEN ? THEN extra_quantity ELSE 0 END AS available FROM marking_unit_sales WHERE marking IN ?`, newEpos, markings).
		Scan(&rows).Error
	if err != nil {
		s.log.Errorf("could not get marking_unit_sales stock: %v", err)
		return nil, domain.InternalServerError
	}

	for _, m := range markings {
		res[m] = max(unitPerPack, 1)
	}
	for _, r := range rows {
		res[r.Marking] = r.Available
	}

	return res, nil
}

// GetCartItemMarkingStock: cart_item'dagi markirovkaning sotilgan/qolgan donasi va bloklangani.
// Jadvalda yo'q markirovka hali ochilmagan pachka — unit_per_pack dona.
// NEW_EPOS bo'lmagan do'konda imkoniyat ishlamaydi: extra_quantity 0, qoldiq 0 bo'lsa bloklangan.
func (s *Services) GetCartItemMarkingStock(ctx context.Context, cartItemId, marking string) (*domain.MarkingStock, error) {
	var res domain.MarkingStock
	result := s.db.WithContext(ctx).Raw(`
	SELECT
		CASE WHEN st.ofd_type = ? THEN COALESCE(mus.is_blocked, false)
			ELSE COALESCE(mus.stock_quantity = 0, false) END AS is_blocked,
		COALESCE(mus.sold_quantity, 0) AS sold_quantity,
		COALESCE(mus.stock_quantity, GREATEST(p.unit_per_pack, 1)) AS stock_quantity,
		CASE WHEN st.ofd_type = ? THEN COALESCE(mus.extra_quantity, 0) ELSE 0 END AS extra_quantity,
		-- GetMarkingInfo dagi savdolar (faqat SALE, stage 9), qisqa ko'rinishda. completed_at — UTC (zonasiz),
		-- mus.created_at — timestamptz: UTC ga o'giriladi; 1 daqiqa — app va DB soatlari farqi uchun.
		COALESCE((
			SELECT jsonb_agg(jsonb_build_object(
				'sale_number', s2.sale_number,
				'completed_at', to_char(s2.completed_at, 'YYYY-MM-DD"T"HH24:MI:SS.US"Z"'), -- UTC, boshqa javoblardagidek Z bilan
				'employee_name', e2.full_name
			) ORDER BY s2.completed_at DESC)
			FROM cart_items ci2
			JOIN sales s2 ON s2.id = ci2.sale_id
			LEFT JOIN employees e2 ON e2.id = s2.employee_id
			WHERE mus.id IS NOT NULL
				AND ci2.markings @> ARRAY[mus.marking]::text[]
				AND s2.stage = ? AND s2.sale_type = ?
				AND s2.completed_at >= (mus.created_at AT TIME ZONE 'UTC') - interval '1 minute'
		), '[]'::jsonb) AS sales
	FROM cart_items ci
	JOIN sales s ON s.id = ci.sale_id
	LEFT JOIN stores st ON st.id = s.store_id
	JOIN store_products sp ON sp.id = ci.store_product_id
	JOIN products p ON p.id = sp.product_id
	-- 31 belgili kod bo'yicha eng birinchi yaratilgan qator (dumi o'zgartirilib keyin
	-- sotilgan variant emas, asl markirovka). left(marking, 31) bo'yicha indeks bor (000280).
	LEFT JOIN LATERAL (
		SELECT * FROM marking_unit_sales
		WHERE left(marking, 31) = ?
		ORDER BY created_at, id
		LIMIT 1
	) mus ON TRUE
	WHERE ci.id = ?`, constants.OfdTypeNewEpos, constants.OfdTypeNewEpos,
		constants.SaleStageFinished, constants.SaleTypeSale,
		markingCode(strings.TrimLeft(strings.TrimSpace(marking), "\x1d")), cartItemId).Scan(&res)
	if result.Error != nil {
		s.log.Errorf("could not get marking stock of cart_item(%s): %v", cartItemId, result.Error)
		return nil, domain.InternalServerError
	}
	if result.RowsAffected == 0 {
		return nil, domain.NotFoundError
	}

	return &res, nil
}

// Xabar: "marking.not.enough:<qoldiq>:<mahsulot nomi>" — nom oxirida, chunki
// uning ichida ham ":" bo'lishi mumkin. code: savatga qo'shishda 409, /sale/final da 400.
func markingNotEnoughError(code, available int, productName string) error {
	return domain.NewError(
		code,
		fmt.Sprintf("%s:%d:%s", domain.MarkingNotEnoughError.Message, available, productName),
	)
}

// Xabar: "marking.sold.in.other.store:<sotilgan>:<qoldiq>:<apteka nomi>" — nom oxirida,
// chunki uning ichida ham ":" bo'lishi mumkin.
func markingSoldInOtherStoreError(sold, stock int, storeName string) error {
	return domain.NewError(
		domain.MarkingSoldInOtherStoreError.Code,
		fmt.Sprintf("%s:%d:%d:%s", domain.MarkingSoldInOtherStoreError.Message, sold, stock, storeName),
	)
}

// checkMarkingStore: markirovka boshqa aptekada ochilgan (sotilgan) bo'lsa xato beradi.
// Jadvalda yo'q yoki store_id'si bo'sh qator tekshirilmaydi.
func (s *Services) checkMarkingStore(ctx context.Context, tx *gorm.DB, marking, storeId string) error {
	if marking == "" || storeId == "" {
		return nil
	}

	var row struct {
		StoreId       string
		StoreName     string
		SoldQuantity  int
		StockQuantity int
	}
	result := tx.WithContext(ctx).Raw(`
	SELECT mus.store_id, COALESCE(st.name, '') AS store_name, mus.sold_quantity, mus.stock_quantity
	FROM marking_unit_sales mus
	LEFT JOIN stores st ON st.id = mus.store_id
	WHERE mus.marking = ? AND mus.store_id IS NOT NULL`, marking).Scan(&row)
	if result.Error != nil {
		s.log.Errorf("could not get store of marking_unit_sale(%s): %v", marking, result.Error)
		return domain.InternalServerError
	}
	if result.RowsAffected == 0 || row.StoreId == storeId {
		return nil
	}

	return markingSoldInOtherStoreError(row.SoldQuantity, row.StockQuantity, row.StoreName)
}

// checkMarkingCanCover: cart_item'ga yangi markirovka qo'shishdan oldin tekshiradi.
//   - markirovka boshqa aptekada sotilgan — o'sha apteka, sotilgan va qolgan donalar bilan;
//   - bloklangan (qoldig'i ham, imkoniyati ham 0) — markirovka to'liq sotilgan;
//   - qoldiq + imkoniyat cart_item'ning hali markirovka bilan qoplanmagan
//     donalaridan kam — yetmaydi.
//
// To'liq pachka yetmasa xato berilmaydi: kassir keyingi pachka markirovkasini skanerlaydi.
func (s *Services) checkMarkingCanCover(ctx context.Context, tx *gorm.DB, cartItem *domain.CartItem, marking, storeId string) error {
	if marking == "" {
		return nil
	}

	if err := s.checkMarkingStore(ctx, tx, marking, storeId); err != nil {
		return err
	}

	var product struct {
		Name        string
		UnitPerPack int
	}
	err := tx.WithContext(ctx).
		Raw(`SELECT p.name, p.unit_per_pack FROM store_products sp JOIN products p ON p.id = sp.product_id WHERE sp.id = ?`, cartItem.StoreProductId).
		Scan(&product).Error
	if err != nil {
		s.log.Errorf("could not get unit_per_pack of store_product(%s): %v", cartItem.StoreProductId, err)
		return domain.InternalServerError
	}
	unitPerPack := max(product.UnitPerPack, 1)

	newEpos, err := s.isNewEposStore(ctx, tx, storeId)
	if err != nil {
		return err
	}

	available, err := s.getMarkingAvailableUnits(ctx, tx, append([]string{marking}, cartItem.Markings...), unitPerPack, newEpos)
	if err != nil {
		return err
	}

	if available[marking] <= 0 {
		return domain.MarkingAlreadySoldError
	}

	needed := cartItem.UnitQuantity
	for _, m := range cartItem.Markings {
		needed -= available[m]
	}
	if needed > available[marking] && available[marking] < unitPerPack {
		return markingNotEnoughError(domain.MarkingNotEnoughError.Code, available[marking], product.Name)
	}

	return nil
}

// validateSaleMarkingStock: FinalSale'da (fiskallashdan oldin) savdodagi markirovkalar
// donalarni qoplay olishini tekshiradi — ApplyMarkingUnitSale bilan bir xil taqsimlash.
// Bir markirovka savdoning bir nechta cart_item'ida bo'lsa ham qoldig'i umumiy hisoblanadi.
// Xato faqat qoplanmay qolgan cart_item'da bir pachkadan kam qolgan markirovka bo'lsa beriladi,
// aks holda markirovkasi to'liq skanerlanmagan oddiy savdolar to'xtab qolardi.
func (s *Services) validateSaleMarkingStock(ctx context.Context, tx *gorm.DB, saleId string) error {
	items, err := s.getMarkingCartItems(ctx, tx, saleId)
	if err != nil || len(items) == 0 {
		return err
	}

	// savdoning hamma cart_item'lari bitta do'konda
	newEpos, err := s.isNewEposStore(ctx, tx, items[0].StoreId)
	if err != nil {
		return err
	}
	// NEW_EPOS: savdo to'xtatilmaydi — sotilgan/yetmagan markirovkani frontend EPOS'ga almashtirib
	// yuboradi (epos_body). Qoplanmagan donalar ApplyMarkingUnitSale da faqat logga yoziladi.
	if newEpos {
		return nil
	}

	available := map[string]int{}
	for _, item := range items {
		unitPerPack := max(item.UnitPerPack, 1)

		var unknown []string
		for _, m := range item.Markings {
			if _, ok := available[m]; !ok {
				unknown = append(unknown, m)
			}
		}
		fetched, err := s.getMarkingAvailableUnits(ctx, tx, unknown, unitPerPack, newEpos)
		if err != nil {
			return err
		}
		for m, v := range fetched {
			available[m] = v
		}

		remaining := item.UnitQuantity
		partial := ""
		for _, m := range item.Markings {
			// /sale/final da 400: frontend xatoni ko'rsatib, to'lovga o'tmasdan to'xtaydi.
			// Xabar: "marking.already.sold:<mahsulot nomi>" — qaysi dorida muammo ekani ko'rinsin.
			if available[m] <= 0 {
				return domain.NewError(
					http.StatusBadRequest,
					fmt.Sprintf("%s:%s", domain.MarkingAlreadySoldError.Message, item.ProductName),
				)
			}
			if available[m] < unitPerPack && partial == "" {
				partial = m
			}
			take := min(available[m], remaining)
			available[m] -= take
			remaining -= take
		}

		if remaining > 0 && partial != "" {
			return markingNotEnoughError(http.StatusBadRequest, item.UnitQuantity-remaining, item.ProductName)
		}
	}

	return nil
}

func (s *Services) getMarkingCartItems(ctx context.Context, tx *gorm.DB, saleId string) ([]markingCartItem, error) {
	var items []markingCartItem
	err := tx.WithContext(ctx).
		Table("cart_items ci").
		Select("ci.id", "p.id AS product_id", "sp.store_id", "sp.id AS store_product_id", "p.name AS product_name", "p.unit_per_pack", "ci.unit_quantity", "ci.markings").
		Joins("JOIN store_products sp ON sp.id = ci.store_product_id").
		Joins("JOIN products p ON sp.product_id = p.id").
		Where("ci.sale_id = ? AND COALESCE(cardinality(ci.markings), 0) > 0", saleId).
		Find(&items).Error
	if err != nil {
		s.log.Errorf("could not get marking cart_items of sale(%s): %v", saleId, err)
		return nil, domain.InternalServerError
	}

	return items, nil
}

// lockMarkingUnitSale: markirovka qatorini FOR UPDATE bilan oladi (parallel savdolar uchun).
func (s *Services) lockMarkingUnitSale(ctx context.Context, tx *gorm.DB, marking string) (*markingUnitSale, bool, error) {
	var res markingUnitSale
	result := tx.WithContext(ctx).
		Raw(`SELECT id, unit_per_pack, sold_quantity, stock_quantity, extra_quantity FROM marking_unit_sales WHERE marking = ? FOR UPDATE`, marking).
		Scan(&res)
	if result.Error != nil {
		s.log.Errorf("could not lock marking_unit_sale(%s): %v", marking, result.Error)
		return nil, false, domain.InternalServerError
	}

	return &res, result.RowsAffected > 0, nil
}

// markingMove: bitta markirovkaga tushgan donalar (marking_unit_sale_moves qatori).
type markingMove struct {
	MarkingUnitSaleId string
	SaleId            string
	OriginSaleId      string
	CartItemId        string
	Kind              string
	FromStock         int
	FromExtra         int
	OverUnits         int
}

func (m *markingMove) units() int {
	return m.FromStock + m.FromExtra + m.OverUnits
}

func (s *Services) saveMarkingMove(ctx context.Context, tx *gorm.DB, m *markingMove) error {
	err := tx.WithContext(ctx).Exec(`
	INSERT INTO marking_unit_sale_moves
		(marking_unit_sale_id, sale_id, origin_sale_id, cart_item_id, kind, units, from_stock, from_extra, over_units)
	VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		m.MarkingUnitSaleId, m.SaleId, m.OriginSaleId, m.CartItemId, m.Kind,
		m.units(), m.FromStock, m.FromExtra, m.OverUnits).Error
	if err != nil {
		s.log.Errorf("could not save marking move of marking_unit_sale(%s): %v", m.MarkingUnitSaleId, err)
		return domain.InternalServerError
	}

	return nil
}

// sellMarkingUnits: sotuvni yozadi — fromStock dona qoldiqdan, fromExtra dona imkoniyatdan,
// over dona qoplanmagan (qoldiq o'zgarmaydi). Hammasi sold_quantity ga qo'shiladi.
func (s *Services) sellMarkingUnits(ctx context.Context, tx *gorm.DB, id string, fromStock, fromExtra, over int) error {
	err := tx.WithContext(ctx).Exec(`
	UPDATE marking_unit_sales
	SET
		sold_quantity  = sold_quantity + ?,
		stock_quantity = stock_quantity - ?,
		extra_quantity = extra_quantity - ?,
		updated_at     = NOW()
	WHERE id = ?`, fromStock+fromExtra+over, fromStock, fromExtra, id).Error
	if err != nil {
		s.log.Errorf("could not sell marking_unit_sale(%s): %v", id, err)
		return domain.InternalServerError
	}

	return nil
}

// returnMarkingUnits: vozvrat — sold_quantity kamayadi, donalar qoldiqqa qaytadi.
// Qoldiq + imkoniyat bir pachkadan oshmaydi (imkoniyatdan sotilgan dona qaytsa ham), qoldiq esa
// vozvratda hech qachon kamaymaydi.
func (s *Services) returnMarkingUnits(ctx context.Context, tx *gorm.DB, id string, units int) error {
	err := tx.WithContext(ctx).Exec(`
	UPDATE marking_unit_sales
	SET
		sold_quantity  = sold_quantity - ?,
		stock_quantity = GREATEST(stock_quantity, LEAST(stock_quantity + ?, unit_per_pack - extra_quantity)),
		updated_at     = NOW()
	WHERE id = ?`, units, units, id).Error
	if err != nil {
		s.log.Errorf("could not return marking_unit_sale(%s): %v", id, err)
		return domain.InternalServerError
	}

	return nil
}

// returnMarkingUnitsOld: eski logika (NEW_EPOS bo'lmagan do'kon) — donalar qoldiqqa qaytadi,
// qoldiq bir pachkadan oshmaydi. Qoldiq + imkoniyat ham bir pachkadan oshmasligi uchun
// imkoniyat kerak bo'lsa kamaytiriladi (do'kon keyin NEW_EPOS ga o'tsa ham hisob to'g'ri qoladi).
func (s *Services) returnMarkingUnitsOld(ctx context.Context, tx *gorm.DB, id string, units int) error {
	err := tx.WithContext(ctx).Exec(`
	UPDATE marking_unit_sales
	SET
		sold_quantity  = sold_quantity - ?,
		stock_quantity = LEAST(stock_quantity + ?, unit_per_pack),
		extra_quantity = LEAST(extra_quantity, unit_per_pack - LEAST(stock_quantity + ?, unit_per_pack)),
		updated_at     = NOW()
	WHERE id = ?`, units, units, units, id).Error
	if err != nil {
		s.log.Errorf("could not return marking_unit_sale(%s): %v", id, err)
		return domain.InternalServerError
	}

	return nil
}

// prepareMarkingUnitSale: markirovka qatorini (yo'q bo'lsa) yaratadi va FOR UPDATE bilan oladi.
func (s *Services) prepareMarkingUnitSale(ctx context.Context, tx *gorm.DB, item *markingCartItem, marking string, unitPerPack int, newEpos bool) (*markingUnitSale, error) {
	// store_id/store_product_id — markirovka birinchi sotilgan do'kon; migratsiyagacha
	// yaratilgan qatorlarda ular bo'sh, shuning uchun keyingi savdoda to'ldiriladi.
	// Ikkalasi faqat birga yoziladi: store_product o'chirilib store_product_id NULL
	// bo'lib qolsa ham, boshqa do'konning store_product_id si yozilib ketmaydi.
	var inserted bool
	err := tx.WithContext(ctx).Raw(`
	INSERT INTO marking_unit_sales (marking, product_id, store_id, store_product_id, unit_per_pack, sold_quantity, stock_quantity)
	VALUES (?, ?, ?, ?, ?, 0, ?)
	ON CONFLICT (marking) DO UPDATE SET
		store_id         = EXCLUDED.store_id,
		store_product_id = EXCLUDED.store_product_id
	WHERE marking_unit_sales.store_id IS NULL
	RETURNING (xmax = 0) AS inserted`,
		marking, item.ProductId, item.StoreId, item.StoreProductId, unitPerPack, unitPerPack).Scan(&inserted).Error
	if err != nil {
		s.log.Errorf("could not insert marking_unit_sale(%s): %v", marking, err)
		return nil, domain.InternalServerError
	}

	row, _, err := s.lockMarkingUnitSale(ctx, tx, marking)
	if err != nil {
		return nil, err
	}

	// jadval paydo bo'lishidan oldin sotilgan donalanmaydigan pachka: u sotilgan deb yoziladi va
	// ochilgan pachka uchun 1 dona imkoniyat beriladi — bu savdo shu imkoniyatdan oladi.
	// Eski logikada bunday markirovka skanerda rad etiladi, shuning uchun faqat NEW_EPOS.
	if newEpos && inserted && unitPerPack == 1 {
		saleNumber, err := s.getMarkingSoldSaleNumber(ctx, tx, marking)
		if err != nil {
			return nil, err
		}
		if saleNumber != 0 {
			err = tx.WithContext(ctx).Exec(`
			UPDATE marking_unit_sales
			SET sold_quantity = 1, stock_quantity = 0, extra_quantity = 1, updated_at = NOW()
			WHERE id = ?`, row.Id).Error
			if err != nil {
				s.log.Errorf("could not mark pre-table sale of marking_unit_sale(%s): %v", marking, err)
				return nil, domain.InternalServerError
			}
			row.SoldQuantity, row.StockQuantity, row.ExtraQuantity = 1, 0, 1
		}
	}

	return row, nil
}

// ApplyMarkingUnitSale: savdo yakunlanganda (stage 9) cart_item.unit_quantity markirovkalar
// bo'yicha ketma-ket taqsimlanadi: avval hamma markirovkalarning qoldig'idan (stock_quantity),
// yetmasa imkoniyatidan (extra_quantity, faqat NEW_EPOS do'konda) olinadi va sold_quantity ga qo'shiladi.
func (s *Services) ApplyMarkingUnitSale(ctx context.Context, tx *gorm.DB, saleId string) error {
	items, err := s.getMarkingCartItems(ctx, tx, saleId)
	if err != nil || len(items) == 0 {
		return err
	}

	// savdoning hamma cart_item'lari bitta do'konda
	newEpos, err := s.isNewEposStore(ctx, tx, items[0].StoreId)
	if err != nil {
		return err
	}

	for i := range items {
		item := &items[i]
		unitPerPack := max(item.UnitPerPack, 1)
		remaining := item.UnitQuantity

		// qulflangan qatorlar: imkoniyatdan olishda qayta o'qilmaydi
		rows := make([]*markingUnitSale, 0, len(item.Markings))
		moves := make([]markingMove, 0, len(item.Markings))
		seen := make(map[string]bool, len(item.Markings))

		for _, marking := range item.Markings {
			if remaining <= 0 {
				break
			}
			if seen[marking] {
				continue
			}
			seen[marking] = true

			row, err := s.prepareMarkingUnitSale(ctx, tx, item, marking, unitPerPack, newEpos)
			if err != nil {
				return err
			}
			rows = append(rows, row)
			moves = append(moves, markingMove{MarkingUnitSaleId: row.Id})

			take := min(row.StockQuantity, remaining)
			if take <= 0 {
				continue
			}
			row.StockQuantity -= take
			moves[len(moves)-1].FromStock = take
			remaining -= take
		}

		for i, row := range rows {
			if remaining <= 0 || !newEpos {
				break
			}
			take := min(row.ExtraQuantity, remaining)
			if take <= 0 {
				continue
			}
			row.ExtraQuantity -= take
			moves[i].FromExtra = take
			remaining -= take
		}

		// chek allaqachon fiskallashgan, savdo to'xtatilmaydi: qoplanmagan donalar oxirgi markirovkaning
		// sold_quantity siga qo'shiladi (qoldiq o'zgarmaydi), aks holda ular hisobdan yo'qolardi
		if remaining > 0 && len(moves) > 0 {
			s.log.Warnf("markings of cart_item(%s) do not cover sold units: %d recorded as over-sold", item.Id, remaining)
			moves[len(moves)-1].OverUnits = remaining
		}

		for _, m := range moves {
			if m.units() == 0 {
				continue
			}
			if err = s.sellMarkingUnits(ctx, tx, m.MarkingUnitSaleId, m.FromStock, m.FromExtra, m.OverUnits); err != nil {
				return err
			}
			m.SaleId, m.OriginSaleId, m.CartItemId, m.Kind = saleId, saleId, item.Id, constants.SaleTypeSale
			if err = s.saveMarkingMove(ctx, tx, &m); err != nil {
				return err
			}
		}
	}

	return nil
}

// ReverseMarkingUnitSale: vozvrat yakunlanganda (stage 11) qaytarilgan dona markirovkalar
// bo'yicha sold_quantity dan ayriladi va stock_quantity ga qo'shiladi
// (NEW_EPOS do'konda returnMarkingUnits, boshqalarida returnMarkingUnitsOld).
func (s *Services) ReverseMarkingUnitSale(ctx context.Context, tx *gorm.DB, saleId string) error {
	items, err := s.getMarkingCartItems(ctx, tx, saleId)
	if err != nil || len(items) == 0 {
		return err
	}

	// savdoning hamma cart_item'lari bitta do'konda
	newEpos, err := s.isNewEposStore(ctx, tx, items[0].StoreId)
	if err != nil {
		return err
	}
	returnUnits := s.returnMarkingUnitsOld
	if newEpos {
		returnUnits = s.returnMarkingUnits
	}

	originSaleId, err := s.getMarkingOriginSaleId(ctx, tx, saleId)
	if err != nil {
		return err
	}
	// asl savdoda har bir markirovkadan hali qaytarilmagan donalar; asl savdo yangi kodgacha
	// yakunlangan bo'lsa (yozuvi yo'q) — eski taqsimlash
	left, err := s.getMarkingReturnableUnits(ctx, tx, originSaleId)
	if err != nil {
		return err
	}

	for _, item := range items {
		remaining := item.UnitQuantity
		seen := make(map[string]bool, len(item.Markings))

		for _, marking := range item.Markings {
			if remaining <= 0 {
				break
			}
			if seen[marking] {
				continue
			}
			seen[marking] = true

			row, found, err := s.lockMarkingUnitSale(ctx, tx, marking)
			if err != nil {
				return err
			}
			if !found {
				continue
			}

			move := markingMove{
				MarkingUnitSaleId: row.Id, SaleId: saleId, OriginSaleId: originSaleId,
				CartItemId: item.Id, Kind: constants.SaleTypeReturn,
			}
			if left == nil {
				move.FromStock = min(row.SoldQuantity, row.UnitPerPack, remaining)
			} else {
				l := left[row.Id]
				// avval qoplanmagan donalar: ular qoldiqdan olinmagan, qoldiqqa qaytmaydi
				move.OverUnits = min(l.Over, remaining)
				move.FromStock = min(l.Stock, remaining-move.OverUnits)
				l.Over -= move.OverUnits
				l.Stock -= move.FromStock
				left[row.Id] = l
			}
			if move.units() <= 0 {
				continue
			}

			if move.OverUnits > 0 {
				if err = s.unsellOverMarkingUnits(ctx, tx, row.Id, move.OverUnits); err != nil {
					return err
				}
			}
			if move.FromStock > 0 {
				if err = returnUnits(ctx, tx, row.Id, move.FromStock); err != nil {
					return err
				}
			}
			if err = s.saveMarkingMove(ctx, tx, &move); err != nil {
				return err
			}
			remaining -= move.units()
		}
	}

	return nil
}

// getMarkingOriginSaleId: vozvrat (RETURN) uchun asl savdo — parent_id, aks holda (onlayn
// savdoni bekor qilish) savdoning o'zi.
func (s *Services) getMarkingOriginSaleId(ctx context.Context, tx *gorm.DB, saleId string) (string, error) {
	var originId string
	err := tx.WithContext(ctx).Raw(`
	SELECT CASE WHEN sale_type = ? AND parent_id IS NOT NULL THEN parent_id ELSE id END::text
	FROM sales WHERE id = ?`, constants.SaleTypeReturn, saleId).Scan(&originId).Error
	if err != nil {
		s.log.Errorf("could not get origin sale of sale(%s): %v", saleId, err)
		return "", domain.InternalServerError
	}
	if originId == "" {
		originId = saleId
	}

	return originId, nil
}

type markingReturnable struct {
	Stock int // qoldiq/imkoniyatdan sotilgan, hali qaytarilmagan
	Over  int // qoplanmagan, hali qaytarilmagan
}

// getMarkingReturnableUnits: asl savdo yozuvlari bo'yicha har bir markirovkadan qaytarish mumkin
// bo'lgan donalar (SALE - avvalgi RETURN). Savdoning yozuvi bo'lmasa nil.
func (s *Services) getMarkingReturnableUnits(ctx context.Context, tx *gorm.DB, originSaleId string) (map[string]markingReturnable, error) {
	var rows []struct {
		MarkingUnitSaleId string
		Kind              string
		Stock             int
		Over              int
	}
	err := tx.WithContext(ctx).Raw(`
	SELECT marking_unit_sale_id, kind,
		SUM(from_stock + from_extra) AS stock, SUM(over_units) AS over
	FROM marking_unit_sale_moves
	WHERE origin_sale_id = ?
	GROUP BY marking_unit_sale_id, kind`, originSaleId).Scan(&rows).Error
	if err != nil {
		s.log.Errorf("could not get marking moves of sale(%s): %v", originSaleId, err)
		return nil, domain.InternalServerError
	}

	var res map[string]markingReturnable
	for _, r := range rows {
		if r.Kind != constants.SaleTypeSale {
			continue
		}
		if res == nil {
			res = make(map[string]markingReturnable, len(rows))
		}
		res[r.MarkingUnitSaleId] = markingReturnable{Stock: r.Stock, Over: r.Over}
	}
	if res == nil {
		return nil, nil
	}
	for _, r := range rows {
		if r.Kind != constants.SaleTypeReturn {
			continue
		}
		l := res[r.MarkingUnitSaleId]
		l.Stock = max(l.Stock-r.Stock, 0)
		l.Over = max(l.Over-r.Over, 0)
		res[r.MarkingUnitSaleId] = l
	}

	return res, nil
}

// unsellOverMarkingUnits: qoplanmagan (qoldiqdan olinmagan) donalar qaytdi — faqat sold_quantity kamayadi.
func (s *Services) unsellOverMarkingUnits(ctx context.Context, tx *gorm.DB, id string, units int) error {
	err := tx.WithContext(ctx).Exec(`
	UPDATE marking_unit_sales
	SET sold_quantity = GREATEST(sold_quantity - ?, 0), updated_at = NOW()
	WHERE id = ?`, units, id).Error
	if err != nil {
		s.log.Errorf("could not return over-sold units of marking_unit_sale(%s): %v", id, err)
		return domain.InternalServerError
	}

	return nil
}

// GetMarkingUnitSales: markirovkalar bo'yicha sotilgan/qolgan donalar ro'yxati.
// marking parametri markirovka yoki mahsulot nomi bo'yicha qidiradi.
func (s *Services) GetMarkingUnitSales(
	ctx context.Context, params *domain.MarkingUnitSaleQueryParams,
) ([]domain.MarkingUnitSale, int64, error) {
	newQuery := func() *gorm.DB {
		q := s.db.WithContext(ctx).
			Table("marking_unit_sales mus").
			Joins("LEFT JOIN products p ON p.id = mus.product_id")
		if params.Marking != "" {
			search := fmt.Sprintf("%%%s%%", params.Marking)
			q = q.Where("mus.marking ILIKE ? OR p.name ILIKE ?", search, search)
		}
		return q
	}

	var totalCount int64
	if err := newQuery().Count(&totalCount).Error; err != nil {
		s.log.Errorf("could not count marking_unit_sales: %v", err)
		return nil, 0, domain.InternalServerError
	}

	var res []domain.MarkingUnitSale
	err := newQuery().
		Joins("LEFT JOIN stores st ON st.id = mus.store_id").
		Select("mus.*", "p.name AS product_name", "st.name AS store_name").
		Order("mus.updated_at DESC").
		Limit(params.Limit).
		Offset(params.Offset).
		Find(&res).Error
	if err != nil {
		s.log.Errorf("could not get marking_unit_sales: %v", err)
		return nil, 0, domain.InternalServerError
	}

	return res, totalCount, nil
}

// GetMarkingInfo: markirovka bo'yicha dori, sotilgan/qolgan dona va savdolar tarixi.
// Ikkala so'rov ham indeks bo'yicha ishlaydi: marking (UNIQUE) va cart_items.markings (GIN).
func (s *Services) GetMarkingInfo(ctx context.Context, marking string) (*domain.MarkingInfo, error) {
	var res domain.MarkingInfo

	// Faqat birinchi 31 belgi (identifikatsiya kodi) bo'yicha qidiriladi, kripto-dum olib tashlanadi:
	// 0104780011674433217QiVOkBb8GLL291Zuz0... -> 0104780011674433217QiVOkBb8GLL2.
	// left(marking, 31) bo'yicha indeks bor (000280).
	marking = strings.TrimLeft(strings.TrimSpace(marking), "\x1d")
	code := markingCode(marking)

	result := s.db.WithContext(ctx).Raw(`
	SELECT mus.*, p.name AS product_name, st.name AS store_name
	FROM marking_unit_sales mus
	JOIN products p ON p.id = mus.product_id
	LEFT JOIN stores st ON st.id = mus.store_id
	WHERE left(mus.marking, 31) = ?
	ORDER BY (mus.marking = ?) DESC, mus.updated_at DESC
	LIMIT 1`, code, marking).Scan(&res.MarkingUnitSale)
	if result.Error != nil {
		s.log.Errorf("could not get marking info(%s): %v", marking, result.Error)
		return nil, domain.InternalServerError
	}
	if result.RowsAffected == 0 {
		return nil, domain.NotFoundError
	}

	// Shu 31 belgili kodga ega barcha qatorlar: dumi o'zgartirilgan markirovka (masalan "/" -> ".")
	// alohida qator bo'lib yoziladi. Har bir sotilgan markirovkaga qator ochiladi, shuning uchun
	// cart_items ni shu variantlar bo'yicha GIN indeks bilan (&&) qidirish yetarli.
	var variants []struct {
		Id        string
		Marking   string
		CreatedAt time.Time
	}
	err := s.db.WithContext(ctx).Raw(`
	SELECT id, marking, created_at FROM marking_unit_sales WHERE left(marking, 31) = ? ORDER BY created_at`, code).
		Scan(&variants).Error
	if err != nil {
		s.log.Errorf("could not get marking variants(%s): %v", code, err)
		return nil, domain.InternalServerError
	}
	variantIds := make([]string, 0, len(variants))
	res.MarkingVariants = make([]string, 0, len(variants))
	searchMarkings := []string{code, marking}
	countedFromAt := res.CreatedAt.UTC()
	for _, v := range variants {
		variantIds = append(variantIds, v.Id)
		res.MarkingVariants = append(res.MarkingVariants, v.Marking)
		searchMarkings = append(searchMarkings, v.Marking)
		if v.CreatedAt.UTC().Before(countedFromAt) {
			countedFromAt = v.CreatedAt.UTC()
		}
	}

	// Qator markirovkaning birinchi hisobga olingan savdosida yaratiladi, undan oldingi savdolar
	// sold_quantity ga kirmagan. completed_at — UTC; 1 daqiqa — app va DB soatlari farqi uchun.
	// Vozvratlar (stage 11, sale_type RETURN) ham olinadi: ReverseMarkingUnitSale ularni
	// sold_quantity dan ayiradi, aks holda tarix sold_quantity dan ko'p ko'rinardi.
	countedFrom := countedFromAt.Add(-time.Minute)

	res.Sales = []domain.MarkingInfoSale{}
	err = s.db.WithContext(ctx).Raw(`
	SELECT
		s.id AS sale_id,
		ci.id AS cart_item_id,
		s.sale_number,
		s.sale_type,
		COALESCE(s.online_status = ?, false) AS is_canceled,
		ci.unit_quantity,
		cardinality(ci.markings) AS marking_count,
		ci.markings,
		s.store_id,
		st.name AS store_name,
		s.employee_id,
		e.full_name AS employee_name,
		s.completed_at
	FROM cart_items ci
	JOIN sales s ON s.id = ci.sale_id
	LEFT JOIN stores st ON st.id = s.store_id
	LEFT JOIN employees e ON e.id = s.employee_id
	WHERE ci.markings && ?::text[]
		AND s.stage IN (?, ?)
		AND s.completed_at >= ?
	ORDER BY s.completed_at DESC`,
		constants.SaleOnlineStageCanceled, pq.Array(searchMarkings),
		constants.SaleStageFinished, constants.SaleStageReturnedFinish, countedFrom).Scan(&res.Sales).Error
	if err != nil {
		s.log.Errorf("could not get sales of marking(%s): %v", marking, err)
		return nil, domain.InternalServerError
	}

	// yangi savdolarda aniq donalar marking_unit_sale_moves dan; yozuvi yo'q (eski) savdolarda taxminiy taqsimlash
	var moves []struct {
		CartItemId string
		Kind       string
		Units      int
	}
	err = s.db.WithContext(ctx).Raw(`
	SELECT cart_item_id, kind, SUM(units) AS units
	FROM marking_unit_sale_moves
	WHERE marking_unit_sale_id IN ?
	GROUP BY cart_item_id, kind`, variantIds).Scan(&moves).Error
	if err != nil {
		s.log.Errorf("could not get marking moves of marking(%s): %v", marking, err)
		return nil, domain.InternalServerError
	}
	moved := make(map[string]int, len(moves))
	for _, m := range moves {
		moved[m.CartItemId+"/"+m.Kind] = m.Units
	}

	// yozuvi bor savdo qatori: bu markirovkaga dona tushmagan bo'lsa ham 0 (taxminiy emas)
	cartItemIds := make([]string, 0, len(res.Sales))
	for _, sale := range res.Sales {
		cartItemIds = append(cartItemIds, sale.CartItemId)
	}
	recorded := map[string]bool{}
	if len(cartItemIds) > 0 {
		var keys []struct {
			CartItemId string
			Kind       string
		}
		err = s.db.WithContext(ctx).Raw(`
		SELECT DISTINCT cart_item_id, kind FROM marking_unit_sale_moves WHERE cart_item_id IN ?`, cartItemIds).
			Scan(&keys).Error
		if err != nil {
			s.log.Errorf("could not get marking moves of cart_items: %v", err)
			return nil, domain.InternalServerError
		}
		for _, k := range keys {
			recorded[k.CartItemId+"/"+k.Kind] = true
		}
	}

	unitPerPack := max(res.UnitPerPack, 1)
	for i := range res.Sales {
		sale := &res.Sales[i]
		kind := constants.SaleTypeSale
		if sale.SaleType == constants.SaleTypeReturn {
			kind = constants.SaleTypeReturn
		}
		if key := sale.CartItemId + "/" + kind; recorded[key] {
			sale.UnitQuantity = moved[key]
			continue
		}
		sale.UnitQuantity = markingShareOfUnits(sale.Markings, code, sale.UnitQuantity, unitPerPack)
	}

	return &res, nil
}

// markingWithdrawalWindow: withdrawal_date va chek vaqti orasidagi ruxsat etilgan farq
const markingWithdrawalWindow = 2 * time.Minute

// check_url dagi soliq vaqti: ...&c=20261212160218 (Toshkent vaqti). Parametr sifatida beriladi —
// gorm so'rov matnidagi "?" ni placeholder deb o'qiydi.
const checkUrlTimePattern = `[?&]c=([0-9]{14})`

// FillMarkingWithdrawalSales: markirovka Asl Belgisi da chiqarilgan (WITHDRAWN) bo'lsa, withdrawal_date ga
// chek vaqti ±2 daqiqada to'g'ri kelgan savdolarni topadi. sales dagi savdolardan biri mos kelsa —
// withdrawal_matched=true va withdrawal_sales bo'sh; aks holda mos kelgan boshqa savdolar (stage 4-9,
// sale_type SALE) withdrawal_sales ga yoziladi. res.Xtrace oldin to'ldirilgan bo'lishi kerak.
func (s *Services) FillMarkingWithdrawalSales(ctx context.Context, res *domain.MarkingInfo) error {
	res.WithdrawalSales = []domain.MarkingWithdrawalSale{}
	if res.Xtrace == nil || res.Xtrace.Status != "WITHDRAWN" || res.Xtrace.WithdrawalDate == "" {
		return nil
	}
	withdrawnAt, err := time.Parse(time.RFC3339, res.Xtrace.WithdrawalDate)
	if err != nil {
		s.log.Warnf("could not parse xtrace withdrawal_date(%s): %v", res.Xtrace.WithdrawalDate, err)
		return nil
	}
	// sales jadvalidagi vaqtlar — UTC (zonasiz), shuning uchun parametr ham UTC matn sifatida
	withdrawnAtUTC := withdrawnAt.UTC().Format(time.DateTime)
	from := withdrawnAt.UTC().Add(-markingWithdrawalWindow).Format(time.DateTime)
	to := withdrawnAt.UTC().Add(markingWithdrawalWindow).Format(time.DateTime)

	var rows []domain.MarkingWithdrawalSale
	err = s.db.WithContext(ctx).Raw(`
	WITH c AS (
		SELECT
			s.id AS sale_id,
			ci.id AS cart_item_id,
			s.sale_number,
			s.sale_type,
			s.stage,
			s.payment_type,
			-- 0 dan katta to'lov summalari (bitta chekda bir nechta bo'lishi mumkin)
			COALESCE((
				SELECT jsonb_agg(jsonb_build_object('type', pt.type, 'amount', pt.amount) ORDER BY pt.ord)
				FROM (VALUES
					(1, 'cash', s.cash), (2, 'click', s.click), (3, 'humo', s.humo), (4, 'uzcard', s.uzcard),
					(5, 'payme', s.payme), (6, 'alif', s.alif), (7, 'uzum', s.uzum), (8, 'uzum_tez_kor', s.uzum_tez_kor),
					(9, 'noor', s.noor), (10, 'unified_qr', s.unified_qr), (11, 'loyalty_card', s.loyalty_card)
				) AS pt(ord, type, amount)
				WHERE pt.amount > 0
			), '[]'::jsonb) AS payment_types,
			COALESCE(s.online_status = ?, false) AS is_canceled,
			ci.unit_quantity,
			cardinality(ci.markings) AS marking_count,
			ci.markings,
			s.store_id,
			st.name AS store_name,
			s.employee_id,
			e.full_name AS employee_name,
			s.completed_at,
			COALESCE(
				to_timestamp(substring(s.check_url from ?), 'YYYYMMDDHH24MISS')::timestamp - interval '5 hours',
				s.completed_at,
				s.updated_at
			) AS check_time
		FROM cart_items ci
		JOIN sales s ON s.id = ci.sale_id
		LEFT JOIN stores st ON st.id = s.store_id
		LEFT JOIN employees e ON e.id = s.employee_id
		WHERE ci.markings && ?::text[]
			AND s.stage BETWEEN ? AND ?
			AND s.sale_type = ?
	)
	SELECT c.*, round(extract(epoch FROM c.check_time - ?::timestamp))::bigint AS diff_seconds
	FROM c
	WHERE c.check_time BETWEEN ?::timestamp AND ?::timestamp
	ORDER BY abs(extract(epoch FROM c.check_time - ?::timestamp)), c.sale_number`,
		constants.SaleOnlineStageCanceled, checkUrlTimePattern, pq.Array(append([]string{markingCode(res.Marking)}, res.MarkingVariants...)),
		constants.SaleStageOfdWaiting, constants.SaleStageFinished, constants.SaleTypeSale,
		withdrawnAtUTC, from, to, withdrawnAtUTC).Scan(&rows).Error
	if err != nil {
		s.log.Errorf("could not get withdrawal sales of marking(%s): %v", res.Marking, err)
		return domain.InternalServerError
	}

	// biror savdo (sales dagi yoki boshqa) mos kelsa — true
	matched := len(rows) > 0
	res.WithdrawalMatched = &matched

	known := make(map[string]bool, len(res.Sales))
	for _, sale := range res.Sales {
		known[sale.SaleId] = true
	}
	for _, row := range rows {
		if known[row.SaleId] {
			return nil // sales dagi savdo bilan chiqqan — muammo yo'q
		}
	}

	unitPerPack := max(res.UnitPerPack, 1)
	for i := range rows {
		rows[i].UnitQuantity = markingShareOfUnits(rows[i].Markings, markingCode(res.Marking), rows[i].UnitQuantity, unitPerPack)
	}
	if len(rows) > 0 {
		res.WithdrawalSales = rows
	}
	return nil
}

// markingCode: markirovkaning birinchi 31 belgisi (identifikatsiya kodi, kripto-dumsiz).
// SQL dagi left(marking, 31) bilan bir xil.
func markingCode(marking string) string {
	if len(marking) > xtracePharmaCodeLength {
		return marking[:xtracePharmaCodeLength]
	}
	return marking
}

// markingShareOfUnits: savdo qatoridagi donalardan markirovkaga (31 belgili code bo'yicha) tushgani.
// Donalar markings tartibida pachkalab taqsimlanadi (unit_per_pack=5, 13 dona -> 5, 5, 3); takrorlangan
// markirovka ApplyMarkingUnitSale dagidek bir marta hisoblanadi.
func markingShareOfUnits(markings []string, code string, unitQuantity, unitPerPack int) int {
	seen := make(map[string]bool, len(markings))
	for _, m := range markings {
		if seen[m] {
			continue
		}
		if markingCode(m) == code {
			return min(max(unitQuantity, 0), unitPerPack)
		}
		seen[m] = true
		unitQuantity -= unitPerPack
	}

	return 0
}
