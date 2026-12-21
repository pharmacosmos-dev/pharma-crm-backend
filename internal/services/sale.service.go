package services

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/pharma-crm-backend/domain"
	"github.com/pharma-crm-backend/domain/constants"
	"github.com/pharma-crm-backend/pkg/utils"
	"github.com/spf13/cast"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// region Create

// create new sale
func (s *Services) CreateSale(ctx context.Context, tx *gorm.DB, req *domain.SaleRequest) (*domain.Sale, error) {
	// check cashbox_id
	if req.CashboxId == "" {
		operation, err := s.GetCashboxOperationByID(ctx, req.CashBoxOperationId)
		if err != nil {
			return nil, err
		}
		req.CashboxId = operation.CashBoxID
	}

	var res domain.Sale
	query := "INSERT INTO sales(employee_id, cash_box_operation_id, store_id, cashbox_id, display_id) VALUES(?, ?, ?, ?, ?) RETURNING *"
	err := tx.WithContext(ctx).Raw(query,
		req.EmployeeId,
		req.CashBoxOperationId,
		req.StoreId,
		req.CashboxId,
		s.generateDisplayId(),
	).Scan(&res).Error
	if err != nil {
		s.log.Errorf("could not create new sale: %v", err)
		return &res, domain.InternalServerError
	}
	return &res, nil
}

// create return sale
func (s *Services) CreateReturnSale(ctx context.Context, req *domain.SaleReturnRequest) (*domain.Sale, error) {
	// get cashbox operation
	if req.CashboxId == "" {
		operation, err := s.GetCashboxOperationByID(ctx, req.CashBoxOperationId)
		if err != nil {
			return nil, err
		}
		req.CashboxId = operation.CashBoxID
	}

	// start transaction
	tx := s.db.Begin()
	defer func() {
		if r := recover(); r != nil {
			_ = tx.Rollback()
		}
	}()

	// validation only: lock the parent sale and refuse a second return for it
	if err := s.checkSaleReturnable(ctx, tx, req.SaleId); err != nil {
		_ = tx.Rollback()
		return nil, err
	}

	// build create sale query
	query := `
	INSERT INTO sales (
		employee_id, 
		cash_box_operation_id, 
		cashbox_id, 
		store_id, 
		customer_id, 
		sale_number, 
		parent_id, 
		sale_type, 
		type,
		display_id,
		stage
		)
	SELECT 
		?, 
		?, 
		?, 
		store_id, 
		customer_id, 
		sale_number,
		id,
		?,
		type,
		display_id,
		?
	FROM sales
	WHERE id = ? RETURNING *`

	// execute new return sale query
	var sale domain.Sale
	err := tx.Raw(query,
		req.EmployeeId,
		req.CashBoxOperationId,
		req.CashboxId,
		constants.SaleTypeReturn,
		constants.SaleStageReturning,
		req.SaleId,
	).Scan(&sale).Error
	if err != nil {
		_ = tx.Rollback()
		s.log.Errorf("could not create new return sale: %v", err)
		return nil, domain.InternalServerError
	}
	// cart item create query
	cquery := `
	INSERT INTO cart_items(
		sale_id,
		store_product_id,
		product_id,
		unit_quantity,
		unit_price,
		total_price,
		discount_type,
		discount_value,
		discount_amount,
		markings,
		barcode,
		is_marking
		)
	SELECT
		?,
		ci.store_product_id,
		ci.product_id,
		ci.unit_quantity,
		ci.unit_price,
		ci.total_price,
		ci.discount_type,
		ci.discount_value,
		ci.discount_amount,
		ci.markings,
		ci.barcode,
		ci.is_marking
	FROM cart_items ci
	WHERE ci.sale_id = ? AND ci.store_product_id = ?;
	`

	for _, item := range req.Items {
		err = tx.WithContext(ctx).Exec(cquery,
			sale.Id,
			req.SaleId,
			item.StoreProductId,
		).Error
		if err != nil {
			_ = tx.Rollback()
			s.log.Errorf("could not create return cart items: %v", err)
			return nil, domain.InternalServerError
		}

	}

	// commit transaction
	if err = tx.Commit().Error; err != nil {
		s.log.Errorf("could not commit transaction: %v", err)
		return nil, domain.InternalServerError
	}
	return &sale, nil
}

// checkSaleReturnable is a validation step shared by CreateReturnSale and
// FinalizeReturnSale. It locks the parent sale row (FOR UPDATE) until the
// transaction ends and rejects the request when the sale is itself a RETURN, is
// already marked is_returned, or already has a FINISHED RETURN child (stage 11).
// Unfinished RETURN children (stage 1/5/10, attempts the cashier abandoned) do not
// block: they are not visible in the pending list and cannot be deleted, so
// blocking on them would make the sale impossible to return at all. Because of the
// row lock two simultaneous requests run one after another, so the second one sees
// the first one's result and fails instead of returning the stock twice.
func (s *Services) checkSaleReturnable(ctx context.Context, tx *gorm.DB, saleId string) error {
	var parent struct {
		SaleType          string `gorm:"column:sale_type"`
		IsReturned        bool   `gorm:"column:is_returned"`
		HasFinishedReturn bool   `gorm:"column:has_finished_return"`
	}

	query := `
	SELECT
		s.sale_type,
		COALESCE(s.is_returned, false) AS is_returned,
		EXISTS (
			SELECT 1 FROM sales r
			WHERE r.parent_id = s.id AND r.sale_type = ? AND r.stage = ?
		) AS has_finished_return
	FROM sales s
	WHERE s.id = ?
	FOR UPDATE OF s`

	res := tx.WithContext(ctx).Raw(query, constants.SaleTypeReturn, constants.SaleStageReturnedFinish, saleId).Scan(&parent)
	if res.Error != nil {
		s.log.Errorf("could not check sale %s before return: %v", saleId, res.Error)
		return domain.InternalServerError
	}
	if res.RowsAffected == 0 {
		return domain.NotFoundError
	}
	if parent.SaleType == constants.SaleTypeReturn {
		return domain.ReturnSaleNotReturnableError
	}
	if parent.IsReturned || parent.HasFinishedReturn {
		s.log.Warnf("sale %s is already returned, second return rejected", saleId)
		return domain.SaleAlreadyReturnedError
	}
	return nil
}

func (s *Services) CreateNoorSale(ctx context.Context, req *domain.OnlineOrderRequest) (int, error) {
	// idempotency: return the first order if noor resends the same external_id
	if saleNumber, found, err := s.getNoorSaleNumberByExternalId(ctx, req.ExternalId); err != nil {
		return 0, err
	} else if found {
		return saleNumber, nil
	}

	// create sale id
	saleId := uuid.New().String()

	// checking product quantity and get collect cart_items
	cartItems, err := s.GetOrCheckOnlineCartItems(ctx, req.ShopId, req.Products, saleId)
	if err != nil {
		return 0, err
	}

	// set is_marking and barcode so the cashier is asked to scan markings
	if err = s.fillNoorCartItemMarkings(ctx, cartItems); err != nil {
		return 0, err
	}

	// create or get customer
	customer, err := s.GetOrCreateCustomerByPhone(ctx, &req.ClientInfo)
	if err != nil {
		return 0, err
	}

	// create online sale
	res, err := s.CreateOnlineSale(ctx, &domain.OnlineSaleCreate{
		Id:            saleId,
		StoreId:       req.ShopId,
		CustomerId:    customer.Id,
		VendorOrderId: req.VendorDisplayId,
		ExternalId:    req.ExternalId,
		ServiceType:   constants.ServiceTypeNoor,
		ClientComment: req.ClientComment,
		Items:         cartItems,
	})
	if err != nil {
		return 0, err
	}

	go s.NotifyOnlineOrder(req.ShopId, res.SaleNumber)

	return res.SaleNumber, nil
}

// noor order has no scanned barcode, so take the product's barcode (a marking one first);
// FetchCartItems reads is_marking from product_barcodes by cart_items.barcode
func (s *Services) fillNoorCartItemMarkings(ctx context.Context, items []domain.CartItemOnlineRequest) error {
	if len(items) == 0 {
		return nil
	}

	spIds := make([]string, 0, len(items))
	for i := range items {
		spIds = append(spIds, items[i].StoreProductId)
	}

	var rows []struct {
		Id        string  `gorm:"column:id"`
		IsMarking bool    `gorm:"column:is_marking"`
		Barcode   *string `gorm:"column:barcode"`
	}
	err := s.db.WithContext(ctx).Raw(`
	SELECT
		sp.id,
		COALESCE(pb.is_marking, sp.is_marking, false) AS is_marking,
		COALESCE(pb.barcode, NULLIF(sp.barcode, ''), NULLIF(p.barcode, '')) AS barcode
	FROM store_products sp
	JOIN products p ON p.id = sp.product_id
	LEFT JOIN LATERAL (
		SELECT barcode, is_marking
		FROM product_barcodes
		WHERE product_id = p.id
		AND barcode IS NOT NULL AND barcode <> ''
		ORDER BY is_marking DESC, created_at DESC
		LIMIT 1
	) pb ON true
	WHERE sp.id IN (?)`, spIds).Scan(&rows).Error
	if err != nil {
		s.log.Errorf("could not get noor cart_item markings: %v", err)
		return domain.InternalServerError
	}

	bySp := make(map[string]int, len(rows))
	for i := range rows {
		bySp[rows[i].Id] = i
	}
	for i := range items {
		if j, ok := bySp[items[i].StoreProductId]; ok {
			items[i].IsMarking = rows[j].IsMarking
			items[i].Barcode = rows[j].Barcode
		}
	}

	return nil
}

// get sale_number of noor order by external_id (stored in sales.external_id)
func (s *Services) getNoorSaleNumberByExternalId(ctx context.Context, externalId string) (int, bool, error) {
	if externalId == "" {
		return 0, false, nil
	}

	var saleNumbers []int
	err := s.db.WithContext(ctx).
		Table("sales").
		Where("external_id = ? AND service_type = ?", externalId, constants.ServiceTypeNoor).
		Order("created_at").
		Limit(1).
		Pluck("sale_number", &saleNumbers).Error
	if err != nil {
		s.log.Errorf("could not get noor sale by external_id %s: %v", externalId, err)
		return 0, false, domain.InternalServerError
	}
	if len(saleNumbers) == 0 {
		return 0, false, nil
	}

	return saleNumbers[0], true, nil
}

// create sale for online order
func (s *Services) CreateOnlineSale(ctx context.Context, req *domain.OnlineSaleCreate) (*domain.Sale, error) {
	// start transaction
	tx := s.db.Begin()
	defer func() {
		if r := recover(); r != nil {
			_ = tx.Rollback()
		}
	}()
	var sale domain.Sale

	// the sale can be finalized only with the payment type of its service
	paymentType := constants.PaymentTypeUzumTezkor
	if req.ServiceType == constants.ServiceTypeNoor {
		paymentType = constants.PaymentTypeNoor
	}

	// block online orders while the store's latest inventory is not completed
	if err := s.checkLastInventoryCompleted(ctx, tx, req.StoreId); err != nil {
		_ = tx.Rollback()
		return &sale, err
	}

	// create new sale
	err := tx.WithContext(ctx).Raw(`
	INSERT INTO sales(
		id,
		store_id,
		type,
		online_status,
		service_type,
		customer_id,
		display_id,
		payment_type,
		is_paid,
		client_comment,
		vendor_order_id,
		external_id,
		uzum_self_pickup,
		courier_arrival_at
		)
	VALUES(?, ?, ?, ?, ?, NULLIF(?, '')::uuid, ?, ?, ?, ?, ?, ?, ?, ?) RETURNING *`,
		req.Id,
		req.StoreId,
		constants.SaleTypeOnline,
		constants.SaleOnlineStageNew,
		req.ServiceType,
		req.CustomerId,
		s.generateDisplayId(),
		paymentType,
		true,
		req.ClientComment,
		req.VendorOrderId,
		req.ExternalId,
		req.SelfPickup,
		req.CourierArrivalAt,
	).Scan(&sale).Error
	if err != nil {
		_ = tx.Rollback()
		s.log.Errorf("could not create online sale: %v", err)
		return &sale, domain.InternalServerError
	}

	// create cart_items
	err = tx.WithContext(ctx).Table("cart_items").Create(&req.Items).Error
	if err != nil {
		_ = tx.Rollback()
		s.log.Errorf("could not create online sale cart_items: %v", err)
		return &sale, domain.InternalServerError
	}

	if req.ReserveStock {
		if err = s.reserveOnlineSaleStock(ctx, tx, req.Id); err != nil {
			_ = tx.Rollback()
			return &sale, err
		}
	}

	// commit transaction
	if err = tx.Commit().Error; err != nil {
		s.log.Errorf("could not commit create online sale transaction: %v", err)
		return &sale, domain.InternalServerError
	}

	return &sale, nil
}

func (s *Services) SaveEposResponse(ctx context.Context, req *domain.EposResponseRequest) error {
	err := s.db.WithContext(ctx).Table("epos_responses").Create(req).Error
	if err != nil {
		s.log.Errorf("could not save epos response: %v", err)
		return domain.InternalServerError
	}
	return nil
}

// region Update
// onec_requests dagi epos_body loglarining method qiymati: hozir /sale/epos-result yozadi,
// /sale/final — 2026-12-07..08 da yozilgan eski loglar uchun
const (
	eposResultLogMethod  = "POST /v1/sale/epos-result"
	eposRequestLogMethod = "POST /v1/sale/final"
	// EPOS xato qaytargan (error=true) so'rovning epos_body'si — alohida method bilan yoziladi,
	// shunda almashtirish hisoboti va GetEposBodyLogs (faqat muvaffaqiyatli cheklar) ga aralashmaydi.
	// Maqsad: rad etilgan chekdagi dateTime ni server vaqti bilan solishtirish (ERROR_RECEIPT_TIME_PAST).
	eposResultErrorLogMethod = "POST /v1/sale/epos-result error"
)

