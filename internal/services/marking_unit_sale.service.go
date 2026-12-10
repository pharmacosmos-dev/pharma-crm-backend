package services

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/pharma-crm-backend/domain"
	"github.com/pharma-crm-backend/domain/constants"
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
		CASE WHEN st.ofd_type = ? THEN COALESCE(mus.extra_quantity, 0) ELSE 0 END AS extra_quantity
	FROM cart_items ci
	JOIN sales s ON s.id = ci.sale_id
	LEFT JOIN stores st ON st.id = s.store_id
	JOIN store_products sp ON sp.id = ci.store_product_id
	JOIN products p ON p.id = sp.product_id
	LEFT JOIN marking_unit_sales mus ON mus.marking = ?
	WHERE ci.id = ?`, constants.OfdTypeNewEpos, constants.OfdTypeNewEpos, marking, cartItemId).Scan(&res)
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

// sellMarkingUnits: sotuvni yozadi — fromStock dona qoldiqdan, fromExtra dona imkoniyatdan.
// Ikkalasi ham sold_quantity ga qo'shiladi.
func (s *Services) sellMarkingUnits(ctx context.Context, tx *gorm.DB, id string, fromStock, fromExtra int) error {
	err := tx.WithContext(ctx).Exec(`
	UPDATE marking_unit_sales
	SET
		sold_quantity  = sold_quantity + ?,
		stock_quantity = stock_quantity - ?,
		extra_quantity = extra_quantity - ?,
		updated_at     = NOW()
	WHERE id = ?`, fromStock+fromExtra, fromStock, fromExtra, id).Error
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

			take := min(row.StockQuantity, remaining)
			if take <= 0 {
				continue
			}
			if err = s.sellMarkingUnits(ctx, tx, row.Id, take, 0); err != nil {
				return err
			}
			row.StockQuantity -= take
			remaining -= take
		}

		for _, row := range rows {
			if remaining <= 0 || !newEpos {
				break
			}
			take := min(row.ExtraQuantity, remaining)
			if take <= 0 {
				continue
			}
			if err = s.sellMarkingUnits(ctx, tx, row.Id, 0, take); err != nil {
				return err
			}
			row.ExtraQuantity -= take
			remaining -= take
		}

		// chek allaqachon fiskallashgan, shuning uchun savdo to'xtatilmaydi — faqat log
		if remaining > 0 {
			s.log.Warnf("markings of cart_item(%s) do not cover sold units: %d left unassigned", item.Id, remaining)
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

	for _, item := range items {
		remaining := item.UnitQuantity

		for _, marking := range item.Markings {
			if remaining <= 0 {
				break
			}

			row, found, err := s.lockMarkingUnitSale(ctx, tx, marking)
			if err != nil {
				return err
			}
			if !found {
				continue
			}

			take := min(row.SoldQuantity, row.UnitPerPack, remaining)
			if take <= 0 {
				continue
			}
			if err = returnUnits(ctx, tx, row.Id, take); err != nil {
				return err
			}
			remaining -= take
		}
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
	result := s.db.WithContext(ctx).Raw(`
	SELECT mus.*, p.name AS product_name, st.name AS store_name
	FROM marking_unit_sales mus
	JOIN products p ON p.id = mus.product_id
	LEFT JOIN stores st ON st.id = mus.store_id
	WHERE mus.marking = ? OR left(mus.marking, 31) = ?
	ORDER BY (mus.marking = ?) DESC, mus.updated_at DESC
	LIMIT 1`, marking, xtraceIdentificationCode(marking), marking).Scan(&res.MarkingUnitSale)
	if result.Error != nil {
		s.log.Errorf("could not get marking info(%s): %v", marking, result.Error)
		return nil, domain.InternalServerError
	}
	if result.RowsAffected == 0 {
		return nil, domain.NotFoundError
	}

	// Qator markirovkaning birinchi hisobga olingan savdosida yaratiladi, undan oldingi savdolar
	// sold_quantity ga kirmagan. completed_at — UTC; 1 daqiqa — app va DB soatlari farqi uchun.
	// Vozvratlar (stage 11, sale_type RETURN) ham olinadi: ReverseMarkingUnitSale ularni
	// sold_quantity dan ayiradi, aks holda tarix sold_quantity dan ko'p ko'rinardi.
	countedFrom := res.CreatedAt.UTC().Add(-time.Minute)

	res.Sales = []domain.MarkingInfoSale{}
	err := s.db.WithContext(ctx).Raw(`
	SELECT
		s.id AS sale_id,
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
	WHERE ci.markings @> ARRAY[?]::text[]
		AND s.stage IN (?, ?)
		AND s.completed_at >= ?
	ORDER BY s.completed_at DESC`,
		constants.SaleOnlineStageCanceled, res.Marking,
		constants.SaleStageFinished, constants.SaleStageReturnedFinish, countedFrom).Scan(&res.Sales).Error
	if err != nil {
		s.log.Errorf("could not get sales of marking(%s): %v", marking, err)
		return nil, domain.InternalServerError
	}

	unitPerPack := max(res.UnitPerPack, 1)
	for i := range res.Sales {
		sale := &res.Sales[i]
		sale.UnitQuantity = markingShareOfUnits(sale.Markings, res.Marking, sale.UnitQuantity, unitPerPack)
	}

	return &res, nil
}

// markingShareOfUnits: savdo qatoridagi donalardan markirovkaga tushgani. Donalar markings
// tartibida pachkalab taqsimlanadi (unit_per_pack=5, 13 dona -> 5, 5, 3); takrorlangan
// markirovka ApplyMarkingUnitSale dagidek bir marta hisoblanadi.
func markingShareOfUnits(markings []string, marking string, unitQuantity, unitPerPack int) int {
	seen := make(map[string]bool, len(markings))
	for _, m := range markings {
		if seen[m] {
			continue
		}
		if m == marking {
			return min(max(unitQuantity, 0), unitPerPack)
		}
		seen[m] = true
		unitQuantity -= unitPerPack
	}

	return 0
}