// finalize sale
func (s *Services) FinalizeSale(ctx context.Context, req *domain.FinalSale) (res *domain.MarkingItemsResponse, err error) {
	// start transaction
	tx := s.db.Begin()
	defer func() {
		if r := recover(); r != nil {
			_ = tx.Rollback()
			// Panic yutilmaydi: avval (nil, nil) qaytib, frontend 200 olardi va hech narsa saqlanmagan
			// sotuvni EPOS'ga yuborardi. Endi 500 qaytadi, sababi javobda ham, logda ham (stack bilan).
			s.log.Errorf("panic in FinalizeSale for sale %s: %v\n%s", req.SaleId, r, debug.Stack())
			res, err = nil, domain.NewError(http.StatusInternalServerError, fmt.Sprintf("panic: %v", r))
		}
	}()

	// Lock sale first to prevent concurrent finalization
	sale, err := s.GetSaleByIdWithLocking(ctx, tx, req.SaleId)
	if err != nil {
		_ = tx.Rollback()
		return nil, err
	}

	// get customer if loyalty card added to sale
	if req.LoyaltyCardBarcode != "" {
		customer, err := s.GetCustomerById(ctx, tx, *req.CustomerId)
		if err != nil {
			_ = tx.Rollback()
			return nil, err
		}
		sale.Customer = customer
	}

	// check if sale is already completed
	if utils.In(sale.Stage, constants.FinishedSaleStages...) {
		_ = tx.Rollback()
		return nil, domain.SaleIsClosedError
	}

	// Route to appropriate handler based on sale type
	if sale.SaleType == constants.SaleTypeReturn {
		res, err := s.FinalizeReturnSale(ctx, tx, req, sale)
		if err != nil {
			_ = tx.Rollback()
			return nil, err
		}

		if err := tx.Commit().Error; err != nil {
			s.log.Error("could not commit finalize return sale transaction: %v", err)
			return nil, domain.InternalServerError
		}

		go s.updateStocksAfterReturnSaleFinished(sale.Id)

		return res, nil
	}

	// Shu sotuv uchun parallel /final yoki /epos-result bo'lsa — 409 (ikki marta to'lov yo'q)
	if err := s.lockSalePayment(ctx, tx, sale.Id); err != nil {
		_ = tx.Rollback()
		return nil, err
	}

	// To'lov allaqachon boshlangan (7) yoki o'tgan (8) sotuv: to'lov turlari so'rovdan EMAS, bazadagi
	// summalardan olinadi. F5 dan keyin frontendda ro'yxat bo'lmaydi va payment.type.required chiqardi;
	// summalar bu holatda baribir o'zgarmaydi. Tiklangan turlar javobda qaytadi (EPOS cheki uchun).
	paymentStarted := sale.Stage == constants.SaleStagePayWaiting || sale.Stage == constants.SaleStagePayFinished
	var savedPaymentTypes []domain.FinalPaymentType
	if paymentStarted {
		savedPaymentTypes, err = s.paymentTypesFromSale(ctx, tx, sale)
		if err != nil {
			_ = tx.Rollback()
			return nil, err
		}
		req.PaymentTypes = savedPaymentTypes
		req.TotalAmount = sale.TotalAmount
	}

	// check payment types
	if len(req.PaymentTypes) == 0 {
		_ = tx.Rollback()
		return nil, domain.PaymentTypeRequiredError
	}

	// Online zakaz uchun to'lov turi UzumTezkor bo'lib yaratilgan bo'lsa,
	// finalize so'rovida faqat UzumTezkor to'lov turi yuborilishi mumkin.
	if sale.Type == constants.SaleTypeOnline && sale.PaymentType == constants.PaymentTypeUzumTezkor {
		for _, pt := range req.PaymentTypes {
			if pt.Type != constants.PaymentTypeOnlineOrder || pt.AppType != constants.PaymentTypeUzumTezkor {
				_ = tx.Rollback()
				return nil, domain.OnlineOrderUzumTezkorPaymentRequiredError
			}
		}
	}

	// Noor orqali yaratilgan online zakaz faqat Noor to'lov turi bilan yopiladi.
	if sale.Type == constants.SaleTypeOnline && sale.PaymentType == constants.PaymentTypeNoor {
		for _, pt := range req.PaymentTypes {
			if pt.Type != constants.PaymentTypeOnlineOrder || pt.AppType != constants.PaymentTypeNoor {
				_ = tx.Rollback()
				return nil, domain.OnlineOrderNoorPaymentRequiredError
			}
		}
	}

	// check sale amount and validate payment types
	var customerBalance float64 = 0.00
	if sale.Customer != nil {
		customerBalance = sale.Customer.Balance
	}
	// Stage 7/8: loyalty summasi /final birinchi o'tganda tekshirilgan va saqlangan; F5 dan keyin mijoz
	// kartasi yuborilmasa balans 0 bo'lib, tekshiruv yiqilmasligi kerak.
	if paymentStarted {
		customerBalance = math.Max(customerBalance, sale.LoyaltyCard)
	}
	// check sale amount and validate payment types (now with locked cart items)
	req, err = s.matchingPaymentTypeSum(ctx, tx, req, customerBalance)
	if err != nil {
		_ = tx.Rollback()
		return nil, err
	}

	// Yagona QR (UzQR): summa UzQR'da haqiqatan to'langan bo'lishi shart (kalit sozlangan dorixonada).
	// Stage 7/8 da to'lov turlari bazadan tiklangan — ular birinchi /final da tekshirilgan.
	if !paymentStarted {
		if err := s.ensureUzqrPaid(ctx, tx, sale, req.UnifiedQr); err != nil {
			_ = tx.Rollback()
			return nil, err
		}
	}

	// validate product quantities (now with locked cart items)
	err = s.validateSaleProductQuantity(ctx, tx, sale)
	if err != nil {
		_ = tx.Rollback()
		return nil, err
	}
	updates := map[string]any{}

	updates["uzum_self_pickup"] = false
	if sale.UzumTezKor > 0 || req.UzumTezKor > 0 ||
		(sale.Type == constants.SaleTypeOnline && sale.PaymentType == constants.PaymentTypeUzumTezkor) {
		updates["uzum_self_pickup"] = req.UzumSelfPickup
	}
	// Uzum zakazi yaratilganda deliveryType=takeaway bilan kelgan bo'lsa, finalize uni o'chirmaydi
	if sale.UzumSelfPickup {
		updates["uzum_self_pickup"] = true
	}
	// Yangi oqim (PAYMENT_BEFORE_OFD): EPOS'li sotuvda onlayn to'lov shu yerda, chek soliqqa
	// yuborilishidan OLDIN o'tkaziladi. Stage 6 (eski oqimda chek soliqqa ketgan) sotuvlar eski
	// yo'l bilan yakunlanadi — ularga tegilmaydi.
	payBeforeOfd := s.cfg.PaymentBeforeOfd && !req.TaxFree
	reqHasOnline := req.Click > 0 || req.Payme > 0 || req.Alif > 0
	payNow := payBeforeOfd && reqHasOnline && sale.Stage < constants.SaleStageOfdSent
	resolvePending := payBeforeOfd && sale.Stage == constants.SaleStagePayWaiting
	// DMED'ga retsept faqat pul yechilgandan keyin yuboriladi (to'lov rad etilsa qaytarib bo'lmaydi);
	// stage=8 da u allaqachon yuborilgan.
	deferDmed := payNow || resolvePending || (payBeforeOfd && sale.Stage == constants.SaleStagePayFinished)

	sendDmed := func() error {
		if req.ServiceType != constants.ServiceTypeDmed {
			return nil
		}
		cartItems, err := s.GetCartItems(ctx, tx, sale.Id)
		if err != nil {
			return err
		}
		employee, err := s.GetEmployeeById(ctx, tx, sale.EmployeeId)
		if err != nil {
			return err
		}
		// send req dmed
		err = s.DmedGiveReceipt(cartItems, req.MarkingData, employee.FullName, req.PrescriptionId, "check-issue")
		if err != nil {
			return err
		}
		err = s.DmedGiveReceipt(cartItems, req.MarkingData, employee.FullName, req.PrescriptionId, "issue")
		if err != nil {
			return err
		}
		// set dmed service type
		updates["service_type"] = req.ServiceType
		return nil
	}

	if !deferDmed {
		if err := sendDmed(); err != nil {
			_ = tx.Rollback()
			return nil, err
		}
	}

	// add marking to cart_items
	err = s.updateCartItemsMarkingCount(ctx, tx, req.MarkingData)
	if err != nil {
		_ = tx.Rollback()
		return nil, err
	}

	// markirovkalar qoldig'i cart_item donalarini qoplashini fiskallashdan oldin tekshirish
	err = s.validateSaleMarkingStock(ctx, tx, sale.Id)
	if err != nil {
		_ = tx.Rollback()
		return nil, err
	}

	updates["tax_free"] = req.TaxFree

	if req.TaxFree {
		sale = s.getSalePayAmounts(sale, req)
		// Kassir kiritgan QR / OTP to'lovga uzatiladi: avval tax_free da u na sotuvga, na Payment() ga
		// yetib borardi — Click/Payme'ga bo'sh otp_data / token ketardi (test serverda tasdiqlangan).
		if req.OtpCode != "" {
			sale.OtpCode = req.OtpCode
			updates["otp_code"] = req.OtpCode
		}
		if sale.Stage < constants.SaleStagePayFinished {
			payCtx, cancel := context.WithTimeout(context.Background(), time.Second*60)
			defer cancel()
			_, err = s.Payment(payCtx, tx, sale, nil)
			if err != nil && err != domain.PaymePendingError {
				_ = tx.Rollback()
				return nil, err
			}
			paymentPending := err == domain.PaymePendingError

			updates["cash"] = req.Cash
			updates["humo"] = req.Humo
			updates["uzcard"] = req.Uzcard
			updates["click"] = req.Click
			updates["payme"] = req.Payme
			updates["alif"] = req.Alif
			updates["loyalty_card"] = req.LoyaltyCard
			updates["uzum"] = req.Uzum
			updates["uzum_tez_kor"] = req.UzumTezKor
			updates["noor"] = req.Noor
			updates["unified_qr"] = req.UnifiedQr
			updates["total_amount"] = gorm.Expr("(SELECT COALESCE(SUM(total_price) - SUM(discount_amount), 0) FROM cart_items WHERE sale_id = ?)", req.SaleId)
			updates["total_discount"] = gorm.Expr("(SELECT COALESCE(SUM(discount_amount), 0) FROM cart_items WHERE sale_id = ?)", req.SaleId)
			updates["return_amount"] = req.ReturnAmount
			updates["updated_at"] = time.Now()
			updates["is_corporate"] = req.IsCorporate

			if paymentPending {
				updates["stage"] = constants.SaleStageOfdWaiting
			} else {
				updates["stage"] = constants.SaleStagePayFinished
			}

			if req.LoyaltyCardBarcode != "" {
				if req.LoyaltyCard > 0 {
					updates["cash_back"] = (req.Cash + req.Humo + req.Uzcard + req.Click + req.Payme + req.Alif + req.Uzum + req.UzumTezKor + req.Noor + req.UnifiedQr) * (float64(sale.Customer.LoyaltyCardPercent) / 100)
				} else {
					updates["cash_back"] = gorm.Expr(
						"(SELECT (COALESCE(SUM(total_price) - SUM(discount_amount), 0)::numeric / 100 * ?) FROM cart_items WHERE sale_id = ?)",
						sale.Customer.LoyaltyCardPercent,
						req.SaleId,
					)
				}
				updates["customer_id"] = sale.Customer.Id
			}

			// adding loyalty card payment to sale for minus from customer balance in future
			if req.LoyaltyCard > 0 {
				sale.LoyaltyCard = req.LoyaltyCard
			}

			// Payme timeout: rollback qilmasdan pending sifatida saqlash
			if paymentPending {
				if updateErr := s.updateSaleFields(ctx, tx, req.SaleId, updates); updateErr != nil {
					_ = tx.Rollback()
					return nil, updateErr
				}
				if commitErr := tx.Commit().Error; commitErr != nil {
					s.log.Errorf("could not commit payme pending sale transaction: %v", commitErr)
					return nil, domain.InternalServerError
				}
				return nil, domain.PaymePendingError
			}
		}

		if sale.Stage < constants.SaleStageFinished {
			err = s.ApplySaleInventoryUpdate(ctx, tx, sale, req.LoyaltyCardBarcode)
			if err != nil {
				_ = tx.Rollback()
				return nil, err
			}
			updates["stage"] = constants.SaleStageFinished
			updates["updated_at"] = time.Now()
			updates["completed_at"] = time.Now()

			if sale.ServiceType == constants.ServiceTypeNoor || sale.ServiceType == constants.ServiceTypeUzum {
				updates["online_status"] = constants.SaleOnlineStageCompleted
			}
		}
	} else if resolvePending {
		// stage=7: oldingi urinishda to'lov natijasi noma'lum qolgan. Qayta to'lanmaydi va summalar
		// o'zgartirilmaydi (so'rovdagi to'lov turlari e'tiborga olinmaydi) — faqat holat tekshiriladi.
		paid, err := s.recheckPendingPayment(ctx, tx, sale)
		if err != nil {
			_ = tx.Rollback()
			return nil, err
		}
		if !paid {
			// Pul yechilmagan: stage=4 ga qaytadi, kassir to'lov turini almashtirib qayta yuboradi.
			// Chek esa stage=7 paytida baribir soliqqa yuborilgan bo'lsa (fiscal_sign bor) — stage=6:
			// eski tartibdagi "chek soliqda, to'lov kerak" holati, chek IKKINCHI marta yuborilmaydi.
			var savedSign string
			if err := tx.WithContext(ctx).Raw(
				`SELECT COALESCE(fiscal_sign, '') FROM sales WHERE id = ?`, sale.Id,
			).Scan(&savedSign).Error; err != nil {
				_ = tx.Rollback()
				s.log.Errorf("could not get fiscal_sign for sale %s: %v", sale.Id, err)
				return nil, domain.InternalServerError
			}
			nextStage := constants.SaleStageOfdWaiting
			if savedSign != "" {
				nextStage = constants.SaleStageOfdSent
			}
			notPaid := map[string]any{
				"stage":              nextStage,
				"payment_receipt_id": nil,
				"updated_at":         time.Now(),
			}
			if err := s.updateSaleFields(ctx, tx, sale.Id, notPaid); err != nil {
				_ = tx.Rollback()
				return nil, err
			}
			if err := tx.Commit().Error; err != nil {
				s.log.Errorf("could not commit not-paid pending sale %s: %v", sale.Id, err)
				return nil, domain.InternalServerError
			}
			return nil, domain.NewError(http.StatusFailedDependency, "payment.not.completed")
		}
		// Pul yechilgani tasdiqlandi — payNow dagidek stage=8 DARHOL commit qilinadi, DMED undan keyin:
		// DMED ishlamasa ham sotuv "to'lov noma'lum" (7) da qolmaydi, qayta urinishda faqat DMED takrorlanadi.
		updates["stage"] = constants.SaleStagePayFinished
		updates["updated_at"] = time.Now()
		if err := s.updateSaleFields(ctx, tx, sale.Id, updates); err != nil {
			_ = tx.Rollback()
			return nil, err
		}
		if err := tx.Commit().Error; err != nil {
			s.log.Errorf("could not commit resolved payment for sale %s: %v", sale.Id, err)
			return nil, domain.InternalServerError
		}
		if err := s.sendDmedAfterPayment(ctx, sale, req); err != nil {
			return nil, err
		}
		res, err = s.GetDatasByMarkings(ctx, s.db, req.MarkingData)
		if res != nil {
			res.PaymentTypes = savedPaymentTypes
		}
		return res, err
	} else {
		if sale.Stage < constants.SaleStagePayFinished {
			if req.OtpCode != "" {
				updates["otp_code"] = req.OtpCode
			}
			updates["cash"] = req.Cash
			updates["humo"] = req.Humo
			updates["uzcard"] = req.Uzcard
			updates["click"] = req.Click
			updates["payme"] = req.Payme
			updates["alif"] = req.Alif
			updates["loyalty_card"] = req.LoyaltyCard
			updates["uzum"] = req.Uzum
			updates["uzum_tez_kor"] = req.UzumTezKor
			updates["noor"] = req.Noor
			updates["unified_qr"] = req.UnifiedQr
			updates["total_amount"] = gorm.Expr("(SELECT COALESCE(SUM(total_price) - SUM(discount_amount), 0) FROM cart_items WHERE sale_id = ?)", req.SaleId)
			updates["total_discount"] = gorm.Expr("(SELECT COALESCE(SUM(discount_amount), 0) FROM cart_items WHERE sale_id = ?)", req.SaleId)
			updates["return_amount"] = req.ReturnAmount
			// Chek soliqqa allaqachon yuborilgan (stage=6, onlayn to'lov o'tmagan) bo'lsa,
			// to'lov turini almashtirib qayta finalize qilishda stage pasaytirilmaydi —
			// aks holda frontend chekni soliqqa ikkinchi marta yuboradi.
			if sale.Stage != constants.SaleStageOfdSent {
				updates["stage"] = constants.SaleStageOfdWaiting
			}
			updates["updated_at"] = time.Now()
			updates["is_corporate"] = req.IsCorporate

			if req.LoyaltyCardBarcode != "" {
				if req.LoyaltyCard > 0 {
					updates["cash_back"] = (req.Cash + req.Humo + req.Uzcard + req.Click + req.Payme + req.Alif + req.Uzum + req.UzumTezKor + req.Noor + req.UnifiedQr) * (float64(sale.Customer.LoyaltyCardPercent) / 100)
				} else {
					updates["cash_back"] = gorm.Expr(
						"(SELECT (COALESCE(SUM(total_price) - SUM(discount_amount), 0)::numeric / 100 * ?) FROM cart_items WHERE sale_id = ?)",
						sale.Customer.LoyaltyCardPercent,
						req.SaleId,
					)
				}
				updates["customer_id"] = sale.Customer.Id
			}

			if payNow {
				sale = s.getSalePayAmounts(sale, req)
				if req.OtpCode != "" {
					sale.OtpCode = req.OtpCode
				}
				payCtx, cancel := context.WithTimeout(context.Background(), time.Second*60)
				defer cancel()
				paymentRef, err := s.Payment(payCtx, tx, sale, nil)
				switch {
				case err == nil:
					// Pul yechildi — holat DARHOL commit qilinadi: keyingi qadamlardagi xato
					// (DMED, markirovka ma'lumoti) rollback qilib to'lov yozuvini yo'qotmasligi kerak.
					updates["stage"] = constants.SaleStagePayFinished
					updates["payment_receipt_id"] = paymentRef
					if updateErr := s.updateSaleFields(ctx, tx, req.SaleId, updates); updateErr != nil {
						_ = tx.Rollback()
						s.log.Errorf("PAID BUT NOT SAVED: sale %s, payment_ref %s: %v", sale.Id, paymentRef, updateErr)
						return nil, updateErr
					}
					if commitErr := tx.Commit().Error; commitErr != nil {
						s.log.Errorf("PAID BUT NOT SAVED: sale %s, payment_ref %s: %v", sale.Id, paymentRef, commitErr)
						return nil, domain.InternalServerError
					}
					// DMED va markirovka ma'lumoti — commit'dan keyin. Xato bo'lsa sotuv stage=8 da
					// qoladi, frontend /final ni qayta chaqiradi (qayta to'lanmaydi).
					if dmedErr := s.sendDmedAfterPayment(ctx, sale, req); dmedErr != nil {
						return nil, dmedErr
					}
					return s.GetDatasByMarkings(ctx, s.db, req.MarkingData)
				case isPaymentPending(err):
					// Natija noma'lum: summalar saqlanadi, stage=7. Frontend EPOS'ga yubormaydi,
					// /final ni qayta chaqiradi — qayta to'lanmaydi, faqat holat tekshiriladi.
					updates["stage"] = constants.SaleStagePayWaiting
					updates["payment_receipt_id"] = paymentRef
					if updateErr := s.updateSaleFields(ctx, tx, req.SaleId, updates); updateErr != nil {
						_ = tx.Rollback()
						return nil, updateErr
					}
					if commitErr := tx.Commit().Error; commitErr != nil {
						s.log.Errorf("could not commit pending payment sale transaction: %v", commitErr)
						return nil, domain.InternalServerError
					}
					return nil, err
				default:
					// Rad etildi — soliqqa hech narsa ketmagan, kassir to'lov turini almashtiradi
					_ = tx.Rollback()
					return nil, err
				}
			}
		}
	}

	// Yangi oqim, stage=8 (pul yechilgan): DMED oldingi urinishda yuborilmay qolgan bo'lsa — hozir
	if payBeforeOfd && sale.Stage == constants.SaleStagePayFinished {
		if err := s.sendDmedAfterPayment(ctx, sale, req); err != nil {
			_ = tx.Rollback()
			return nil, err
		}
	}

	// update sale data
	if len(updates) > 0 {
		err = s.updateSaleFields(ctx, tx, req.SaleId, updates)
		if err != nil {
			_ = tx.Rollback()
			return nil, err
		}
	}

	res, err = s.GetDatasByMarkings(ctx, tx, req.MarkingData)
	if err != nil {
		_ = tx.Rollback()
		return res, err
	}
	if paymentStarted && res != nil {
		res.PaymentTypes = savedPaymentTypes
	}

	if err = tx.Commit().Error; err != nil {
		s.log.Errorf("could not commit finalize sale transaction: %v", err)
		return nil, domain.InternalServerError
	}

	if updates["stage"] == constants.SaleStageFinished {
		s.setStoreFirstSaleAt(ctx, sale.Id)
		// go s.CreateProductMovementsForSale(sale)
		go s.updateStocksAfterSaleFinished(sale.Id)

		if sale.ServiceType == constants.ServiceTypeNoor {
			go s.SendNoorOrderCompleted(sale.Id)
		}
	}

	return res, nil
}

// paymentTypesFromSale — sotuvning bazadagi summalaridan /final to'lov turlarini tiklaydi
// (payment_type_id — payment_types.front_name bo'yicha, GetSales filtridagi moslik bilan bir xil).
// Naqd summa qaytimsiz (sotuvda saqlangani — qaytim ayirilgan), shuning uchun yig'indi = sotuv summasi.
func (s *Services) paymentTypesFromSale(ctx context.Context, tx *gorm.DB, sale *domain.Sale) ([]domain.FinalPaymentType, error) {
	var rows []struct {
		ID        string `gorm:"column:id"`
		FrontName string `gorm:"column:front_name"`
	}
	if err := tx.WithContext(ctx).Raw(`SELECT id, front_name FROM payment_types`).Scan(&rows).Error; err != nil {
		s.log.Errorf("could not get payment types for sale %s: %v", sale.Id, err)
		return nil, domain.InternalServerError
	}
	ids := make(map[string]string, len(rows))
	for _, r := range rows {
		ids[r.FrontName] = r.ID
	}
	idOf := func(names ...string) string {
		for _, n := range names {
			if id, ok := ids[n]; ok {
				return id
			}
		}
		return ""
	}

	var res []domain.FinalPaymentType
	add := func(amount float64, typ, appType string, names ...string) {
		if amount > 0 {
			res = append(res, domain.FinalPaymentType{
				PaymentTypeID: idOf(names...),
				Amount:        amount,
				Type:          typ,
				AppType:       appType,
			})
		}
	}
	add(sale.Cash, constants.PaymentTypeCash, "", "cash")
	add(sale.Humo, constants.PaymentTypeCard, constants.PaymentTypeHumo, "humo")
	add(sale.Uzcard, constants.PaymentTypeCard, constants.PaymentTypeUzcard, "uzcard")
	add(sale.UnifiedQr, constants.PaymentTypeCard, constants.PaymentTypeUnifiedQr, "unified_qr", constants.PaymentTypeYagonaQr)
	add(sale.Click, constants.PaymentTypeApp, constants.PaymentTypeClick, "click")
	add(sale.Payme, constants.PaymentTypeApp, constants.PaymentTypePayme, "payme")
	add(sale.Alif, constants.PaymentTypeApp, constants.PaymentTypeAlif, "alif")
	add(sale.Uzum, constants.PaymentTypeApp, constants.PaymentTypeUzum, "uzum")
	add(sale.UzumTezKor, constants.PaymentTypeOnlineOrder, constants.PaymentTypeUzumTezkor, "uzumtezkor")
	add(sale.Noor, constants.PaymentTypeOnlineOrder, constants.PaymentTypeNoor, "noor")
	add(sale.LoyaltyCard, constants.PaymentTypeLoyaltyCard, "", "loyalty_card")
	return res, nil
}

// sendDmedAfterPayment — yangi oqimda (PAYMENT_BEFORE_OFD) DMED retsepti pul yechilgandan keyin,
// to'lov commit qilingach yuboriladi. sales.service_type=dmed DMED muvaffaqiyatli o'tganini bildiradi
// (uni faqat /final qo'yadi) — /final qayta chaqirilsa retsept takror yuborilmaydi.
func (s *Services) sendDmedAfterPayment(ctx context.Context, sale *domain.Sale, req *domain.FinalSale) error {
	if req.ServiceType != constants.ServiceTypeDmed || sale.ServiceType == constants.ServiceTypeDmed {
		return nil
	}
	cartItems, err := s.GetCartItems(ctx, s.db, sale.Id)
	if err != nil {
		return err
	}
	employee, err := s.GetEmployeeById(ctx, s.db, sale.EmployeeId)
	if err != nil {
		return err
	}
	err = s.DmedGiveReceipt(cartItems, req.MarkingData, employee.FullName, req.PrescriptionId, "check-issue")
	if err != nil {
		return err
	}
	err = s.DmedGiveReceipt(cartItems, req.MarkingData, employee.FullName, req.PrescriptionId, "issue")
	if err != nil {
		return err
	}
	if err := s.updateSaleFields(ctx, s.db, sale.Id, map[string]any{"service_type": req.ServiceType}); err != nil {
		return err
	}
	sale.ServiceType = req.ServiceType
	return nil
}

func (s *Services) FinalizeReturnSale(ctx context.Context, tx *gorm.DB, req *domain.FinalSale, sale *domain.Sale) (*domain.MarkingItemsResponse, error) {
	// validation only: another RETURN of the same parent may have finished meanwhile
	if sale.ParentId != "" {
		if err := s.checkSaleReturnable(ctx, tx, sale.ParentId); err != nil {
			return nil, err
		}
	}

	// Validate payment types for return
	if len(req.PaymentTypes) == 0 {
		return nil, domain.PaymentTypeRequiredError
	}

	// Match payment type sum (returns typically refund money)
	var customerBalance float64 = 0.00
	if sale.Customer != nil {
		customerBalance = sale.Customer.Balance
	}
	req, err := s.matchingPaymentTypeSum(ctx, tx, req, customerBalance)
	if err != nil {
		return nil, err
	}

	// Update marking for returned items
	err = s.updateCartItemsMarkingCount(ctx, tx, req.MarkingData)
	if err != nil {
		return nil, err
	}

	updates := map[string]any{}

	if req.TaxFree {
		// For returns, we process refund instead of payment
		if sale.Stage != constants.SaleStageReturnedFinish {
			// err = s.ProcessRefund(ctx, tx, sale, req)
			// if err != nil {
			// 	_ = tx.Rollback()
			// 	return nil, err
			// }

			// Store refund amounts (negative values for returns)
			updates["cash"] = -req.Cash
			updates["humo"] = -req.Humo
			updates["uzcard"] = -req.Uzcard
			updates["click"] = -req.Click
			updates["payme"] = -req.Payme
			updates["alif"] = -req.Alif
			updates["uzum"] = -req.Uzum
			updates["uzum_tez_kor"] = -req.UzumTezKor
			updates["noor"] = -req.Noor
			updates["unified_qr"] = -req.UnifiedQr
			updates["loyalty_card"] = -req.LoyaltyCard
			updates["total_amount"] = gorm.Expr("-(SELECT COALESCE(SUM(total_price) - SUM(discount_amount), 0) FROM cart_items WHERE sale_id = ?)", req.SaleId)
			updates["total_discount"] = gorm.Expr("-(SELECT COALESCE(SUM(discount_amount), 0) FROM cart_items WHERE sale_id = ?)", req.SaleId)
			updates["return_amount"] = req.ReturnAmount
			updates["stage"] = constants.SaleStagePayFinished
			updates["updated_at"] = time.Now()
		}

		// Reverse inventory (add back to stock)
		if sale.Stage < constants.SaleStageReturnedFinish {
			err = s.ReverseInventoryUpdate(ctx, tx, sale)
			if err != nil {
				return nil, err
			}
			updates["is_returned"] = true
			updates["stage"] = constants.SaleStageReturnedFinish
			updates["updated_at"] = time.Now()
			updates["completed_at"] = time.Now()
		}
	} else {
		updates["cash"] = -req.Cash
		updates["humo"] = -req.Humo
		updates["uzcard"] = -req.Uzcard
		updates["click"] = -req.Click
		updates["payme"] = -req.Payme
		updates["alif"] = -req.Alif
		updates["uzum"] = -req.Uzum
		updates["uzum_tez_kor"] = -req.UzumTezKor
		updates["noor"] = -req.Noor
		updates["unified_qr"] = -req.UnifiedQr
		updates["loyalty_card"] = -req.LoyaltyCard
		updates["total_amount"] = gorm.Expr("-(SELECT COALESCE(SUM(total_price) - SUM(discount_amount), 0) FROM cart_items WHERE sale_id = ?)", req.SaleId)
		updates["total_discount"] = gorm.Expr("-(SELECT COALESCE(SUM(discount_amount), 0) FROM cart_items WHERE sale_id = ?)", req.SaleId)
		updates["return_amount"] = req.ReturnAmount
		updates["stage"] = constants.SaleStageOfdWaiting
		updates["updated_at"] = time.Now()
	}

	// Update sale data
	if len(updates) > 0 {
		err = s.updateSaleFields(ctx, tx, req.SaleId, updates)
		if err != nil {
			return nil, err
		}
		_, err = s.updateSaleField(ctx, tx, "is_returned", true, sale.ParentId)
		if err != nil {
			return nil, err
		}
	}

	res, err := s.GetDatasByMarkings(ctx, tx, req.MarkingData)
	if err != nil {
		return res, err
	}

	return res, nil
}

// epos result
func (s *Services) EposResult(ctx context.Context, req *domain.EposResponseRequest, user *domain.EmployeeClaims) (res *domain.Sale, err error) {
	// Normalize response_data and update req.Error/Status if needed
	responseDataStr, err := s.normalizeEposResponse(req)
	if err != nil {
		s.log.Errorf("could not normalize epos response: %v", err)
		return nil, domain.BadRequestError
	}

	// EPOS so'rovini (epos_body) logga yozish. Muvaffaqiyatli chek — eposResultLogMethod,
	// EPOS xatosi (error=true) — eposResultErrorLogMethod bilan (almashtirish hisobotiga tushmaydi).
	// req.Error normalizeEposResponse dan keyin olinadi: response_data ichidagi error=true ham hisobga kiradi.
	// epos_body yuborilmagan, null yoki bo'sh ({} / []) bo'lsa log yozilmaydi.
	var eposBody bytes.Buffer
	if err := json.Compact(&eposBody, req.EposBody); err == nil {
		if compact := eposBody.String(); compact != "" && compact != "null" && compact != "{}" && compact != "[]" {
			logMethod := eposResultLogMethod
			if req.Error {
				logMethod = eposResultErrorLogMethod
			}
			go s.saveOnecLog(logMethod, compact) // fonda — savdo log yozilishini kutmaydi
		}
	}

	// Convert string to []byte and store in Response field
	req.Response = []byte(responseDataStr)

	// start transaction
	tx := s.db.Begin()
	defer func() {
		if r := recover(); r != nil {
			_ = tx.Rollback()
			// Panic yutilmaydi (avval (nil, nil) — frontend 200 olardi): 500, sababi javobda ham, logda ham
			s.log.Errorf("panic in EposResult for sale %s: %v\n%s", req.SaleId, r, debug.Stack())
			res, err = nil, domain.NewError(http.StatusInternalServerError, fmt.Sprintf("panic: %v", r))
		}
	}()

	// Lock sale to prevent concurrent modifications
	sale, err := s.GetSaleByIdWithLocking(ctx, tx, req.SaleId)
	if err != nil {
		_ = tx.Rollback()
		return nil, err
	}

	// Check sale finish stages
	if utils.In(sale.Stage, constants.FinishedSaleStages...) {
		_ = tx.Rollback()
		return nil, domain.SaleIsClosedError
	}

	// Shu sotuv uchun parallel /final yoki /epos-result bo'lsa — 409 (ikki marta to'lov yo'q)
	if sale.SaleType != constants.SaleTypeReturn {
		if err := s.lockSalePayment(ctx, tx, sale.Id); err != nil {
			_ = tx.Rollback()
			return nil, err
		}
	}

	// Epos response error
	if req.Error {
		// Har bir EPOS xatosi saqlanadi (qayta urinishlar ham) — avval faqat birinchisi
		// (stage < 5) yozilardi va keyingi urinishlarning sababi ko'rinmasdi.
		// status=0: fiskal ma'lumot faqat status=1 qatordan olinadi (getFiscalDataBySaleId) —
		// xato qatori muvaffaqiyatli chekni hech qachon "yopib" qo'ymasligi kerak.
		req.Status = 0
		err = s.SaveEposResponse(ctx, req)
		if err != nil {
			_ = tx.Rollback()
			return nil, err
		}

		// Stage faqat chek hali yuborilmagan bo'lsa 5 ga o'tadi (oldingidek)
		if sale.Stage < constants.SaleStageOfdCancelled {
			updates := map[string]any{
				"stage":      constants.SaleStageOfdCancelled,
				"updated_at": time.Now(),
			}

			err = s.updateSaleFields(ctx, s.db, sale.Id, updates)
			if err != nil {
				_ = tx.Rollback()
				return nil, err
			}
		}

		if err = tx.Commit().Error; err != nil {
			s.log.Errorf("could not commit epos_result first transaction: %v", err)
			return nil, domain.InternalServerError
		}

		return sale, nil
	}

	// get cart_items sum by saleId
	itemsSum, err := s.cartItemsSumBySaleId(ctx, tx, sale.Id)
	if err != nil {
		_ = tx.Rollback()
		return nil, err
	}

	// validate sale total_amount and cart_items total_price sum:
	if sale.SaleType == constants.SaleTypeReturn {
		if sale.TotalAmount*(-1) != itemsSum {
			err = s.SaveEposResponse(ctx, req)
			if err != nil {
				_ = tx.Rollback()
				return nil, err
			}
			_ = tx.Rollback()
			return nil, domain.InvalidSaleAmount
		}
	} else {
		if sale.TotalAmount != itemsSum {
			err = s.SaveEposResponse(ctx, req)
			if err != nil {
				_ = tx.Rollback()
				return nil, err
			}
			_ = tx.Rollback()
			return nil, domain.InvalidSaleAmount
		}
	}

	// Decode Fiscal Data
	fiscal, err := s.DecodeFiscalData(responseDataStr)
	if err != nil {
		_ = tx.Rollback()
		return nil, err
	}

	isOnlineOrder := sale.ServiceType == constants.ServiceTypeUzum || sale.ServiceType == constants.ServiceTypeNoor

	// Fiskal ma'lumot (chek) bu sotuv uchun allaqachon saqlanganmi.
	// Eski oqim: stage >= 6 — saqlangan. Yangi oqim (PAYMENT_BEFORE_OFD): to'lov /final da o'tadi,
	// sotuv stage 7/8 da bo'ladi, chek esa hali yuborilmagan — fiscal_sign bo'yicha aniqlanadi.
	entryStage := sale.Stage
	fiscalSaved := sale.Stage >= constants.SaleStageOfdSent
	if sale.Stage == constants.SaleStagePayWaiting || sale.Stage == constants.SaleStagePayFinished {
		var savedSign string
		if err := tx.WithContext(ctx).Raw(
			`SELECT COALESCE(fiscal_sign, '') FROM sales WHERE id = ?`, sale.Id,
		).Scan(&savedSign).Error; err != nil {
			s.log.Errorf("could not get fiscal_sign for sale %s: %v", sale.Id, err)
			_ = tx.Rollback()
			return nil, domain.InternalServerError
		}
		fiscalSaved = savedSign != ""
	}

	// So'rovdagi fiskal belgi faqat chek hali saqlanmagan bo'lsa majburiy.
	// Saqlangan bo'lsa fiskal ma'lumot epos_responses dan olinadi (pastdagi else tarmog'i).
	if !fiscalSaved && fiscal.FiscalSign == "" && !isOnlineOrder {
		_ = tx.Rollback()
		return nil, domain.FiscalSignRequiredError
	}

	if sale.SaleType == constants.SaleTypeReturn {
		res, err := s.EposResultReturn(ctx, tx, req, sale, fiscal, user)
		if err != nil {
			_ = tx.Rollback()
			return nil, err
		}
		// Commit transaction
		if err = tx.Commit().Error; err != nil {
			s.log.Errorf("could not commit epos-result-return transaction: %v", err)
			return nil, domain.InternalServerError
		}

		go s.updateStocksAfterReturnSaleFinished(sale.Id)

		return res, nil

	}

	updates := map[string]any{}

	// Shu so'rovda soliqqa yuborilgan deb belgilangan maydonlar (stage=6, fiscal_sign, ...).
	// Onlayn to'lov xato bersa tranzaksiya rollback bo'ladi, lekin chek soliqqa allaqachon
	// ketgan — shu maydonlar alohida saqlanadi, qayta urinishda chek ikkinchi marta ketmaydi.
	var ofdSentUpdates map[string]any

	if !fiscalSaved {
		req.Status = 1
		err = s.SaveEposResponse(ctx, req)
		if err != nil {
			_ = tx.Rollback()
			return nil, err
		}

		// Stage pasaytirilmaydi: yangi oqimda sotuv 7/8 da keladi (to'lov allaqachon /final da)
		if sale.Stage < constants.SaleStageOfdSent {
			updates["stage"] = constants.SaleStageOfdSent
		}
		updates["fiscal_sign"] = fiscal.FiscalSign
		updates["check_url"] = fiscal.QrCodeUrl
		updates["is_sent_to_tax"] = fiscal.FiscalSign != ""
		updates["updated_at"] = time.Now()

		// Save fiscal data immediately within transaction
		err = s.updateSaleFields(ctx, tx, sale.Id, updates)
		if err != nil {
			_ = tx.Rollback()
			return nil, err
		}

		// Update sale object for next stages
		if sale.Stage < constants.SaleStageOfdSent {
			sale.Stage = constants.SaleStageOfdSent
		}

		// Clear updates for next stages
		ofdSentUpdates = updates
		updates = map[string]any{}

	} else {
		// Chek soliqqa allaqachon yuborilgan (oldingi urinishda onlayn to'lov o'tmagan):
		// frontend EPOS javobini qayta yubormaydi, fiskal ma'lumot epos_responses dan olinadi.
		fiscal, err = s.getFiscalDataBySaleId(ctx, sale.Id)
		if err != nil {
			_ = tx.Rollback()
			return nil, err
		}
		if fiscal.FiscalSign == "" && !isOnlineOrder {
			_ = tx.Rollback()
			return nil, domain.FiscalSignRequiredError
		}
	}

	// Yangi oqim: to'lov natijasi noma'lum (stage=7) — chek saqlandi, lekin qayta to'lanmaydi
	// (aks holda mijozdan ikki marta yechiladi). Holat /final orqali tekshiriladi.
	if sale.Stage == constants.SaleStagePayWaiting {
		if err = tx.Commit().Error; err != nil {
			s.log.Errorf("could not commit epos-result for pending payment sale %s: %v", sale.Id, err)
			return nil, domain.InternalServerError
		}
		return nil, domain.NewError(http.StatusAccepted, "payment.pending")
	}

	// Stage 2: Handle Payment (stages 7-8)
	if sale.Stage < constants.SaleStagePayFinished {
		payCtx, cancel := context.WithTimeout(context.Background(), constants.DefaultContextTimeout)
		defer cancel()
		_, err = s.Payment(payCtx, tx, sale, &fiscal)
		if err != nil {
			_ = tx.Rollback()
			// Onlayn to'lov (Payme/Click/Alif) o'tmadi, lekin chek soliqqa yuborilgan:
			// stage=6 va fiskal ma'lumotni tranzaksiyadan tashqarida saqlab qo'yamiz.
			// Frontend to'lov turini almashtirib qayta yuborganda EPOS'ga bormaydi.
			if ofdSentUpdates != nil {
				if saveErr := s.updateSaleFields(ctx, s.db, sale.Id, ofdSentUpdates); saveErr != nil {
					s.log.Errorf("could not persist ofd_sent stage after payment failure for sale %s: %v", sale.Id, saveErr)
				}
			}
			return nil, err
		}
		updates["stage"] = constants.SaleStagePayFinished
		updates["updated_at"] = time.Now()
	} else {
		s.log.Infof("Payment already processed for sale %s, skipping", sale.Id)
	}

	// Stage 3: Handle Inventory (stage 9)
	if sale.Stage < constants.SaleStageFinished {
		// get customer if loyalty card added to sale
		if sale.CashBack > 0 && sale.CustomerId != "" {
			customer, err := s.GetCustomerById(ctx, tx, sale.CustomerId)
			if err != nil {
				_ = tx.Rollback()
				return nil, err
			}
			sale.Customer = customer
		}

		err = s.ApplySaleInventoryUpdate(ctx, tx, sale, "")
		if err != nil {
			_ = tx.Rollback()
			return nil, err
		}
		updates["stage"] = constants.SaleStageFinished
		// Attach the employee who actually closed the check (from the bearer token).
		// The sale row can belong to another employee (shift handover, draft,
		// accepted online sale), so it is rebound at the moment it is finished.
		updates["employee_id"] = user.UserId
		updates["updated_at"] = time.Now()
		updates["completed_at"] = time.Now()
	} else {
		s.log.Infof("Inventory already applied for sale %s, skipping", sale.Id)
	}

	if sale.ServiceType == constants.ServiceTypeNoor || sale.ServiceType == constants.ServiceTypeUzum {
		updates["online_status"] = constants.SaleOnlineStageCompleted
	}

	if len(updates) > 0 {
		err = s.updateSaleFields(ctx, tx, req.SaleId, updates)
		if err != nil {
			_ = tx.Rollback()
			return nil, err
		}
	}

	// Create new sale for next operation
	res, err = s.CreateSale(ctx, tx, &domain.SaleRequest{
		EmployeeId:         user.UserId,
		StoreId:            sale.StoreId,
		CashBoxOperationId: sale.CashBoxOperationId,
		CashboxId:          sale.CashboxId,
	})
	if err != nil {
		_ = tx.Rollback()
		return nil, err
	}

	// Commit transaction
	if err = tx.Commit().Error; err != nil {
		s.log.Errorf("could not commit epos-result transaction: %v", err)
		return nil, domain.InternalServerError
	}

	if updates["stage"] == constants.SaleStageFinished {
		s.setStoreFirstSaleAt(ctx, sale.Id)
		// go s.CreateProductMovementsForSale(sale)
		go s.updateStocksAfterSaleFinished(sale.Id)

		if sale.ServiceType == constants.ServiceTypeNoor {
			go s.SendNoorOrderCompleted(sale.Id)
		}
	}

	// Yagona QR (UzQR): fiskal chek havolasi to'lovga biriktiriladi (UzQR orqali to'lanmagan bo'lsa — no-op)
	if sale.UnifiedQr > 0 {
		go s.SendUzqrReceiptsForSale(sale.Id, fiscal.QrCodeUrl)
	}

	// Yangi oqim: to'lov /final da (fiskal ma'lumotsiz) o'tgan — Payme chekiga fiskal ma'lumot
	// endi yuboriladi. Eski oqimda buni CreateReceiptAndPay o'zi qiladi.
	if entryStage == constants.SaleStagePayFinished {
		s.sendPaymeFiscalAsync(*sale, fiscal)
	}

	return res, nil
}

func (s *Services) EposResultReturn(
	ctx context.Context,
	tx *gorm.DB,
	req *domain.EposResponseRequest,
	sale *domain.Sale,
	fiscal domain.FiscalData,
	user *domain.EmployeeClaims,
) (*domain.Sale, error) {
	updates := map[string]any{}

	var err error
	if sale.Stage < constants.SaleStageOfdSent {
		req.Status = 1
		err = s.SaveEposResponse(ctx, req)
		if err != nil {
			_ = tx.Rollback()
			return nil, err
		}

		updates["stage"] = constants.SaleStageOfdSent
		updates["fiscal_sign"] = fiscal.FiscalSign
		updates["check_url"] = fiscal.QrCodeUrl
		updates["is_sent_to_tax"] = true
		updates["updated_at"] = time.Now()

		// Save fiscal data immediately within transaction
		err = s.updateSaleFields(ctx, tx, sale.Id, updates)
		if err != nil {
			return nil, err
		}

		// Update sale object for next stages
		sale.Stage = constants.SaleStageOfdSent

		// Clear updates for next stages
		updates = map[string]any{}

	} else {
		fiscal, err = s.getFiscalDataBySaleId(ctx, sale.Id)
		if err != nil {
			return nil, err
		}
	}

	// Stage 2: Handle Payment (stages 7-8)
	if sale.Stage < constants.SaleStagePayFinished {
		// err = s.ProcessRefund(ctx, tx, sale, req)
		// if err != nil {
		// 	_ = tx.Rollback()
		// 	return nil, err
		// }
		updates["stage"] = constants.SaleStagePayFinished
		updates["updated_at"] = time.Now()
	} else {
		s.log.Infof("Payment already processed for sale %s, skipping", sale.Id)
	}

	// Stage 3: Handle Inventory (stage 9)
	if sale.Stage != constants.SaleStageReturnedFinish {
		// Reverse inventory (add back to stock)
		err = s.ReverseInventoryUpdate(ctx, tx, sale)
		if err != nil {
			return nil, err
		}
		updates["is_returned"] = true
		updates["stage"] = constants.SaleStageReturnedFinish
		// Attach the employee who actually closed the return (from the bearer token).
		updates["employee_id"] = user.UserId
		updates["updated_at"] = time.Now()
		updates["completed_at"] = time.Now()
	} else {
		s.log.Infof("Inventory already applied for sale %s, skipping", sale.Id)
	}

	if len(updates) > 0 {
		err = s.updateSaleFields(ctx, tx, req.SaleId, updates)
		if err != nil {
			return nil, err
		}
		_, err = s.updateSaleField(ctx, tx, "is_returned", true, sale.ParentId)
		if err != nil {
			return nil, err
		}
	}

	// Create new sale for next operation
	res, err := s.CreateSale(ctx, tx, &domain.SaleRequest{
		EmployeeId:         user.UserId,
		StoreId:            sale.StoreId,
		CashBoxOperationId: sale.CashBoxOperationId,
		CashboxId:          sale.CashboxId,
	})
	if err != nil {
		return nil, err
	}

	return res, nil
}

func (s *Services) validateSaleProductQuantity(ctx context.Context, tx *gorm.DB, sale *domain.Sale) error {
	var cartItemsWithProducts []domain.CartItemWithProduct
	err := tx.WithContext(ctx).
		Table("cart_items ci").
		Select(
			"ci.id",
			"ci.sale_id",
			"ci.store_product_id",
			"ci.employee_id",
			"ci.unit_quantity",
			"ci.reserved_unit_quantity",
			"sp.unit_quantity as sp_unit_quantity",
			"p.id AS product_id",
			"p.unit_per_pack",
			"p.name AS product_name",
			"pb.bonus_amount",
		).
		Joins("JOIN store_products sp ON sp.id = ci.store_product_id").
		Joins("JOIN products p ON sp.product_id = p.id").
		Joins("LEFT JOIN product_bonuses pb ON p.id = pb.product_id").
		Where("ci.sale_id = ?", sale.Id).
		Find(&cartItemsWithProducts).Error

	if err != nil {
		s.log.Errorf("could not get cart_items with products: %v", err)
		return domain.InternalServerError
	}
	insufficientProducts := map[string]any{}
	for _, item := range cartItemsWithProducts {
		// reserved part was already taken from store_products when the order was created
		if item.UnitQuantity-item.ReservedUnitQuantity > item.StoreProductUnitQuantity {
			insufficientProducts = map[string]any{
				"required_quantity":  item.UnitQuantity,
				"available_quantity": item.StoreProductUnitQuantity,
				"product_id":         item.ProductId,
				"name":               item.ProductName,
			}
		}
	}

	if len(insufficientProducts) > 0 {
		return domain.NewNotAdditionError(http.StatusConflict, insufficientProducts)
	}

	return nil
}

func (s *Services) ApplySaleInventoryUpdate(ctx context.Context, tx *gorm.DB, sale *domain.Sale, loyaltyCardBarcode string) error {
	var cartItemsWithProducts []domain.CartItemWithProduct
	err := tx.WithContext(ctx).
		Table("cart_items ci").
		Select(
			"ci.id",
			"ci.sale_id",
			"ci.store_product_id",
			"ci.employee_id",
			"ci.unit_quantity",
			"ci.reserved_unit_quantity",
			"sp.unit_quantity as sp_unit_quantity",
			"p.id AS product_id",
			"p.unit_per_pack",
			"pb.bonus_amount",
			"pb.start_date AS bonus_start_date",
			"pb.end_date AS bonus_end_date",
		).
		Joins("JOIN store_products sp ON sp.id = ci.store_product_id").
		Joins("JOIN products p ON sp.product_id = p.id").
		Joins("LEFT JOIN product_bonuses pb ON p.id = pb.product_id").
		Where("ci.sale_id = ?", sale.Id).
		Find(&cartItemsWithProducts).Error

	if err != nil {
		s.log.Errorf("could not get cart_items with products: %v", err)
		return domain.InternalServerError
	}

	for _, item := range cartItemsWithProducts {
		if item.UnitQuantity-item.ReservedUnitQuantity > item.StoreProductUnitQuantity {
			s.log.Warnf("Product not enough cart_item(%s) -> %d, store_product(%s) -> %d", item.Id, item.UnitQuantity, item.StoreProductId, item.StoreProductUnitQuantity)
			return domain.NotEnoughProductError
		}
	}

	// the reserved part (uzum order) is already taken, only the rest is taken now
	query := `
	UPDATE store_products sp
	SET unit_quantity = sp.unit_quantity - (ci.unit_quantity - ci.reserved_unit_quantity), updated_at = NOW()
	FROM cart_items ci
	WHERE sp.id = ci.store_product_id 
	AND ci.sale_id = ?;
	`

	qb := tx.WithContext(ctx).Exec(query, sale.Id)

	if qb.Error != nil {
		s.log.Errorf("could not update store_product unit_quantity: %v", qb.Error)
		return domain.InternalServerError
	}

	// sold: nothing is reserved anymore, a later return gives back the whole unit_quantity
	err = tx.WithContext(ctx).
		Exec("UPDATE cart_items SET reserved_unit_quantity = 0 WHERE sale_id = ? AND reserved_unit_quantity <> 0", sale.Id).Error
	if err != nil {
		s.log.Errorf("could not reset cart_items reserved_unit_quantity: %v", err)
		return domain.InternalServerError
	}

	if err = s.ApplyMarkingUnitSale(ctx, tx, sale.Id); err != nil {
		return err
	}

	go s.AddSaleBonuses(sale, cartItemsWithProducts, loyaltyCardBarcode)

	return nil
}

// reserveOnlineSaleStock takes the online order's cart_items from store_products
// by store_product_id right when the order is created. The update is conditional,
// so two orders can not take the same last packs.
func (s *Services) reserveOnlineSaleStock(ctx context.Context, tx *gorm.DB, saleId string) error {
	var needed int64
	err := tx.WithContext(ctx).
		Raw("SELECT COUNT(DISTINCT store_product_id) FROM cart_items WHERE sale_id = ? AND unit_quantity > 0", saleId).
		Scan(&needed).Error
	if err != nil {
		s.log.Errorf("could not count online sale store products: %v", err)
		return domain.InternalServerError
	}

	qb := tx.WithContext(ctx).Exec(`
	UPDATE store_products sp
	SET unit_quantity = sp.unit_quantity - r.qty, updated_at = NOW()
	FROM (
		SELECT store_product_id, SUM(unit_quantity) AS qty
		FROM cart_items
		WHERE sale_id = ? AND unit_quantity > 0
		GROUP BY store_product_id
	) r
	WHERE sp.id = r.store_product_id
	  AND sp.unit_quantity >= r.qty`, saleId)
	if qb.Error != nil {
		s.log.Errorf("could not reserve online sale stock: %v", qb.Error)
		return domain.InternalServerError
	}
	if qb.RowsAffected != needed {
		s.log.Warnf("online sale %s: not enough stock to reserve (%d of %d store products)", saleId, qb.RowsAffected, needed)
		return domain.NotEnoughProductError
	}

	err = tx.WithContext(ctx).
		Exec("UPDATE cart_items SET reserved_unit_quantity = unit_quantity WHERE sale_id = ? AND unit_quantity > 0", saleId).Error
	if err != nil {
		s.log.Errorf("could not mark online sale cart_items reserved: %v", err)
		return domain.InternalServerError
	}

	return nil
}

// releaseReservedStock gives the reserved quantity back to store_products by
// store_product_id and clears it, so a repeated call gives back nothing.
// cartItemIds limits it to those cart_items, empty means the whole sale.
func (s *Services) releaseReservedStock(ctx context.Context, tx *gorm.DB, saleId string, cartItemIds []string) error {
	filter, args := "sale_id = ?", []any{saleId}
	if len(cartItemIds) > 0 {
		filter, args = "id IN (?)", []any{cartItemIds}
	}

	err := tx.WithContext(ctx).Exec(`
	UPDATE store_products sp
	SET unit_quantity = sp.unit_quantity + r.qty, updated_at = NOW()
	FROM (
		SELECT store_product_id, SUM(reserved_unit_quantity) AS qty
		FROM cart_items
		WHERE `+filter+` AND reserved_unit_quantity > 0
		GROUP BY store_product_id
	) r
	WHERE sp.id = r.store_product_id`, args...).Error
	if err != nil {
		s.log.Errorf("could not release reserved stock: %v", err)
		return domain.InternalServerError
	}

	err = tx.WithContext(ctx).
		Exec("UPDATE cart_items SET reserved_unit_quantity = 0 WHERE "+filter+" AND reserved_unit_quantity > 0", args...).Error
	if err != nil {
		s.log.Errorf("could not clear cart_items reserved_unit_quantity: %v", err)
		return domain.InternalServerError
	}

	return nil
}

func (s *Services) ReverseInventoryUpdate(ctx context.Context, tx *gorm.DB, sale *domain.Sale) error {

	query := `
	UPDATE store_products sp
	SET unit_quantity = sp.unit_quantity + ci.unit_quantity, updated_at = NOW()
	FROM cart_items ci
	WHERE sp.id = ci.store_product_id 
	AND ci.sale_id = ?;
	`

	qb := tx.WithContext(ctx).Exec(query, sale.Id)

	if qb.Error != nil {
		s.log.Errorf("could not update store_product unit_quantity: %v", qb.Error)
		return domain.InternalServerError
	}

	if err := s.ReverseMarkingUnitSale(ctx, tx, sale.Id); err != nil {
		return err
	}

	go s.RemoveBonusBySaleId(sale.Id)

	return nil
}

// amountsEqual: so'm summalari tiyin aniqligida teng. To'lov turlari float64 da qo'shilganda
// qoldiq paydo bo'ladi (73000 + 84453.33 = 157453.33000000002) — u farq hisoblanmaydi,
// 1 tiyinlik haqiqiy farq esa baribir farq.
func amountsEqual(a, b float64) bool {
	return math.Round(a*100) == math.Round(b*100)
}

func (s *Services) matchingPaymentTypeSum(ctx context.Context, tx *gorm.DB, req *domain.FinalSale, balance float64) (*domain.FinalSale, error) {
	var sum float64
	for _, item := range req.PaymentTypes {
		sum += item.Amount - item.ReturnAmount
		if item.Type == constants.PaymentTypeCash {
			req.Cash = item.Amount - item.ReturnAmount
			req.ReturnAmount = item.ReturnAmount
		} else if item.Type == constants.PaymentTypeCard && item.AppType == constants.PaymentTypeHumo {
			req.Humo = item.Amount
		} else if item.Type == constants.PaymentTypeCard && item.AppType == constants.PaymentTypeUzcard {
			req.Uzcard = item.Amount
		} else if item.Type == constants.PaymentTypeApp && item.AppType == constants.PaymentTypeClick {
			req.Click = item.Amount
			req.OtpCode = item.OtpData
		} else if item.Type == constants.PaymentTypeApp && item.AppType == constants.PaymentTypePayme {
			req.Payme = item.Amount
			req.OtpCode = item.OtpData
		} else if item.Type == constants.PaymentTypeApp && item.AppType == constants.PaymentTypeAlif {
			req.Alif = item.Amount
			req.OtpCode = item.OtpData
		} else if item.Type == constants.PaymentTypeApp && item.AppType == constants.PaymentTypeUzum {
			req.Uzum = item.Amount
			req.OtpCode = item.OtpData
		} else if item.Type == constants.PaymentTypeCard && (strings.EqualFold(item.AppType, constants.PaymentTypeYagonaQr) || item.AppType == constants.PaymentTypeUnifiedQr) {
			req.UnifiedQr = item.Amount
		} else if item.Type == constants.PaymentTypeOnlineOrder && item.AppType == constants.PaymentTypeUzumTezkor {
			req.UzumTezKor = item.Amount
			req.OtpCode = item.OtpData
		} else if item.Type == constants.PaymentTypeOnlineOrder && item.AppType == constants.PaymentTypeNoor {
			req.Noor = item.Amount
		} else if item.Type == constants.PaymentTypeLoyaltyCard {
			if item.Amount > balance {
				s.log.Warnf("Payment for balance is higher! Balance: %.2f, Amount: %.2f", balance, item.Amount)
				return req, domain.InvalidSaleAmount
			}
			req.LoyaltyCard = item.Amount
		} else {
			return req, domain.InvalidPaymentTypeError
		}
	}
	// get cart item sum
	cartItemSum, err := s.cartItemsSumBySaleId(ctx, tx, req.SaleId)
	if err != nil {
		return req, err
	}
	if !amountsEqual(sum, cartItemSum) || !amountsEqual(req.TotalAmount, cartItemSum) || !amountsEqual(req.TotalAmount, sum) {
		s.log.Warn("cartItemSum: %v, paymentTypeSum: %v, req.TotalAmount: %v", cartItemSum, sum, req.TotalAmount)
		return req, domain.InvalidSaleAmount
	}

	return req, nil
}

func (s *Services) AddSaleBonuses(sale *domain.Sale, req []domain.CartItemWithProduct, loyaltyCardBarcode string) {
	ctx, cancel := context.WithTimeout(context.Background(), constants.DefaultContextTimeout)
	defer cancel()
	var bonuses []domain.EmployeeBonusRequest
	now := time.Now().Add(time.Hour * 5)
	for _, item := range req {
		// Treat end date as inclusive (entire day) by checking if now is before the day after
		if item.BonusAmount > 0 && now.After(*item.BonusStartDate) && !now.After(item.BonusEndDate.AddDate(0, 0, 1)) {
			bonuses = append(bonuses, domain.EmployeeBonusRequest{
				EmployeeId:         item.EmployeeId,
				SaleId:             item.SaleId,
				ProductId:          item.ProductId,
				BonusAmount:        (item.BonusAmount / float64(item.UnitPerPack)) * float64(item.UnitQuantity),
				Quantity:           item.UnitQuantity / item.UnitPerPack,
				UnitQuantity:       item.UnitQuantity % item.UnitPerPack,
				CashboxOperationId: sale.CashBoxOperationId,
			})
		}
	}

	if len(bonuses) > 0 {
		err := s.db.WithContext(ctx).Table("employee_bonus").Create(&bonuses).Error
		if err != nil {
			s.log.Errorf("could not create employee_bonus: %v", err)
			return
		}
	}
	// add cashback to customer balance
	if sale.CashBack > 0 || loyaltyCardBarcode != "" {
		var state customerBalanceState
		qb := s.db.Raw(`
		UPDATE customers SET balance = balance + ? WHERE id = ?
		RETURNING balance, loyalty_card_percent`, sale.CashBack, sale.CustomerId).Scan(&state)
		if qb.Error != nil {
			s.log.Errorf("could not update customer balance: %v", qb.Error)
			return
		}

		// save loyalty card "in" transaction with old/new balance
		if qb.RowsAffected > 0 && sale.CashBack > 0 {
			s.createLoyaltyCardTransaction(ctx, &domain.LoyaltyCardTransaction{
				SaleId:           sale.Id,
				CustomerId:       sale.CustomerId,
				Type:             constants.LoyaltyCardTransactionIn,
				Percent:          state.LoyaltyCardPercent,
				OldBalanceAmount: state.Balance - sale.CashBack,
				BonusInAmount:    sale.CashBack,
				NewBalanceAmount: state.Balance,
			})
		}
	}

	// deduct from loyalty card balance
	if sale.LoyaltyCard > 0 && sale.CustomerId != "" {
		var state customerBalanceState
		qb := s.db.Raw(`
		UPDATE customers SET balance = balance - ?, spending_from_balance = spending_from_balance + ? WHERE id = ?
		RETURNING balance, loyalty_card_percent`,
			sale.LoyaltyCard, sale.LoyaltyCard, sale.CustomerId,
		).Scan(&state)
		if qb.Error != nil {
			s.log.Errorf("could not deduct from customer balance: %v", qb.Error)
			return
		}

		// save loyalty card "out" transaction with old/new balance
		if qb.RowsAffected > 0 {
			s.createLoyaltyCardTransaction(ctx, &domain.LoyaltyCardTransaction{
				SaleId:           sale.Id,
				CustomerId:       sale.CustomerId,
				Type:             constants.LoyaltyCardTransactionOut,
				Percent:          state.LoyaltyCardPercent,
				OldBalanceAmount: state.Balance + sale.LoyaltyCard,
				BonusOutAmount:   sale.LoyaltyCard,
				NewBalanceAmount: state.Balance,
			})
		}
	}

	// update customer's daily sale counter, resets when the calendar day changes
	if sale.CustomerId != "" {
		err := s.db.Exec(`
		UPDATE customers
		SET
			today_sales_count = CASE
				WHEN today_first_sale_at IS NULL OR today_first_sale_at::date <> CURRENT_DATE THEN 1
				ELSE today_sales_count + 1
			END,
			today_first_sale_at = CASE
				WHEN today_first_sale_at IS NULL OR today_first_sale_at::date <> CURRENT_DATE THEN NOW()
				ELSE today_first_sale_at
			END
		WHERE id = ?`, sale.CustomerId).Error
		if err != nil {
			s.log.Errorf("could not update customer daily sale stats: %v", err)
			return
		}
	}
}

func (s *Services) RemoveBonusBySaleId(saleId string) {
	err := s.db.Exec("DELETE FROM employee_bonus WHERE sale_id = ?", saleId).Error
	if err != nil {
		s.log.Errorf("could not remove employee_bonus in sale(%s) %v", saleId, err)
		return
	}
}

func (s *Services) AttachDiscountCardToSale(ctx context.Context, req *domain.AddDiscountCard) (*domain.SaleCustomerDiscount, error) {
	// get discount card info by barcode
	discountPercent, err := s.GetDiscountCardByBarcode(ctx, req.Barcode)
	if err != nil {
		return nil, err
	}

	// Lock sale to prevent concurrent modifications
	_, err = s.GetSaleById(ctx, req.SaleId)
	if err != nil {
		return nil, err
	}

	// start transcation
	tx := s.db.Begin()
	defer func() {
		if r := recover(); r != nil {
			_ = tx.Rollback()
		}
	}()

	req.Percent = discountPercent

	// create new customer_discounts
	customerDiscount, err := s.CreateSaleCustomerDiscount(ctx, tx, req)
	if err != nil {
		_ = tx.Rollback()
		return nil, err
	}

	// update cart_items discount amount with total_price
	err = s.updateCartItemDiscountValue(ctx, tx, discountPercent, req.SaleId)
	if err != nil {
		_ = tx.Rollback()
		return nil, err
	}

	// set customer_id to sale
	_, err = s.updateSaleField(ctx, tx, "customer_id", req.CustomerId, req.SaleId)
	if err != nil {
		_ = tx.Rollback()
		return nil, err
	}

	// commit transcation
	if err = tx.Commit().Error; err != nil {
		s.log.Errorf("could not commit attach discount transaction: %v", err)
		return nil, domain.InternalServerError
	}

	return customerDiscount, nil

}

// accept sale from the cashier
func (s *Services) AcceptOnlineSale(ctx context.Context, req *domain.ConfirmOnlineSaleRequest) (*domain.OnlineSaleDto, error) {
	operation, err := s.GetOpenCashboxOperationByEmployeeId(ctx, req.EmployeeId)
	if err != nil {
		return nil, err
	}

	// start transaction
	tx := s.db.Begin()
	defer func() {
		if r := recover(); r != nil {
			_ = tx.Rollback()
		}
	}()

	sale, err := s.GetOnlineSaleById(ctx, tx, req.SaleId)
	if err != nil {
		_ = tx.Rollback()
		s.log.Errorf("could not get sale on accepting online sale: %v", err)
		return nil, err
	}

	// Noor already cancelled it (no answer in 5 minutes or the customer cancelled)
	if sale.OnlineStatus == constants.SaleOnlineStageCanceled {
		_ = tx.Rollback()
		return nil, domain.OnlineOrderCanceledError
	}

	// check before accepted
	if sale.OnlineStatus != constants.SaleOnlineStageNew && sale.Stage != constants.SaleStageNew {
		_ = tx.Rollback()
		return nil, domain.AlreadyAcceptedError
	}

	// accepted online sale
	err = tx.WithContext(ctx).
		Exec(`
	UPDATE sales
	SET
		employee_id = ?,
		cash_box_operation_id = ?,
		cashbox_id = ?,
		online_status = ?,
		stage = ?
	WHERE id = ?`,
			req.EmployeeId,
			operation.Id,
			operation.CashBoxId,
			constants.SaleOnlineStagePending,
			constants.SaleStagePending,
			req.SaleId,
		).Error

	if err != nil {
		_ = tx.Rollback()
		s.log.Errorf("could not update online sale: %v", err)
		return nil, domain.InternalServerError
	}

	if sale.ServiceType == constants.ServiceTypeNoor {
		err = s.SendNoorOrderStatus(ctx, &domain.NoorOrderStatusRequest{
			ExternalId: sale.ExternalId,
			OrderId:    sale.SaleNumber,
			Status:     constants.NoorOrderStatusAccepted,
		})
		if err != nil {
			_ = tx.Rollback()
			return nil, err
		}
	}

	// complete transaction
	if err := tx.Commit().Error; err != nil {
		s.log.Errorf("could not commit accept online sale transaction: %v", err)
		return nil, domain.InternalServerError
	}

	return sale, nil
}

// cancel online sale by admin, no cashbox shift needed
func (s *Services) CancelOnlineSale(ctx context.Context, req *domain.CancelOnlineSaleRequest) error {
	// start transaction
	tx := s.db.Begin()
	defer func() {
		if r := recover(); r != nil {
			_ = tx.Rollback()
		}
	}()

	sale, err := s.GetOnlineSaleById(ctx, tx, req.SaleId)
	if err != nil {
		_ = tx.Rollback()
		s.log.Errorf("could not get sale on accepting online sale: %v", err)
		return err
	}

	if sale.OnlineStatus == constants.SaleOnlineStageCanceled {
		_ = tx.Rollback()
		return domain.OnlineOrderCanceledError
	}

	// eats_id must belong to this sale
	eatsId := strings.TrimSpace(req.EatsId)
	if eatsId != "" && sale.VendorOrderId != "" && eatsId != sale.VendorOrderId {
		_ = tx.Rollback()
		return domain.InvalidRequestBodyError
	}
	if sale.VendorOrderId == "" {
		sale.VendorOrderId = eatsId
	}

	reason := strings.TrimSpace(req.Reason)

	// uzum: same as the uzum DELETE /order, crm only, a finished order gets its inventory back
	if sale.ServiceType == constants.ServiceTypeUzum {
		_ = tx.Rollback()

		var uzumSale domain.Sale
		err = s.db.WithContext(ctx).Take(&uzumSale, "id = ?", sale.Id).Error
		if err != nil {
			s.log.Errorf("could not get uzum sale %s for cancel: %v", sale.Id, err)
			return domain.InternalServerError
		}

		if err = s.cancelUzumSale(ctx, &uzumSale, reason, req.EmployeeId); err != nil {
			return domain.InternalServerError
		}
		return nil
	}

	if utils.In(sale.Stage, constants.FinishedSaleStages...) {
		_ = tx.Rollback()
		return domain.AlreadyCompletedError
	}

	err = tx.WithContext(ctx).
		Exec(`
	UPDATE sales
	SET
		employee_id = COALESCE(NULLIF(?, '')::uuid, employee_id),
		client_comment = `+cancelReasonCommentSql+`,
		online_status = ?,
		stage = ?
	WHERE id = ?`,
			req.EmployeeId,
			reason, reason,
			constants.SaleOnlineStageCanceled,
			constants.SaleStagePending,
			req.SaleId,
		).Error

	if err != nil {
		_ = tx.Rollback()
		s.log.Errorf("could not update online sale: %v", err)
		return domain.InternalServerError
	}

	if sale.ServiceType == constants.ServiceTypeNoor {
		err = s.SendNoorOrderStatus(ctx, &domain.NoorOrderStatusRequest{
			ExternalId: sale.ExternalId,
			OrderId:    sale.SaleNumber,
			Status:     constants.NoorOrderStatusRejected,
			Reason:     reason,
		})
		if err != nil {
			_ = tx.Rollback()
			return err
		}
	}

	// commit transaction
	if err = tx.Commit().Error; err != nil {
		s.log.Errorf("could not commit cancel online sale transaction: %v", err)
		return domain.InternalServerError
	}

	// admin cancelled: let the store's cashier know
	s.NotifyOnlineOrderCancel(sale.StoreId, sale.SaleNumber)

	return nil
}

func (s *Services) ReturnStatusPending(ctx context.Context, tx *gorm.DB, sale *domain.Sale) error {
	// build query for update sale status to return
	query := `
	UPDATE sales
	SET
		total_amount = 0,
		total_discount = 0,
		status = ?, completed_at = NULL, updated_at = NOW()
	WHERE id = ?;
	`
	// complete the query
	err := tx.WithContext(ctx).Exec(query, constants.GeneralStatusPending, sale.Id).Error
	if err != nil {
		s.log.Warn("ERROR on update sale to returned: %v", err)
		return err
	}
	return nil
}

// setStoreFirstSaleAt — yakunlangan SALE do'konning birinchi savdosi bo'lsa,
// stores.first_sale_at ga uning created_at ini yozadi. Tranzaksiya commit
// bo'lgandan keyin chaqiriladi: xato savdoni bekor qilmaydi, faqat log'ga yoziladi.
// WHERE sharti mos kelmasa (first_sale_at allaqachon kichikroq) qator bloklanmaydi.
func (s *Services) setStoreFirstSaleAt(ctx context.Context, saleId string) {
	err := s.db.WithContext(ctx).Exec(`
		UPDATE stores st
		SET first_sale_at = sa.created_at
		FROM sales sa
		WHERE sa.id = ?
		  AND sa.sale_type = ?
		  AND st.id = sa.store_id
		  AND (st.first_sale_at IS NULL OR st.first_sale_at > sa.created_at)`,
		saleId, constants.SaleTypeSale,
	).Error
	if err != nil {
		s.log.Errorf("could not set stores.first_sale_at for sale %s: %v", saleId, err)
	}
}

func (s *Services) updateSaleFields(ctx context.Context, tx *gorm.DB, saleId string, updates map[string]any) error {
	err := tx.WithContext(ctx).Model(&domain.Sale{}).Where("id = ?", saleId).Updates(&updates).Error
	if err != nil {
		s.log.Errorf("could not update sale fields: %v", err)
		return domain.InternalServerError
	}
	return nil
}

func (s *Services) updateSaleField(ctx context.Context, tx *gorm.DB, field string, value any, saleId string) (*domain.Sale, error) {
	var sale domain.Sale

	query := fmt.Sprintf("UPDATE sales SET %s = ? WHERE id = ? RETURNING *", field)
	err := tx.WithContext(ctx).
		Raw(query, value, saleId).
		Scan(&sale).Error
	if err != nil {
		s.log.Errorf("could not update sale field %s: %v", field, err)
		return nil, domain.InternalServerError
	}
	return &sale, nil
}

func (s *Services) UpdateSalePaymentType(ctx context.Context, req *domain.ChangePaymentTypeRequest) error {

	// geting sale
	var sale domain.Sale
	err := s.db.Where("id = ?", req.SaleId).Take(&sale).Error
	if err != nil {
		s.log.Errorf("could not get sale by id: %v", err)
		return domain.InternalServerError
	}

	var getPaymentTypeAmount = func(s domain.Sale, paymentType string) float64 {
		var amount float64
		switch paymentType {
		case "cash":
			amount = s.Cash
		case "click":
			amount = s.Click
		case "humo":
			amount = s.Humo
		case "uzcard":
			amount = s.Uzcard
		case "payme":
			amount = s.Payme
		case "alif":
			amount = s.Alif
		case "unified_qr":
			amount = s.UnifiedQr
		default:
			amount = 0
		}

		return amount
	}

	var (
		fromPaymentTypeAmount = getPaymentTypeAmount(sale, req.FromPaymentType)
	)
	err = s.db.Exec(fmt.Sprintf("UPDATE sales SET %s = %f, %s = 0 where id = '%s'", req.ToPaymentType, fromPaymentTypeAmount, req.FromPaymentType, req.SaleId)).Error
	if err != nil {
		s.log.Errorf("could not update sale payment type: %v", err)
		return domain.InternalServerError
	}

	return nil
}

// cancel sale from the noor client
func (s *Services) CancelNoorOrder(ctx context.Context, saleNumber int64) error {
	var storeId string
	err := s.db.WithContext(ctx).
		Raw("UPDATE sales SET online_status = ? WHERE sale_number = ? RETURNING store_id",
			constants.SaleOnlineStageCanceled, saleNumber).Scan(&storeId).Error
	if err != nil {
		s.log.Errorf("could not update sale for canceling noor order: %v", err)
		return domain.InternalServerError
	}

	s.NotifyOnlineOrderCancel(storeId, int(saleNumber))

	return nil
}

// accept courier order from the noor client
func (s *Services) AcceptCourierNoorOrder(ctx context.Context, saleNumber int64) error {
	var storeId string
	err := s.db.WithContext(ctx).
		Raw("UPDATE sales SET online_status = ? WHERE sale_number = ? RETURNING store_id",
			constants.SaleOnlineStageWaiting, saleNumber).Scan(&storeId).Error
	if err != nil {
		s.log.Errorf("could not update sale for canceling noor order: %v", err)
		return domain.InternalServerError
	}

	s.NotifyOnlineOrderAcceptCourier(storeId, int(saleNumber))

	return nil
}

// region Get

func (s *Services) GetSaleOne(ctx context.Context, saleId string) (*domain.SaleResponse, error) {
	var tempSale struct {
		Id                 string     `gorm:"id"`
		DisplayId          int        `gorm:"display_id"`
		VendorOrderId      string     `gorm:"vendor_order_id"`
		ParentId           string     `gorm:"parent_id"`
		EmployeeId         string     `gorm:"employee_id"`
		CashBoxOperationId string     `gorm:"cash_box_operation_id"`
		CustomerId         string     `gorm:"customer_id"`
		SaleNumber         int        `gorm:"sale_number"`
		TotalDiscount      float64    `gorm:"total_discount"`
		TotalAmount        float64    `gorm:"total_amount"`
		VatSum             float64    `gorm:"vat_sum"`
		ReturnedAmount     float64    `gorm:"returned_amount"`
		Status             string     `gorm:"status"`
		Stage              int        `gorm:"stage"`
		OnlineStatus       int        `gorm:"online_status"`
		Type               string     `gorm:"type"`
		SaleType           string     `gorm:"sale_type"`
		ServiceType        string     `gorm:"service_type"`
		Cash               float64    `gorm:"cash"`
		Uzcard             float64    `gorm:"uzcard"`
		Humo               float64    `gorm:"humo"`
		Click              float64    `gorm:"click"`
		Payme              float64    `gorm:"payme"`
		Alif               float64    `gorm:"alif"`
		Uzum               float64    `gorm:"uzum"`
		UzumTezKor         float64    `gorm:"uzum_tez_kor"`
		UzumSelfPickup	   bool       `gorm:"uzum_self_pickup"`
		Noor               float64    `gorm:"noor"`
		UnifiedQr          float64    `gorm:"unified_qr"`
		LoyaltyCard        float64    `gorm:"loyalty_card"`
		IsDelivered        bool       `gorm:"is_delivered"`
		TaxFree            bool       `gorm:"tax_free"`
		FiscalSign         string     `gorm:"fiscal_sign"`
		CheckUrl           string     `gorm:"check_url"`
		OtpCode            string     `gorm:"otp_code"`
		IsSentToTax        string     `gorm:"is_sent_to_tax"`
		IsReturned         bool       `gorm:"is_returned"`
		IsCorporate        bool       `gorm:"is_corporate"`
		CashBack           float64    `gorm:"cash_back"`
		ClientComment      string     `gorm:"client_comment"`
		CreatedAt          *time.Time `gorm:"created_at"`
		UpdatedAt          *time.Time `gorm:"updated_at"`
		CompletedAt        *time.Time `gorm:"completed_at"`
		CourierArrivalAt   *time.Time `gorm:"courier_arrival_at"`

		StoreName   string `gorm:"store_name"`
		CashBoxName string `gorm:"cash_box_name"`

		EmFullName  string `gorm:"em_full_name"`
		EmFirstName string `gorm:"em_first_name"`
		EmLastname  string `gorm:"em_last_name"`
		EmPhone     string `gorm:"em_phone"`

		CFullName  string `gorm:"c_full_name"`
		CFirstName string `gorm:"c_first_name"`
		CLastName  string `gorm:"c_last_name"`
		CPhone     string `gorm:"c_phone"`
	}

	// get sale info
	err := s.db.
		Select(
			"s.id",
			"s.display_id",
			"s.vendor_order_id",
			"s.parent_id",
			"s.employee_id",
			"s.cash_box_operation_id",
			"s.store_id",
			"s.customer_id",
			"s.cashbox_id",
			"s.sale_number",
			"COALESCE(NULLIF(s.total_amount, 0), (SELECT COALESCE(SUM(ci.total_price), 0) FROM cart_items ci WHERE ci.sale_id = s.id)) AS total_amount",
			"s.total_discount",
			"s.returned_amount",
			"s.cash",
			"s.humo",
			"s.uzcard",
			"s.payme",
			"s.click",
			"s.alif",
			"s.uzum",
			"s.uzum_tez_kor",
			"s.uzum_self_pickup",
			"s.noor",
			"s.unified_qr",
			"s.loyalty_card",
			"s.status",
			"s.stage",
			"s.online_status",
			"s.sale_type",
			"s.service_type",
			"s.type",
			"s.fiscal_sign",
			"s.check_url",
			"s.is_sent_to_tax",
			"s.is_returned",
			"s.is_corporate",
			"s.cash_back",
			"s.tax_free",
			"s.otp_code",
			"s.client_comment",
			"s.created_at",
			"s.updated_at",
			"s.completed_at",
			"s.courier_arrival_at",

			"st.name AS store_name",
			"ca.name AS cash_box_name",

			"em.first_name AS em_first_name",
			"em.last_name AS em_last_name",
			"em.full_name AS em_full_name",
			"em.phone AS em_phone",

			"c.first_name AS c_first_name",
			"c.last_name AS c_last_name",
			"c.full_name AS c_full_name",
			"c.phone AS c_phone",
		).
		Table("sales s").
		Joins("LEFT JOIN stores st ON s.store_id = st.id").
		Joins("LEFT JOIN cash_boxes ca ON s.cashbox_id = ca.id").
		Joins("LEFT JOIN employees em ON s.employee_id = em.id").
		Joins("LEFT JOIN customers c ON s.customer_id = c.id").
		Take(&tempSale, "s.id = ?", saleId).Error

	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, domain.NotFoundError
		}
		s.log.Errorf("could not get sale: %v", err)
		return nil, domain.InternalServerError
	}

	res := domain.SaleResponse{
		Id:                 tempSale.Id,
		DisplayId:          tempSale.DisplayId,
		VendorOrderId:      tempSale.VendorOrderId,
		ParentId:           tempSale.ParentId,
		EmployeeId:         tempSale.EmployeeId,
		CustomerId:         tempSale.CustomerId,
		CashBoxOperationId: tempSale.CashBoxOperationId,
		SaleNumber:         tempSale.SaleNumber,
		TotalAmount:        tempSale.TotalAmount,
		TotalDiscount:      tempSale.TotalDiscount,
		Cash:               tempSale.Cash,
		Humo:               tempSale.Humo,
		Uzcard:             tempSale.Uzcard,
		Click:              tempSale.Click,
		Payme:              tempSale.Payme,
		Alif:               tempSale.Alif,
		Uzum:               tempSale.Uzum,
		UzumTezKor:         tempSale.UzumTezKor,
		UzumSelfPickup:     tempSale.UzumSelfPickup,
		Noor:               tempSale.Noor,
		UnifiedQr:          tempSale.UnifiedQr,
		LoyaltyCard:        tempSale.LoyaltyCard,
		Status:             tempSale.Status,
		Stage:              tempSale.Stage,
		OnlineStatus:       tempSale.OnlineStatus,
		SaleType:           tempSale.SaleType,
		ServiceType:        tempSale.ServiceType,
		Type:               tempSale.Type,
		FiscalSign:         tempSale.FiscalSign,
		CheckUrl:           tempSale.CheckUrl,
		IsSentToTax:        tempSale.IsSentToTax,
		IsReturned:         tempSale.IsReturned,
		IsCorporate:        tempSale.IsCorporate,
		CashBack:           tempSale.CashBack,
		TaxFree:            tempSale.TaxFree,
		OtpCode:            tempSale.OtpCode,
		CreatedAt:          tempSale.CreatedAt,
		UpdatedAt:          tempSale.UpdatedAt,
		CompletedAt:        tempSale.CompletedAt,
		CourierArrivalAt:   tempSale.CourierArrivalAt,

		StoreName:   tempSale.StoreName,
		CashBoxName: tempSale.CashBoxName,

		Customer: &domain.CustomerForSale{
			Id:        tempSale.CustomerId,
			FirstName: tempSale.CFirstName,
			LastName:  tempSale.CLastName,
			FullName:  tempSale.CFullName,
			Phone:     tempSale.CPhone,
		},

		Employee: &domain.EmployeeForSale{
			Id:        tempSale.EmployeeId,
			FirstName: tempSale.EmFirstName,
			LastName:  tempSale.EmLastname,
			FullName:  tempSale.EmFullName,
			Phone:     tempSale.EmPhone,
		},
	}

	res.Product, err = s.GetSoldProductsBySaleId(ctx, saleId)
	if err != nil {
		return nil, err
	}

	res.VatSum, err = s.getSaleVatSum(ctx, saleId)
	if err != nil {
		return nil, err
	}

	if res.ParentId != "" {
		// get epos response
		err = s.db.Raw(`SELECT * FROM epos_responses WHERE sale_id = ? AND status = 1`, res.ParentId).Scan(&res.EposResponse).Error
		if err != nil {
			if !errors.Is(err, gorm.ErrRecordNotFound) {
				s.log.Errorf("could not get epos_response by sale: %v", err)
			}
		}
	}

	return &res, nil
}

func (s *Services) GetSaleById(ctx context.Context, saleId string) (*domain.Sale, error) {
	var sale domain.Sale
	err := s.db.WithContext(ctx).Take(&sale, "id = ?", saleId).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return &sale, domain.NotFoundError
		}
		s.log.Error("could not get sale(%s) info: %v", saleId, err)
		return &sale, domain.InternalServerError
	}

	return &sale, nil
}

// lockSalePayment — bitta sotuv uchun /sale/final va /sale/epos-result bir vaqtda ishlamasligi uchun
// tranzaksiya darajasidagi advisory lock (commit/rollback'da o'zi bo'shaydi). Qator qulfidan farqli
// ravishda sales qatoriga tegmaydi — s.db orqali yozuvlarni to'xtatmaydi. Band bo'lsa kutmaydi:
// 409 qaytadi (ikki marta bosilgan tugma ikki marta pul yechmaydi).
func (s *Services) lockSalePayment(ctx context.Context, tx *gorm.DB, saleId string) error {
	var locked bool
	if err := tx.WithContext(ctx).Raw(
		`SELECT pg_try_advisory_xact_lock(hashtext('sale_payment'), hashtext(?))`, saleId,
	).Scan(&locked).Error; err != nil {
		s.log.Errorf("could not take payment lock for sale %s: %v", saleId, err)
		return domain.InternalServerError
	}
	if !locked {
		s.log.Warnf("sale %s is already being finalized by another request", saleId)
		return domain.NewError(http.StatusConflict, "sale.payment.in_progress")
	}
	return nil
}

func (s *Services) GetSaleByIdWithLocking(ctx context.Context, tx *gorm.DB, saleId string) (*domain.Sale, error) {
	var sale domain.Sale
	// DIQQAT: Clauses Take'dan KEYIN turgani uchun FOR UPDATE amalda qo'yilmaydi. Buni "tuzatib" bo'lmaydi:
	// chaqiruvchilar (EposResult va b.) qulf ichida s.db orqali (tx'dan tashqari) shu sotuvga bog'liq
	// yozuvlar qiladi (epos_responses FK, updateSaleFields) — haqiqiy qator qulfi ularni o'zi bilan
	// deadlock'ga olib keladi (test serverda epos-result 30 s osilib qoldi). Parallel to'lovdan himoya —
	// lockSalePayment (advisory lock, qatorni qulflamaydi).
	err := tx.WithContext(ctx).Take(&sale, "id = ?", saleId).Clauses(clause.Locking{Strength: "UPDATE"}).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, domain.NotFoundError
		}
		s.log.Errorf("could not get sale with locking: %v", err)
		return nil, domain.InternalServerError
	}
	return &sale, nil
}

func (s *Services) GetOnlineSaleById(ctx context.Context, tx *gorm.DB, saleId string) (*domain.OnlineSaleDto, error) {
	if tx == nil {
		tx = s.db
	}
	var sale domain.OnlineSaleDto
	err := tx.WithContext(ctx).Table("sales").Take(&sale, "id = ?", saleId).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, domain.NotFoundError
		}
		s.log.Errorf("could not get sale on accepting online sale: %v", err)
		return nil, domain.InternalServerError
	}

	return &sale, nil
}

func (s *Services) GetSales(ctx context.Context, params *domain.SaleQueryParams, user *domain.EmployeeClaims) ([]domain.SaleResponse, int64, error) {
	var totalCount int64
	var res []domain.SaleResponse

	// query builder
	qb := s.db.
		WithContext(ctx).
		Table("sales s").
		Joins("LEFT JOIN stores st ON st.id = s.store_id").
		Joins("LEFT JOIN employees em ON em.id = s.employee_id").
		Joins("LEFT JOIN cash_boxes ON s.cashbox_id = cash_boxes.id").
		Joins("LEFT JOIN customers ON s.customer_id = customers.id")

	// filters
	qb = qb.Where("s.stage IN (?)", constants.FinishedSaleStages)

	if params.Cash {
		qb = qb.Where("s.cash > 0")
	}
	if params.Humo {
		qb = qb.Where("s.humo > 0")
	}
	if params.Uzcard {
		qb = qb.Where("s.uzcard > 0")
	}
	if params.Click {
		qb = qb.Where("s.click > 0")
	}
	if params.Payme {
		qb = qb.Where("s.payme > 0")
	}
	if params.Alif {
		qb = qb.Where("s.alif > 0")
	}
	if params.Uzum {
		qb = qb.Where("s.uzum > 0")
	}
	if params.UzumTezKor {
		qb = qb.Where("s.uzum_tez_kor > 0")
	}
	if params.Noor {
		qb = qb.Where("s.noor > 0")
	}
	if params.UnifiedQr {
		qb = qb.Where("s.unified_qr > 0")
	}

	if params.VendorId != "" {
		qb = qb.Where("s.employee_id = ?", params.VendorId)
	}
	if len(params.StoreIds) > 0 {
		qb = qb.Where("s.store_id IN (?)", params.StoreIds)
	} else if params.StoreId != "" {
		qb = qb.Where("s.store_id = ?", params.StoreId)
	}
	if len(params.CompanyIds) > 0 {
		qb = qb.Where("st.company_id IN (?)", params.CompanyIds)
	} else if params.CompanyId != "" {
		qb = qb.Where("st.company_id = ?", params.CompanyId)
	}
	if params.CashboxId != "" {
		qb = qb.Where("s.cashbox_id = ?", params.CashboxId)
	}

	if params.CustomerId != "" {
		qb = qb.Where("s.customer_id = ?", params.CustomerId)
	}

	if params.StartDate != nil && !params.StartDate.GetTime().IsZero() {
		qb = qb.Where("s.completed_at >= ?", params.StartDate.UTC())
	}
	if params.EndDate != nil && !params.EndDate.GetTime().IsZero() {
		qb = qb.Where("s.completed_at <= ?", params.EndDate.UTC())
	}

	if params.Search != "" {
		if _, err := strconv.Atoi(params.Search); err == nil {
			// If will be digit
			qb = qb.Where("s.sale_number::text LIKE ?", params.Search+"%")
		} else {
			// otherwise text
			qb = qb.Where("st.name ILIKE ?", "%"+params.Search+"%")
		}
	}
	if params.TotalAmountFrom > 0 {
		qb = qb.Where("s.total_amount >= ?", params.TotalAmountFrom)
	}
	if params.TotalAmountTo > 0 {
		qb = qb.Where("s.total_amount <= ?", params.TotalAmountTo)
	}
	if params.SaleType == "DISCOUNT" {
		qb = qb.Where("s.total_discount != 0")
	} else if params.SaleType == "LOYALTY" {
		qb = qb.Where("s.customer_id IS NOT NULL")
	} else if params.SaleType != "" {
		qb = qb.Where("s.sale_type = ?", params.SaleType)
	}
	if params.IsCorporate {
		qb = qb.Where("s.is_corporate = TRUE")
	}
	if params.PaymentTypeId != "" {
		qb = qb.Where(`EXISTS (
			SELECT 1 FROM payment_types pt WHERE pt.id = ?
			AND (
				(pt.front_name = 'cash' AND s.cash > 0)
				OR (pt.front_name = 'humo' AND s.humo > 0)
				OR (pt.front_name = 'uzcard' AND s.uzcard > 0)
				OR (pt.front_name = 'click' AND s.click > 0)
				OR (pt.front_name = 'payme' AND s.payme > 0)
				OR (pt.front_name = 'alif' AND s.alif > 0)
				OR (pt.front_name = 'uzum' AND s.uzum > 0)
				OR (pt.front_name = 'uzumtezkor' AND s.uzum_tez_kor > 0)
				OR (pt.front_name = 'noor' AND s.noor > 0)
				OR (pt.front_name IN ('unified_qr', 'Yagona QR') AND s.unified_qr > 0)
				OR (pt.front_name = 'loyalty_card' AND s.loyalty_card > 0)
			)
		)`, params.PaymentTypeId)
	}

	// 1) get total count without (LIMIT/OFFSET)
	if err := qb.Count(&totalCount).Debug().Error; err != nil {
		s.log.Errorf("could not count sales: %v", err)
		return nil, 0, domain.InternalServerError
	}

	// 2) get data with (LIMIT/OFFSET bilan)
	err := qb.
		Select(
			"s.id",
			"s.sale_number",
			"s.sale_type",
			"s.type",
			"s.total_amount",
			"s.return_amount",
			"s.total_discount",
			"s.cash",
			"s.uzcard",
			"s.humo",
			"s.click",
			"s.payme",
			"s.alif",
			"s.uzum",
			"s.uzum_tez_kor",
			"s.noor",
			"s.unified_qr",
			"s.loyalty_card",
			"s.cash_back",
			"s.status",
			"s.service_type",
			"s.vendor_order_id",
			"s.check_url",
			"s.fiscal_sign",
			"s.is_sent_to_tax",
			"s.is_paid",
			"s.is_returned",
			"s.is_corporate",
			"s.customer_id",
			"s.created_at",
			"s.completed_at",
			"em.full_name",
			"em.phone",
			"st.name AS store_name",
			"customers.full_name as customer_name",
			"customers.phone AS customer_phone",
			"cash_boxes.name AS cash_box_name",
		).
		Limit(params.Limit).
		Offset(params.Offset).
		Order(saleListOrderClause(params.Order)).
		Debug().
		Find(&res).Error
	if err != nil {
		s.log.Errorf("could not get sales: %v", err)
		return nil, 0, domain.InternalServerError
	}

	return res, totalCount, nil
}

// saleListOrderClause maps the `order` query param to an ORDER BY clause.
// " total_amount" is accepted too, since an unencoded "+" in a query string is decoded as a space.
func saleListOrderClause(order string) string {
	switch order {
	case "+total_amount", " total_amount", "total_amount":
		return "s.total_amount ASC, s.completed_at DESC"
	case "-total_amount":
		return "s.total_amount DESC, s.completed_at DESC"
	default:
		return "s.completed_at DESC"
	}
}

func (s *Services) GetSalesStats(ctx context.Context, params *domain.SaleQueryParams, user *domain.EmployeeClaims) (*domain.SaleStats, error) {

	// query builder
	qb := s.db.WithContext(ctx).
		Select(
			"SUM(s.total_amount) AS total_transaction_sum",
			"COUNT(*) AS total_transaction",
			"SUM(CASE WHEN s.sale_type = 'RETURN' THEN s.total_amount ELSE 0 END) AS total_returnals_sum",
			"COUNT(*) FILTER (WHERE s.sale_type = 'RETURN') AS total_returned_count",
			"SUM(s.total_discount) AS total_discount_sum",
			"SUM(CASE WHEN s.total_discount > 0 THEN 1 WHEN s.total_discount < 0 THEN -1 ELSE 0 END) AS total_discount_count",
			"SUM(s.loyalty_card) AS total_loyalty_card_sum",
			"COUNT(*) FILTER (WHERE s.loyalty_card > 0) AS total_loyalty_card_count",
			"SUM(s.cash) AS total_cash_sum",
			"COUNT(*) FILTER (WHERE s.cash != 0) AS total_cash_count",
			"SUM(s.humo) AS total_humo_sum",
			"COUNT(*) FILTER (WHERE s.humo != 0) AS total_humo_count",
			"SUM(s.uzcard) AS total_uzcard_sum",
			"COUNT(*) FILTER (WHERE s.uzcard != 0) AS total_uzcard_count",
			"SUM(s.click) AS total_click_sum",
			"COUNT(*) FILTER (WHERE s.click != 0) AS total_click_count",
			"SUM(s.payme) AS total_payme_sum",
			"COUNT(*) FILTER (WHERE s.payme != 0) AS total_payme_count",
			"SUM(s.alif) AS total_alif_sum",
			"COUNT(*) FILTER (WHERE s.alif != 0) AS total_alif_count",
			"SUM(s.uzum) AS total_uzum_sum",
			"COUNT(*) FILTER (WHERE s.uzum != 0) AS total_uzum_count",
			"SUM(s.uzum_tez_kor) AS total_uzum_tez_kor_sum",
			"COUNT(*) FILTER (WHERE s.uzum_tez_kor != 0) AS total_uzum_tez_kor_count",
			"SUM(s.noor) AS total_noor_sum",
			"SUM(s.unified_qr) AS total_unified_qr_sum",
			"COUNT(*) FILTER (WHERE s.noor != 0) AS total_noor_count",
			"COUNT(*) FILTER (WHERE s.unified_qr != 0) AS total_unified_qr_count",
		).Table("sales s").
		Joins("JOIN stores st ON s.store_id = st.id")

	qb = qb.Where("s.stage IN (?)", constants.FinishedSaleStages)

	if params.Cash {
		qb = qb.Where("s.cash > 0")
	}
	if params.Humo {
		qb = qb.Where("s.humo > 0")
	}
	if params.Uzcard {
		qb = qb.Where("s.uzcard > 0")
	}
	if params.Click {
		qb = qb.Where("s.click > 0")
	}
	if params.Payme {
		qb = qb.Where("s.payme > 0")
	}
	if params.Alif {
		qb = qb.Where("s.alif > 0")
	}
	if params.Uzum {
		qb = qb.Where("s.uzum > 0")
	}
	if params.UzumTezKor {
		qb = qb.Where("s.uzum_tez_kor > 0")
	}
	if params.Noor {
		qb = qb.Where("s.noor > 0")
	}
	if params.UnifiedQr {
		qb = qb.Where("s.unified_qr > 0")
	}
	if params.VendorId != "" {
		qb = qb.Where("s.employee_id = ?", params.VendorId)
	}
	if len(params.StoreIds) > 0 {
		qb = qb.Where("s.store_id IN (?)", params.StoreIds)
	} else if params.StoreId != "" {
		qb = qb.Where("s.store_id = ?", params.StoreId)
	}
	if len(params.CompanyIds) > 0 {
		qb = qb.Where("st.company_id IN (?)", params.CompanyIds)
	} else if params.CompanyId != "" {
		qb = qb.Where("st.company_id = ?", params.CompanyId)
	}
	if params.CashboxId != "" {
		qb = qb.Where("s.cashbox_id = ?", params.CashboxId)
	}

	if params.StartDate != nil && !params.StartDate.GetTime().IsZero() {
		qb = qb.Where("s.completed_at >= ?", params.StartDate.UTC())
	}

	if params.EndDate != nil && !params.EndDate.GetTime().IsZero() {
		qb = qb.Where("s.completed_at <= ?", params.EndDate.UTC())
	}

	if params.CustomerId != "" {
		qb = qb.Where("s.customer_id = ?", params.CustomerId)
	}

	if params.Search != "" {
		if num, err := strconv.Atoi(params.Search); err == nil {
			// If will be digit
			qb = qb.Where("s.sale_number = ?", num)
		} else {
			// otherwise text
			qb = qb.Where("st.name ILIKE ?", "%"+params.Search+"%")
		}
	}

	if params.TotalAmountFrom > 0 {
		qb = qb.Where("s.total_amount >= ?", params.TotalAmountFrom)
	}
	if params.TotalAmountTo > 0 {
		qb = qb.Where("s.total_amount <= ?", params.TotalAmountTo)
	}
	if params.SaleType == "DISCOUNT" {
		qb = qb.Where("s.total_discount > 0 AND s.sale_type != 'RETURN' AND s.stage != ?", constants.SaleStageReturnedFinish)
	} else if params.SaleType == "LOYALTY" {
		qb = qb.Where("s.customer_id IS NOT NULL")
	} else if params.SaleType != "" {
		qb = qb.Where("s.sale_type = ?", params.SaleType)
	}
	if params.IsCorporate {
		qb = qb.Where("s.is_corporate = TRUE")
	}

	var res domain.SaleStats
	err := qb.Take(&res).Error
	if err != nil {
		s.log.Errorf("could not get sale_stats: %v", err)
		return nil, domain.InternalServerError
	}

	return &res, nil
}

func (s *Services) GetSaleList(ctx context.Context, params *domain.SaleQueryParams, user *domain.EmployeeClaims) ([]domain.SaleResponse, int64, error) {
	var totalCount int64
	var res []domain.SaleResponse

	// query builder
	qb := s.db.
		WithContext(ctx).
		Table("sales s").
		Joins("LEFT JOIN stores st ON st.id = s.store_id").
		Joins("LEFT JOIN employees em ON em.id = s.employee_id").
		Joins("LEFT JOIN cash_boxes ON s.cashbox_id = cash_boxes.id").
		Joins("LEFT JOIN customers ON s.customer_id = customers.id")

	// filters
	qb = qb.Where("s.status = ?", constants.GeneralStatusCompleted)

	if params.Cash {
		qb = qb.Where("s.cash > 0")
	}
	if params.Humo {
		qb = qb.Where("s.humo > 0")
	}
	if params.Uzcard {
		qb = qb.Where("s.uzcard > 0")
	}
	if params.Click {
		qb = qb.Where("s.click > 0")
	}
	if params.Payme {
		qb = qb.Where("s.payme > 0")
	}
	if params.Alif {
		qb = qb.Where("s.alif > 0")
	}
	if params.Uzum {
		qb = qb.Where("s.uzum > 0")
	}
	if params.UzumTezKor {
		qb = qb.Where("s.uzum_tez_kor > 0")
	}
	if params.Noor {
		qb = qb.Where("s.noor > 0")
	}
	if params.UnifiedQr {
		qb = qb.Where("s.unified_qr > 0")
	}
	if params.VendorId != "" {
		qb = qb.Where("s.employee_id = ?", params.VendorId)
	}
	if len(params.StoreIds) > 0 {
		qb = qb.Where("s.store_id IN (?)", params.StoreIds)
	} else if params.StoreId != "" {
		qb = qb.Where("s.store_id = ?", params.StoreId)
	}
	if params.CompanyId != "" {
		qb = qb.Where("st.company_id = ?", params.CompanyId)
	}
	if params.CashboxId != "" {
		qb = qb.Where("s.cashbox_id = ?", params.CashboxId)
	}

	if params.StartDate != nil && !params.StartDate.GetTime().IsZero() {
		qb = qb.Where("s.completed_at >= ?", params.StartDate.UTC())
	}

	if params.EndDate != nil && !params.EndDate.GetTime().IsZero() {
		qb = qb.Where("s.completed_at <= ?", params.EndDate.UTC())
	}

	if params.Search != "" {
		if num, err := strconv.Atoi(params.Search); err == nil {
			// If will be digit
			qb = qb.Where("s.sale_number = ?", num)
		} else {
			// otherwise text
			qb = qb.Where("st.name ILIKE ?", "%"+params.Search+"%")
		}
	}
	if params.TotalAmountFrom > 0 {
		qb = qb.Where("s.total_amount >= ?", params.TotalAmountFrom)
	}
	if params.TotalAmountTo > 0 {
		qb = qb.Where("s.total_amount <= ?", params.TotalAmountTo)
	}
	if params.SaleType == "DISCOUNT" {
		qb = qb.Where("s.total_discount != 0")
	} else if params.SaleType != "" {
		qb = qb.Where("s.sale_type = ?", params.SaleType)
	}

	// 1) get total count without (LIMIT/OFFSET)
	if err := qb.Count(&totalCount).Error; err != nil {
		s.log.Errorf("could not count sales: %v", err)
		return nil, 0, domain.InternalServerError
	}

	// 2) get data with (LIMIT/OFFSET bilan)
	err := qb.
		Select(
			"s.id",
			"s.sale_number",
			"s.sale_type",
			"s.type",
			"s.total_amount",
			"s.return_amount",
			"s.total_discount",
			"s.cash",
			"s.uzcard",
			"s.humo",
			"s.click",
			"s.payme",
			"s.alif",
			"s.uzum",
			"s.uzum_tez_kor",
			"s.noor",
			"s.unified_qr",
			"s.service_type",
			"s.vendor_order_id",
			"s.status",
			"s.check_url",
			"s.fiscal_sign",
			"s.is_sent_to_tax",
			"s.is_returned",
			"s.is_corporate",
			"s.is_paid",
			"s.created_at",
			"s.completed_at",
			"em.full_name",
			"em.phone",
			"st.name AS store_name",
			"customers.full_name as customer_name",
			"customers.phone AS customer_phone",
			"cash_boxes.name AS cash_box_name",
		).
		Limit(params.Limit).
		Offset(params.Offset).
		Order("s.completed_at DESC").
		Find(&res).Error
	if err != nil {
		s.log.Errorf("could not get sales: %v", err)
		return nil, 0, domain.InternalServerError
	}

	return res, totalCount, nil
}

// Get Payment service with store id and payment type  if status is active
func (s *Services) GetPaymentServiceByStoreId(ctx context.Context, tx *gorm.DB, storeId, paymentType string) (*domain.PaymentService, error) {
	var res domain.PaymentService
	err := tx.WithContext(ctx).
		Where("store_id = ?", storeId).
		Where("type = ? AND is_active = true", paymentType).
		First(&res).Error
	if err != nil {
		s.log.Error("could not get payment_service by store(%s) error: %v", storeId, err)
		return &res, domain.InternalServerError
	}
	return &res, nil
}

// cart items sum of the sale
func (s *Services) cartItemsSumBySaleId(ctx context.Context, tx *gorm.DB, saleId string) (float64, error) {
	var sum float64
	err := tx.
		WithContext(ctx).Raw(`SELECT SUM(total_price) - SUM(discount_amount) AS sum FROM cart_items WHERE sale_id = ?`, saleId).Scan(&sum).Error
	if err != nil {
		s.log.Error("could not calculate cart_items sum: %v", err)
		return sum, domain.InternalServerError
	}
	return sum, nil
}

// get online pending sale list
func (s *Services) GetOnlinePendingSales(ctx context.Context, params *domain.SaleQueryParams) ([]domain.OnlineSaleDto, int64, error) {

	qb := s.db.WithContext(ctx).
		Select(
			"s.id",
			"s.sale_number",
			"s.vendor_order_id",
			"s.employee_id",
			"s.store_id",
			"s.online_status",
			"s.stage",
			"s.type",
			"s.is_active",
			"s.sale_type",
			"s.service_type",
			"s.created_at",
			"s.client_comment",
			"COALESCE(SUM(ci.total_price), 0.00) AS total_amount",
			"COALESCE(COUNT(ci.id), 0) AS product_count",
		).
		Table("sales s").
		Joins("LEFT JOIN cart_items ci ON s.id = ci.sale_id").
		Where("s.online_status IN(?)", constants.OnlinePendingStages).
		Where("s.type = ?", constants.SaleTypeOnline).
		Where("s.is_active = TRUE")
	if params.StoreId != "" {
		qb = qb.Where("s.store_id = ?", params.StoreId)
	}

	if params.StartDate != nil && !params.StartDate.GetTime().IsZero() {
		qb = qb.Where("s.created_at >= ?", params.StartDate.UTC())
	}

	if params.EndDate != nil && !params.EndDate.GetTime().IsZero() {
		qb = qb.Where("s.created_at <= ?", params.EndDate.UTC())
	}

	if params.Search != "" {
		qb = qb.Where("s.sale_number::text ILIKE ?", "%"+params.Search+"%")
	}

	var totalCount int64
	if err := qb.Count(&totalCount).Error; err != nil {
		s.log.Errorf("could not count online sale list: %v", err)
		return nil, 0, domain.InternalServerError
	}

	var res []domain.OnlineSaleDto
	err := qb.
		Group("s.id").
		Order("s.created_at DESC").
		Limit(params.Limit).
		Offset(params.Offset).
		Find(&res).Error
	if err != nil {
		s.log.Errorf("could not get online sale list: %v", err)
		return res, totalCount, domain.InternalServerError
	}

	return res, totalCount, nil
}

func (s *Services) GetPendingSales(ctx context.Context, params *domain.SaleQueryParams, user *domain.EmployeeClaims) ([]domain.SaleResponse, int64, error) {
	var totalCount int64
	var res []domain.SaleResponse

	// query builder
	qb := s.db.
		WithContext(ctx).
		Table("sales s").
		Joins("LEFT JOIN stores st ON st.id = s.store_id").
		Joins("LEFT JOIN employees em ON em.id = s.employee_id").
		Joins("LEFT JOIN cash_boxes ON s.cashbox_id = cash_boxes.id").
		Joins("LEFT JOIN customers ON s.customer_id = customers.id")

	// filters
	qb = qb.Where("s.stage IN (?)", []int{constants.SaleStagePayFinished}).
		Where("EXISTS (SELECT 1 FROM cart_items ci WHERE ci.sale_id = s.id)")

	if params.Cash {
		qb = qb.Where("s.cash > 0")
	}
	if params.Humo {
		qb = qb.Where("s.humo > 0")
	}
	if params.Uzcard {
		qb = qb.Where("s.uzcard > 0")
	}
	if params.Click {
		qb = qb.Where("s.click > 0")
	}
	if params.Payme {
		qb = qb.Where("s.payme > 0")
	}
	if params.Alif {
		qb = qb.Where("s.alif > 0")
	}
	if params.VendorId != "" {
		qb = qb.Where("s.employee_id = ?", params.VendorId)
	}
	if params.StoreId != "" {
		qb = qb.Where("s.store_id = ?", params.StoreId)
	}
	if params.CompanyId != "" {
		qb = qb.Where("st.company_id = ?", params.CompanyId)
	}
	if params.CashboxId != "" {
		qb = qb.Where("s.cashbox_id = ?", params.CashboxId)
	}

	if params.StartDate != nil && !params.StartDate.GetTime().IsZero() {
		qb = qb.Where("s.created_at >= ?", params.StartDate.UTC())
	}
	if params.EndDate != nil && !params.EndDate.GetTime().IsZero() {
		qb = qb.Where("s.created_at <= ?", params.EndDate.UTC())
	}

	if params.Search != "" {
		if num, err := strconv.Atoi(params.Search); err == nil {
			// If will be digit
			qb = qb.Where("s.sale_number = ?", num)
		} else {
			// otherwise text
			qb = qb.Where("st.name ILIKE ?", "%"+params.Search+"%")
		}
	}
	if params.TotalAmountFrom > 0 {
		qb = qb.Where("s.total_amount >= ?", params.TotalAmountFrom)
	}
	if params.TotalAmountTo > 0 {
		qb = qb.Where("s.total_amount <= ?", params.TotalAmountTo)
	}
	if params.SaleType != "" {
		qb = qb.Where("s.sale_type = ?", params.SaleType)
	}

	// 1) get total count without (LIMIT/OFFSET)
	if err := qb.Count(&totalCount).Error; err != nil {
		s.log.Errorf("could not count sales: %v", err)
		return nil, 0, domain.InternalServerError
	}

	// 2) get data with (LIMIT/OFFSET bilan)
	err := qb.
		Select(
			"s.id",
			"s.sale_number",
			"s.sale_type",
			"s.type",
			"s.stage",
			"s.total_amount",
			"s.return_amount",
			"s.total_discount",
			"s.cash",
			"s.uzcard",
			"s.humo",
			"s.click",
			"s.payme",
			"s.alif",
			"s.status",
			"s.check_url",
			"s.fiscal_sign",
			"s.is_sent_to_tax",
			"s.is_paid",
			"s.created_at",
			"s.completed_at",
			"em.full_name",
			"em.phone",
			"st.name AS store_name",
			"customers.full_name as customer_name",
			"customers.phone AS customer_phone",
			"cash_boxes.name AS cash_box_name",
			"(SELECT COUNT(*) FROM cart_items ci WHERE ci.sale_id = s.id) AS product_count",
		).
		Where("s.stage IN (?)", []int{constants.SaleStageOfdWaiting, constants.SaleStageOfdSent, constants.SaleStagePayWaiting, constants.SaleStagePayFinished}).
		Limit(params.Limit).
		Offset(params.Offset).
		Order("s.created_at DESC").
		Find(&res).Error
	if err != nil {
		s.log.Errorf("could not get sales: %v", err)
		return nil, 0, domain.InternalServerError
	}

	return res, totalCount, nil
}

func (s *Services) GetStoreProductsDifference(ctx context.Context, tx *gorm.DB, saleId string) error {
	var (
		err   error
		diffs domain.SaleDifference
	)
	defer RollbackIfError(tx, &err)

	err = tx.WithContext(ctx).Raw(`
        SELECT
            ROUND(SUM(sp.retail_price * (ci.quantity + (ci.unit_quantity::numeric / p.unit_per_pack))) - SUM(ci.total_price), 2) as difference,
            ROUND(SUM(sp.retail_price * (ci.quantity + (ci.unit_quantity::numeric / p.unit_per_pack))) - s.total_amount + s.total_discount, 2) as total_difference
        FROM cart_items ci
        LEFT JOIN sales s ON ci.sale_id = s.id
        LEFT JOIN store_products sp ON ci.store_product_id = sp.id
        JOIN products p ON sp.product_id = p.id
        WHERE ci.sale_id = ?
        GROUP BY s.id
    `, saleId).Scan(&diffs).Error

	if err != nil {
		s.log.Error("", err)
		return err
	}
	if math.Abs(diffs.Difference) > 0.01 {
		return errors.New("invalid.sale.amount")
	}
	if math.Abs(diffs.TotalDifference) > 0.01 {
		return errors.New("invalid.sale.amount")
	}
	return nil
}

func (s *Services) getSaleVatSum(ctx context.Context, saleId string) (float64, error) {
	// get vat sum
	var vatSum float64
	err := s.db.
		WithContext(ctx).
		Raw(`
			SELECT
				COALESCE(SUM(ROUND((sp.vat_price / p.unit_per_pack) * ci.unit_quantity, 2)), 0) AS vat_sum
			FROM 
				cart_items ci
			JOIN 
				store_products sp ON sp.id = ci.store_product_id
			JOIN 
				products p ON sp.product_id = p.id
			WHERE  
				sale_id = ?;
	`, saleId).Scan(&vatSum).Error
	if err != nil {
		s.log.Errorf("could not get sale: %v", err)
		return 0, err
	}
	return vatSum, nil
}

func (s *Services) GetDatasByMarkings(ctx context.Context, tx *gorm.DB, markings []domain.MarkingData) (*domain.MarkingItemsResponse, error) {
	var (
		err   error
		items []domain.BarcodeResponse
	)

	for _, m := range markings {
		// 1. cart_items ni olib kelamiz
		var cartItem domain.CartItem
		err = tx.Table("cart_items").
			Select("id, store_product_id, quantity, unit_quantity, product_id, barcode").
			Where("id = ?", m.Id).
			Scan(&cartItem).Error
		if err != nil {
			return nil, err
		}

		// 2. Agar MarkingList bo‘lsa → markinglardan barcode chiqaramiz
		if len(m.MarkingList) > 0 {
			for _, mark := range m.MarkingList {
				if len(mark) >= 16 {
					barcode := mark[3:16]

					var br domain.BarcodeResponse
					br, err = s.getProductBarcodeUnitsByProductBarcode(ctx, tx, cartItem.ProductId, barcode)
					if err != nil {
						s.log.Error("could not get barcode by marking_barcode: %v", err)
						return nil, err
					}

					if br.Id == "" {
						br, err = s.getProductBarcodeUnitsByProductId(ctx, tx, cartItem.ProductId)
						if err != nil {
							s.log.Error("could not get barcode by product_id: %v", err)
							return nil, err
						}
					}

					br.CartItemId = m.Id
					items = append(items, br)
				}
			}
		} else {

			var br domain.BarcodeResponse
			if cartItem.Barcode != "" {
				br, err = s.getProductBarcodeUnitsByProductBarcode(ctx, tx, cartItem.ProductId, cartItem.Barcode)
				if err != nil {
					s.log.Error("could not get barcode by product_id: %v", err)
					return nil, err
				}
			}

			if br.Id == "" {
				br, err = s.getProductBarcodeUnitsByProductId(ctx, tx, cartItem.ProductId)
				if err != nil {
					s.log.Error("could not get barcode by product_id: %v", err)
					return nil, err
				}
			}
			br.CartItemId = m.Id

			// quantity + unit_quantity hisoblash
			total := cartItem.Quantity
			if cartItem.UnitQuantity > 0 {
				total += 1
			}

			for i := 0; i < total; i++ {
				items = append(items, br)
			}
		}
	}

	return &domain.MarkingItemsResponse{Items: items}, nil
}

func (s *Services) GetOnlineOrders(ctx context.Context, params *domain.SaleQueryParams) ([]domain.OnlineOrderDto, int64, error) {
	var tmp []struct {
		Id               string     `gorm:"id"`
		SaleNumber       int        `gorm:"sale_number"`
		VendorOrderId    string     `gorm:"vendor_order_id"`
		TotalAmount      float64    `gorm:"total_amount"`
		TotalDiscount    float64    `gorm:"total_discount"`
		PaymentType      string     `gorm:"payment_type"`
		Stage            int        `gorm:"stage"`
		OnlineStatus     int        `gorm:"online_status"`
		ServiceType      string     `gorm:"service_type"`
		IsPaid           bool       `gorm:"is_paid"`
		CreatedAt        *time.Time `gorm:"created_at"`
		CompletedAt      *time.Time `gorm:"completed_at"`
		CustomerId       string     `gorm:"customer_id"`
		CustomerFullName string     `gorm:"customer_full_name"`
		CustomerPhone    string     `gorm:"customer_phone"`
		StoreId          string     `gorm:"store_id"`
		StoreName        string     `gorm:"store_name"`
		StorePhone       string     `gorm:"store_phone"`
	}

	qb := s.db.WithContext(ctx).
		Select(
			"s.id",
			"s.sale_number",
			"s.vendor_order_id",
			"COALESCE(NULLIF(s.total_amount, 0), (SELECT COALESCE(SUM(ci.total_price), 0) FROM cart_items ci WHERE ci.sale_id = s.id)) AS total_amount",
			"s.total_discount",
			"s.payment_type",
			"s.stage",
			"s.online_status",
			"s.is_active",
			"s.service_type",
			"s.is_paid",
			"s.created_at",
			"s.completed_at",

			"s.store_id",
			"st.name AS store_name",
			"st.phone AS store_phone",

			"s.customer_id",
			"c.full_name AS customer_full_name",
			"c.phone AS customer_phone",
		).
		Table("sales s").
		Joins("JOIN stores st ON s.store_id = st.id").
		Joins("LEFT JOIN customers c ON s.customer_id = c.id").
		Where("s.type = ?", constants.SaleTypeOnline).
		Where("s.is_active = ?", true)

	if params.Search != "" {
		qb = qb.Where("s.sale_number::TEXT ILIKE ?", "%"+params.Search+"%")
	}

	if params.StoreId != "" {
		qb = qb.Where("s.store_id = ?", params.StoreId)
	}

	if params.Stage > 0 {
		qb = qb.Where("s.stage = ?", params.Stage)
	}

	if params.OnlineStatus != nil {
		qb = qb.Where("s.online_status = ?", *params.OnlineStatus)
	} else if params.Status != "" {
		if onlineStatus, err := strconv.Atoi(params.Status); err == nil {
			qb = qb.Where("s.online_status = ?", onlineStatus)
		}
	}

	if params.StartDate != nil && !params.StartDate.GetTime().IsZero() {
		qb = qb.Where("s.created_at >= ?", params.StartDate.UTC())
	}

	if params.EndDate != nil && !params.EndDate.GetTime().IsZero() {
		qb = qb.Where("s.created_at <= ?", params.EndDate.UTC())
	}

	if params.ProductId != "" {
		qb = qb.Where(
			"EXISTS (SELECT 1 FROM cart_items ci JOIN store_products sp ON ci.store_product_id = sp.id WHERE ci.sale_id = s.id AND sp.product_id = ?)",
			params.ProductId,
		)
	}

	var totalCount int64
	if err := qb.Count(&totalCount).Error; err != nil {
		s.log.Errorf("could not get online orders count: %v", err)
		return nil, 0, domain.InternalServerError
	}

	err := qb.
		Order("s.created_at DESC").
		Limit(params.Limit).
		Offset(params.Offset).
		Find(&tmp).Error
	if err != nil {
		s.log.Errorf("could not get online orders: %v", err)
		return nil, 0, domain.InternalServerError
	}

	res := []domain.OnlineOrderDto{}
	for _, order := range tmp {
		res = append(res, domain.OnlineOrderDto{
			Id:            order.Id,
			SaleNumber:    order.SaleNumber,
			VendorOrderId: order.VendorOrderId,
			TotalAmount:   order.TotalAmount,
			TotalDiscount: order.TotalDiscount,
			PaymentType:   order.PaymentType,
			Stage:         order.Stage,
			OnlineStatus:  order.OnlineStatus,
			ServiceType:   order.ServiceType,
			IsPaid:        order.IsPaid,
			CreatedAt:     order.CreatedAt,
			CompletedAt:   order.CompletedAt,

			Store: domain.NewNullStruct(domain.OnlineOrderStore{
				Id:    order.StoreId,
				Name:  order.StoreName,
				Phone: order.StorePhone,
			}, order.StoreId != ""),

			Cusomer: domain.NewNullStruct(domain.OnlineOrderCustomer{
				Id:       order.CustomerId,
				FullName: order.CustomerFullName,
				Phone:    order.CustomerPhone,
			}, order.CustomerId != ""),
		})
	}

	return res, totalCount, nil
}

func (s *Services) GetOnlineOrderStatistic(ctx context.Context, params *domain.SaleQueryParams) (*domain.OnlineOrderStatistic, error) {
	conditions := "s.type = ? AND s.is_active = ?"
	args := []interface{}{constants.SaleTypeOnline, true}

	if params.StoreId != "" {
		conditions += " AND s.store_id = ?"
		args = append(args, params.StoreId)
	}

	if params.StartDate != nil && !params.StartDate.GetTime().IsZero() {
		conditions += " AND s.created_at >= ?"
		args = append(args, params.StartDate.UTC())
	}

	if params.EndDate != nil && !params.EndDate.GetTime().IsZero() {
		conditions += " AND s.created_at <= ?"
		args = append(args, params.EndDate.UTC())
	}

	if params.ProductId != "" {
		conditions += " AND EXISTS (SELECT 1 FROM cart_items ci JOIN store_products sp ON ci.store_product_id = sp.id WHERE ci.sale_id = s.id AND sp.product_id = ?)"
		args = append(args, params.ProductId)
	}

	realAmount := "COALESCE(NULLIF(s.total_amount, 0), (SELECT COALESCE(SUM(ci.total_price), 0) FROM cart_items ci WHERE ci.sale_id = s.id))"

	query := fmt.Sprintf(`
		SELECT
			COUNT(*) AS total_count,
			COALESCE(SUM(%s), 0) AS total_amount,
			COUNT(*) FILTER (WHERE s.online_status = %d) AS waiting_count,
			COALESCE(SUM(%s) FILTER (WHERE s.online_status = %d), 0) AS waiting_amount,
			COUNT(*) FILTER (WHERE s.online_status = %d) AS completed_count,
			COALESCE(SUM(%s) FILTER (WHERE s.online_status = %d), 0) AS completed_amount,
			COUNT(*) FILTER (WHERE s.online_status = %d) AS cancelled_count,
			COALESCE(SUM(%s) FILTER (WHERE s.online_status = %d), 0) AS cancelled_amount
		FROM sales s
		WHERE %s`,
		realAmount,
		constants.SaleOnlineStageWaiting,
		realAmount,
		constants.SaleOnlineStageWaiting,
		constants.SaleOnlineStageCompleted,
		realAmount,
		constants.SaleOnlineStageCompleted,
		constants.SaleOnlineStageCanceled,
		realAmount,
		constants.SaleOnlineStageCanceled,
		conditions,
	)

	var result domain.OnlineOrderStatistic
	err := s.db.WithContext(ctx).Raw(query, args...).Scan(&result).Error
	if err != nil {
		s.log.Errorf("could not get online order statistic: %v", err)
		return nil, domain.InternalServerError
	}

	return &result, nil
}

// region Delete

func (s *Services) DeleteDiscountCardFromSale(ctx context.Context, req *domain.AddDiscountCard) error {
	// start transaction
	tx := s.db.Begin()
	defer func() {
		if r := recover(); r != nil {
			_ = tx.Rollback()
		}
	}()

	// delete sale_customer_discount
	err := s.DeleteSaleCustomerDiscount(ctx, tx, req)
	if err != nil {
		_ = tx.Rollback()
		return err
	}

	// update sale customer_id to null
	_, err = s.updateSaleField(ctx, tx, "customer_id", nil, req.SaleId)
	if err != nil {
		_ = tx.Rollback()
		return err
	}
	// update discount_type and value to 0
	err = s.updateCartItemDiscountValue(ctx, tx, 0, req.SaleId)
	if err != nil {
		_ = tx.Rollback()
		return err
	}

	// commit transaction
	if err = tx.Commit().Error; err != nil {
		s.log.Errorf("could not commit transaction: %v", err)
		return domain.InternalServerError
	}

	return nil
}

// region Internal

func (s *Services) DecodeFiscalData(reqJsonStr string) (domain.FiscalData, error) {
	var fiscal domain.FiscalData
	// parse epos success json to structure
	var successResp domain.EposSuccessResponse
	if err := json.Unmarshal([]byte(reqJsonStr), &successResp); err != nil {
		s.log.Error("could not parse epos success response: %v", err)
		return fiscal, domain.BadRequestError
	}
	if successResp.Info.FiscalSign != "" {
		fiscal = domain.FiscalData{
			StatusCode: 0,
			Message:    "accepted",
			TerminalId: successResp.Info.TerminalId,
			ReceiptId:  cast.ToInt(successResp.Info.ReceiptSeq),
			Date:       successResp.Info.DateTime,
			FiscalSign: successResp.Info.FiscalSign,
			QrCodeUrl:  successResp.Message.QrCodeURL + successResp.Message.QrCodeUrl,
		}
	} else {
		fiscal = domain.FiscalData{
			StatusCode: 0,
			Message:    "accepted",
			TerminalId: successResp.Message.TerminalId,
			ReceiptId:  cast.ToInt(successResp.Message.ReceiptSeq),
			Date:       successResp.Message.DateTime,
			FiscalSign: successResp.Message.FiscalSign,
			QrCodeUrl:  successResp.Message.QrCodeURL + successResp.Message.QrCodeUrl,
		}
	}

	return fiscal, nil
}

// getFiscalDataBySaleId soliqqa allaqachon yuborilgan sale uchun fiskal ma'lumotni
// epos_responses dagi oxirgi muvaffaqiyatli (status=1) javobdan qayta tiklaydi.
// Yozuv topilmasa bo'sh FiscalData qaytadi (xato emas) — chaqiruvchi o'zi tekshiradi.
func (s *Services) getFiscalDataBySaleId(ctx context.Context, saleId string) (domain.FiscalData, error) {
	var res domain.FiscalData
	var epos domain.EposResponse

	err := s.db.WithContext(ctx).Raw(`
		SELECT response
		FROM epos_responses
		WHERE sale_id = ? AND status = 1
		ORDER BY created_at DESC
		LIMIT 1`, saleId).Scan(&epos).Error
	if err != nil {
		s.log.Errorf("could not get epos response for sale %s: %v", saleId, err)
		return res, domain.InternalServerError
	}
	if epos.Response == "" {
		return res, nil
	}

	return s.DecodeFiscalData(epos.Response)
}

func (s *Services) getSalePayAmounts(sale *domain.Sale, req *domain.FinalSale) *domain.Sale {
	sale.Cash = req.Cash
	sale.Humo = req.Humo
	sale.Uzcard = req.Uzcard
	sale.Click = req.Click
	sale.Payme = req.Payme
	sale.Alif = req.Alif
	sale.LoyaltyCard = req.LoyaltyCard

	return sale
}

func (s *Services) generateDisplayId() int {
	displayId := utils.GenerateRandomValue(10_000_000, 99_999_999)
	return displayId
}

