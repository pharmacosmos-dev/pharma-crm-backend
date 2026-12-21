package services

// UzQR (Yagona QR) — dinamik QR orqali to'lov, "ТИ UzQR API POS 1.2".
//
// Oqim: kassa sotuv uchun QR so'raydi (CreateUzqrInvoice) → xaridor skanerlab to'laydi →
// kassa har 3 s da holatni so'raydi (GetUzqrInvoiceStatus) → status=2 bo'lgach /sale/final
// (ensureUzqrPaid summani tekshiradi) → EPOS → epos-result chek havolasini UzQR'ga yuboradi
// (SendUzqrReceiptsForSale).
//
// Kalitlar: INN hamma dorixona uchun bitta (UZQR_INN), API kalit — dorixonaning
// payment_services (type=unified_qr).secret_key. Kalit sozlanmagan dorixonada Yagona QR
// eski tartibda (summa qo'lda) ishlaydi.

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"github.com/pharma-crm-backend/domain"
	"github.com/pharma-crm-backend/domain/constants"
	"github.com/pharma-crm-backend/pkg/utils"
	"gorm.io/gorm"
)

const (
	uzqrStatusCreating = 0 // so'rov yuborilgan, invoice_id hali yo'q
	uzqrStatusPending  = 1
	uzqrStatusPaid     = 2
	uzqrStatusRejected = 3

	uzqrPathInvoiceCreate = "/api/v1/pos/invoice/create"
	uzqrPathInvoiceStatus = "/api/v1/pos/invoice/status"
	uzqrPathInvoiceCancel = "/api/v1/pos/invoice/cancel"
	uzqrPathReceiptSend   = "/api/v1/pos/receipt/send"

	uzqrErrInvoiceNotFound    = 3001
	uzqrErrInvoiceAlreadyPaid = 3002
	uzqrErrRateLimit          = 6001

	uzqrRequestTimeout = 20 * time.Second // hujjat 2.5.2
	uzqrInvoiceTTL     = 24 * time.Hour   // invoys / QR umri
)

const uzqrInvoiceColumns = `id, sale_id, store_id, external_id, invoice_id, amount, qr_text, status,
	pay_id, payer_phone, card_type, card_no, receipt_url, receipt_sent_at, cancelled_at, created_at`

// uzqrAPIError — UzQR javobidagi {"error": {...}} yoki 2xx bo'lmagan javob
type uzqrAPIError struct {
	HTTPStatus  int
	Code        int
	Message     string
	UserMessage string
}

func (e *uzqrAPIError) Error() string {
	return fmt.Sprintf("uzqr http=%d code=%d: %s", e.HTTPStatus, e.Code, e.Message)
}

func uzqrErrCode(err error) int {
	var ae *uzqrAPIError
	if errors.As(err, &ae) {
		return ae.Code
	}
	return 0
}

// uzqrDomainError — UzQR xatosini kassa javobiga aylantiradi. 401 qaytarilmaydi: frontend uni
// kassir sessiyasi tugagan deb tushunadi, holbuki bu dorixona kalitining xatosi.
func uzqrDomainError(err error) error {
	if err == nil {
		return nil
	}
	var de *domain.Error
	if errors.As(err, &de) {
		return de
	}
	var ae *uzqrAPIError
	if !errors.As(err, &ae) {
		return domain.NewError(http.StatusFailedDependency, "uzqr.unavailable")
	}
	switch {
	case ae.Code == 1001 || ae.Code == 1002 || ae.HTTPStatus == http.StatusUnauthorized || ae.HTTPStatus == http.StatusForbidden:
		return domain.NewError(http.StatusFailedDependency, "uzqr.auth.failed")
	case ae.Code == uzqrErrInvoiceNotFound:
		return domain.NewError(http.StatusNotFound, "uzqr.invoice.not.found")
	case ae.Code == uzqrErrInvoiceAlreadyPaid:
		return domain.NewError(http.StatusConflict, "uzqr.invoice.already.paid")
	case ae.Code == uzqrErrRateLimit:
		return domain.NewError(http.StatusTooManyRequests, "uzqr.rate.limit")
	case ae.Code >= 2000 && ae.Code < 3000:
		return domain.NewError(http.StatusBadRequest, "uzqr.invalid.request")
	default:
		return domain.NewError(http.StatusFailedDependency, "uzqr.unavailable")
	}
}

func isDomainError(err error) bool {
	var de *domain.Error
	return errors.As(err, &de)
}

// region HTTP client

func (s *Services) uzqrAuthHeader(apiKey string) string {
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	sum := sha1.Sum([]byte(ts + apiKey))
	return s.cfg.UzqrInn + ":" + hex.EncodeToString(sum[:]) + ":" + ts
}

// uzqrDo — UzQR'ga so'rov. Har bir so'rov payment_requests ga (payment_provider=unified_qr) yoziladi;
// API kalit logga tushmaydi. out — 2xx javob tanasi (bo'sh bo'lishi mumkin).
func (s *Services) uzqrDo(ctx context.Context, apiKey, saleId, method, path string, query url.Values, body, out any) error {
	ctx, cancel := context.WithTimeout(ctx, uzqrRequestTimeout)
	defer cancel()

	var payload []byte
	if body != nil {
		var err error
		if payload, err = json.Marshal(body); err != nil {
			return err
		}
	}

	reqUrl := strings.TrimRight(s.cfg.UzqrApiUrl, "/") + path
	logPayload := payload
	if len(query) > 0 {
		reqUrl += "?" + query.Encode()
		logPayload, _ = json.Marshal(map[string]string{"query": query.Encode()})
	}
	logId := s.uzqrLogRequest(method+" "+path, logPayload, saleId)

	var reader io.Reader
	if payload != nil {
		reader = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, method, reqUrl, reader)
	if err != nil {
		return err
	}
	req.Header.Set(constants.HeaderContentType, constants.ContentTypeJson)
	req.Header.Set("Accept", constants.ContentTypeJson)
	req.Header.Set("Auth", s.uzqrAuthHeader(apiKey))

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		s.uzqrLogResponse(logId, 0, []byte(err.Error()))
		s.log.Warnf("uzqr %s %s failed: %v", method, path, err)
		return err
	}
	defer utils.Close(resp.Body, s.log)

	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	s.uzqrLogResponse(logId, resp.StatusCode, raw)

	var eb domain.UzqrErrorBody
	if len(raw) > 0 && json.Unmarshal(raw, &eb) == nil && eb.Error != nil {
		return &uzqrAPIError{
			HTTPStatus:  resp.StatusCode,
			Code:        eb.Error.ErrorCode,
			Message:     eb.Error.Message,
			UserMessage: eb.Error.UserMessage,
		}
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		msg := string(raw)
		if len(msg) > 300 {
			msg = msg[:300]
		}
		return &uzqrAPIError{HTTPStatus: resp.StatusCode, Message: msg}
	}
	if out != nil && len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("uzqr %s: decode response: %w", path, err)
		}
	}
	return nil
}

func (s *Services) uzqrLogRequest(method string, payload []byte, saleId string) int {
	if !json.Valid(payload) {
		payload, _ = json.Marshal(map[string]string{"raw": string(payload)})
	}
	var txId any
	if saleId != "" {
		txId = saleId
	}
	var seqId int
	err := s.db.Raw(
		`INSERT INTO payment_requests (method, payload, transaction_id, payment_provider) VALUES (?, ?, ?, ?) RETURNING seq_id`,
		method, string(payload), txId, constants.PaymentTypeUnifiedQr,
	).Scan(&seqId).Error
	if err != nil {
		s.log.Errorf("could not save uzqr request log: %v", err)
	}
	return seqId
}

func (s *Services) uzqrLogResponse(seqId, httpStatus int, raw []byte) {
	if seqId == 0 {
		return
	}
	entry := map[string]any{"http_status": httpStatus}
	if len(raw) > 0 && json.Valid(raw) {
		entry["body"] = json.RawMessage(raw)
	} else {
		entry["body"] = string(raw)
	}
	logged, _ := json.Marshal(entry)
	if err := s.db.Exec(`UPDATE payment_requests SET response = ?, updated_at = NOW() WHERE seq_id = ?`, string(logged), seqId).Error; err != nil {
		s.log.Errorf("could not update uzqr request log: %v", err)
	}
}

// endregion

// region DB helpers

// uzqrPaymentService — dorixonaning faol UzQR kaliti. Sozlanmagan bo'lsa (nil, nil).
func (s *Services) uzqrPaymentService(ctx context.Context, tx *gorm.DB, storeId string) (*domain.PaymentService, error) {
	var rows []domain.PaymentService
	err := tx.WithContext(ctx).
		Where("store_id = ? AND type = ? AND is_active = true AND deleted_at IS NULL", storeId, constants.PaymentTypeUnifiedQr).
		Where("COALESCE(secret_key, '') <> ''").
		Order("updated_at DESC").
		Limit(1).
		Find(&rows).Error
	if err != nil {
		s.log.Errorf("could not get uzqr payment_service for store %s: %v", storeId, err)
		return nil, domain.InternalServerError
	}
	if len(rows) == 0 {
		return nil, nil
	}
	if s.cfg.UzqrInn == "" {
		s.log.Errorf("uzqr key is set for store %s but UZQR_INN is empty", storeId)
		return nil, domain.NewError(http.StatusFailedDependency, "uzqr.inn.not.configured")
	}
	return &rows[0], nil
}

func (s *Services) uzqrInvoicesBySale(ctx context.Context, tx *gorm.DB, saleId string) ([]domain.UzqrInvoice, error) {
	var rows []domain.UzqrInvoice
	err := tx.WithContext(ctx).Raw(
		`SELECT `+uzqrInvoiceColumns+` FROM uzqr_invoices WHERE sale_id = ? ORDER BY created_at DESC`, saleId,
	).Scan(&rows).Error
	if err != nil {
		s.log.Errorf("could not get uzqr invoices for sale %s: %v", saleId, err)
		return nil, domain.InternalServerError
	}
	for i := range rows {
		rows[i].ExpiresAt = rows[i].CreatedAt.Add(uzqrInvoiceTTL)
	}
	return rows, nil
}

func (s *Services) insertUzqrInvoice(ctx context.Context, tx *gorm.DB, sale *domain.Sale, amount float64) (*domain.UzqrInvoice, error) {
	var rows []domain.UzqrInvoice
	err := tx.WithContext(ctx).Raw(
		`INSERT INTO uzqr_invoices (sale_id, store_id, amount) VALUES (?, ?, ?) RETURNING `+uzqrInvoiceColumns,
		sale.Id, sale.StoreId, amount,
	).Scan(&rows).Error
	if err != nil || len(rows) == 0 {
		s.log.Errorf("could not create uzqr invoice for sale %s: %v", sale.Id, err)
		return nil, domain.InternalServerError
	}
	inv := rows[0]
	inv.ExpiresAt = inv.CreatedAt.Add(uzqrInvoiceTTL)
	return &inv, nil
}

func (s *Services) updateUzqrInvoice(ctx context.Context, tx *gorm.DB, id string, fields map[string]any) error {
	fields["updated_at"] = time.Now()
	if err := tx.WithContext(ctx).Table("uzqr_invoices").Where("id = ?", id).Updates(fields).Error; err != nil {
		s.log.Errorf("could not update uzqr invoice %s: %v", id, err)
		return domain.InternalServerError
	}
	return nil
}

// lockUzqrSale — bitta sotuvda QR yaratish / bekor qilish / holat so'rash ketma-ket bo'lsin
// (ikki marta bosilgan tugma ikkita QR yaratmasin). Band bo'lsa ok=false, kutmaydi.
func (s *Services) lockUzqrSale(ctx context.Context, tx *gorm.DB, saleId string) (bool, error) {
	var locked bool
	if err := tx.WithContext(ctx).Raw(
		`SELECT pg_try_advisory_xact_lock(hashtext('uzqr_invoice'), hashtext(?))`, saleId,
	).Scan(&locked).Error; err != nil {
		s.log.Errorf("could not take uzqr lock for sale %s: %v", saleId, err)
		return false, domain.InternalServerError
	}
	return locked, nil
}

func strPtr(v string) *string {
	if v == "" {
		return nil
	}
	return &v
}

// endregion

// region UzQR operations on a single invoice

// uzqrSendCreate — invoice/create (shu external_id bilan qayta yuborish ham xavfsiz: UzQR uni
// yakuniy statusgacha o'sha operatsiya deb biladi).
func (s *Services) uzqrSendCreate(ctx context.Context, tx *gorm.DB, ps *domain.PaymentService, inv *domain.UzqrInvoice) (*domain.UzqrInvoice, error) {
	var out domain.UzqrCreateInvoiceResult
	err := s.uzqrDo(ctx, ps.SecretKey, inv.SaleId, http.MethodPost, uzqrPathInvoiceCreate, nil,
		domain.UzqrCreateInvoiceDto{
			ExternalId: inv.ExternalId,
			Amount:     strconv.FormatFloat(inv.Amount, 'f', 2, 64),
		}, &out)
	if err != nil {
		var ae *uzqrAPIError
		// Aniq rad (validatsiya, kalit) — invoys yaratilmagan. Tarmoq / 5xx / 429 da status=0 qoladi:
		// keyingi urinish o'sha external_id bilan ketadi.
		if errors.As(err, &ae) && ae.HTTPStatus >= 400 && ae.HTTPStatus < 500 && ae.Code != uzqrErrRateLimit {
			if dbErr := s.updateUzqrInvoice(ctx, tx, inv.Id, map[string]any{"status": uzqrStatusRejected}); dbErr != nil {
				return inv, dbErr
			}
			inv.Status = uzqrStatusRejected
		}
		return inv, err
	}
	if out.InvoiceId == "" || out.QrText == "" {
		return inv, fmt.Errorf("uzqr invoice/create: empty invoice_id or qr_text")
	}
	if err := s.updateUzqrInvoice(ctx, tx, inv.Id, map[string]any{
		"status":     uzqrStatusPending,
		"invoice_id": out.InvoiceId,
		"qr_text":    out.QrText,
	}); err != nil {
		return inv, err
	}
	inv.Status = uzqrStatusPending
	inv.InvoiceId = &out.InvoiceId
	inv.QrText = &out.QrText
	return inv, nil
}

// uzqrRefreshStatus — kutilayotgan invoysning holatini UzQR'dan so'raydi va bazaga yozadi.
func (s *Services) uzqrRefreshStatus(ctx context.Context, tx *gorm.DB, ps *domain.PaymentService, inv *domain.UzqrInvoice) (*domain.UzqrInvoice, error) {
	if inv.Status != uzqrStatusPending || inv.InvoiceId == nil {
		return inv, nil
	}
	var out domain.UzqrInvoiceStatusResult
	err := s.uzqrDo(ctx, ps.SecretKey, inv.SaleId, http.MethodGet, uzqrPathInvoiceStatus,
		url.Values{"invoice_id": {*inv.InvoiceId}}, nil, &out)
	if err != nil {
		if uzqrErrCode(err) == uzqrErrInvoiceNotFound {
			// hujjat 1.4.4: invoys topilmadi — polling to'xtatiladi
			if dbErr := s.updateUzqrInvoice(ctx, tx, inv.Id, map[string]any{"status": uzqrStatusRejected}); dbErr != nil {
				return inv, dbErr
			}
			inv.Status = uzqrStatusRejected
			return inv, nil
		}
		return inv, err
	}

	status, _ := strconv.Atoi(strings.TrimSpace(string(out.Status)))
	switch status {
	case uzqrStatusPaid:
		if out.PayId == nil || *out.PayId == "" {
			return inv, fmt.Errorf("uzqr invoice %s: status=2 without pay_id", *inv.InvoiceId)
		}
		cardType := strPtr(string(out.CardType))
		if err := s.updateUzqrInvoice(ctx, tx, inv.Id, map[string]any{
			"status":      uzqrStatusPaid,
			"pay_id":      *out.PayId,
			"payer_phone": out.PayerPhone,
			"card_type":   cardType,
			"card_no":     out.CardNo,
		}); err != nil {
			return inv, err
		}
		inv.Status = uzqrStatusPaid
		inv.PayId = out.PayId
		inv.PayerPhone = out.PayerPhone
		inv.CardType = cardType
		inv.CardNo = out.CardNo
	case uzqrStatusRejected:
		if err := s.updateUzqrInvoice(ctx, tx, inv.Id, map[string]any{"status": uzqrStatusRejected}); err != nil {
			return inv, err
		}
		inv.Status = uzqrStatusRejected
	}
	return inv, nil
}

// uzqrCancel — kutilayotgan invoysni bekor qiladi. Invoys allaqachon to'langan bo'lsa (3002)
// holat so'raladi va invoys to'langan (status=2) bo'lib qaytadi — hujjat 1.4.3.
func (s *Services) uzqrCancel(ctx context.Context, tx *gorm.DB, ps *domain.PaymentService, inv *domain.UzqrInvoice) (*domain.UzqrInvoice, error) {
	cancelled := func() (*domain.UzqrInvoice, error) {
		now := time.Now()
		if err := s.updateUzqrInvoice(ctx, tx, inv.Id, map[string]any{"status": uzqrStatusRejected, "cancelled_at": now}); err != nil {
			return inv, err
		}
		inv.Status = uzqrStatusRejected
		inv.CancelledAt = &now
		return inv, nil
	}

	switch {
	case inv.Status == uzqrStatusPaid || inv.Status == uzqrStatusRejected:
		return inv, nil
	case inv.Status == uzqrStatusCreating || inv.InvoiceId == nil:
		// UzQR invoys yaratgan bo'lsa ham QR kassaga qaytmagan — xaridor uni ko'rmagan
		return cancelled()
	}

	err := s.uzqrDo(ctx, ps.SecretKey, inv.SaleId, http.MethodPost, uzqrPathInvoiceCancel, nil,
		domain.UzqrInvoiceIdDto{InvoiceId: *inv.InvoiceId}, nil)
	switch uzqrErrCode(err) {
	case 0:
		if err != nil {
			return inv, err
		}
		return cancelled()
	case uzqrErrInvoiceAlreadyPaid:
		return s.uzqrRefreshStatus(ctx, tx, ps, inv)
	case uzqrErrInvoiceNotFound:
		return cancelled()
	default:
		// boshqa xato to'lov holatini o'zgartirmaydi (hujjat 1.4.3)
		return inv, err
	}
}

// endregion

// region Cashier API

func (s *Services) uzqrSaleForCashier(ctx context.Context, user *domain.EmployeeClaims, saleId string) (*domain.Sale, error) {
	sale, err := s.GetSaleById(ctx, saleId)
	if err != nil {
		return nil, err
	}
	if sale.StoreId != user.StoreId {
		return nil, domain.NewError(http.StatusForbidden, "sale.store.mismatch")
	}
	return sale, nil
}

// uzqrRunLocked — sotuv qulfi ostida tranzaksiya. fn qaytargan UzQR xatosi tranzaksiyani bekor
// qilmaydi (invoys holati saqlanadi) va commit'dan keyin qaytadi; domain xatosi (DB, biznes) — rollback.
func (s *Services) uzqrRunLocked(ctx context.Context, saleId string, busyErr error, fn func(tx *gorm.DB) error) error {
	var callErr error
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		locked, err := s.lockUzqrSale(ctx, tx, saleId)
		if err != nil {
			return err
		}
		if !locked {
			return busyErr
		}
		if err := fn(tx); err != nil {
			if isDomainError(err) {
				return err
			}
			callErr = err
		}
		return nil
	})
	if err != nil {
		return err
	}
	return callErr
}

// CreateUzqrInvoice — sotuv uchun dinamik QR. Shu summadagi kutilayotgan QR bo'lsa o'shani qaytaradi,
// summa o'zgargan bo'lsa eskisini bekor qilib yangisini yaratadi. To'langan QR bo'lsa yangisi berilmaydi.
func (s *Services) CreateUzqrInvoice(ctx context.Context, user *domain.EmployeeClaims, req *domain.UzqrInvoiceRequest) (*domain.UzqrInvoice, error) {
	amount := math.Round(req.Amount*100) / 100
	if amount <= 0 {
		return nil, domain.NewError(http.StatusBadRequest, "uzqr.amount.invalid")
	}
	sale, err := s.uzqrSaleForCashier(ctx, user, req.SaleId)
	if err != nil {
		return nil, err
	}
	if utils.In(sale.Stage, constants.FinishedSaleStages...) {
		return nil, domain.SaleIsClosedError
	}
	if sale.SaleType == constants.SaleTypeReturn {
		return nil, domain.NewError(http.StatusBadRequest, "uzqr.return.sale.not.supported")
	}
	ps, err := s.uzqrPaymentService(ctx, s.db, sale.StoreId)
	if err != nil {
		return nil, err
	}
	if ps == nil {
		return nil, domain.NewError(http.StatusBadRequest, "uzqr.not.configured")
	}

	var res *domain.UzqrInvoice
	paidOnCancel := false
	err = s.uzqrRunLocked(ctx, sale.Id, domain.NewError(http.StatusConflict, "uzqr.request.in_progress"), func(tx *gorm.DB) error {
		invoices, err := s.uzqrInvoicesBySale(ctx, tx, sale.Id)
		if err != nil {
			return err
		}
		for i := range invoices {
			if invoices[i].Status == uzqrStatusPaid {
				// xaridor allaqachon to'lagan — ikkinchi QR ikki marta to'lovga olib keladi
				return domain.NewError(http.StatusConflict, "uzqr.sale.already.paid")
			}
		}

		if len(invoices) > 0 {
			last := &invoices[0]
			active := (last.Status == uzqrStatusPending || last.Status == uzqrStatusCreating) &&
				time.Since(last.CreatedAt) < uzqrInvoiceTTL
			if active && amountsEqual(last.Amount, amount) {
				res = last
				if last.Status == uzqrStatusPending {
					return nil
				}
				res, err = s.uzqrSendCreate(ctx, tx, ps, last)
				return err
			}
			if active {
				// summa o'zgargan — eski QR bekor qilinadi
				last, err = s.uzqrCancel(ctx, tx, ps, last)
				if err != nil {
					return err
				}
				if last.Status == uzqrStatusPaid {
					// xaridor eski summani ulgurib to'lagan: holat commit qilinadi, keyin 409
					paidOnCancel = true
					return nil
				}
			}
		}

		inv, err := s.insertUzqrInvoice(ctx, tx, sale, amount)
		if err != nil {
			return err
		}
		res, err = s.uzqrSendCreate(ctx, tx, ps, inv)
		return err
	})
	if err != nil {
		if !isDomainError(err) {
			s.log.Warnf("uzqr create invoice for sale %s: %v", sale.Id, err)
		}
		return nil, uzqrDomainError(err)
	}
	if paidOnCancel {
		return nil, domain.NewError(http.StatusConflict, "uzqr.sale.already.paid")
	}
	return res, nil
}

// GetUzqrInvoiceStatus — kassa polling (har 3 s): sotuvning oxirgi QR'i holati.
// UzQR vaqtincha javob bermasa xato qaytmaydi — bazadagi holat qaytadi, polling davom etadi.
func (s *Services) GetUzqrInvoiceStatus(ctx context.Context, user *domain.EmployeeClaims, saleId string) (*domain.UzqrInvoice, error) {
	sale, err := s.uzqrSaleForCashier(ctx, user, saleId)
	if err != nil {
		return nil, err
	}

	var res *domain.UzqrInvoice
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		invoices, err := s.uzqrInvoicesBySale(ctx, tx, sale.Id)
		if err != nil {
			return err
		}
		if len(invoices) == 0 {
			return domain.NewError(http.StatusNotFound, "uzqr.invoice.not.found")
		}
		res = &invoices[0]
		if res.Status != uzqrStatusPending {
			return nil
		}
		// boshqa so'rov (bekor qilish, yaratish) ishlayotgan bo'lsa — bazadagi holat qaytadi
		locked, err := s.lockUzqrSale(ctx, tx, sale.Id)
		if err != nil || !locked {
			return err
		}
		ps, err := s.uzqrPaymentService(ctx, tx, sale.StoreId)
		if err != nil || ps == nil {
			return err
		}
		res, err = s.uzqrRefreshStatus(ctx, tx, ps, res)
		if err == nil || isDomainError(err) {
			return err
		}
		// kalit xatosi kassirga ko'rinsin; tarmoq / 5xx — polling davom etadi
		var ae *uzqrAPIError
		if errors.As(err, &ae) && (ae.HTTPStatus == http.StatusUnauthorized || ae.HTTPStatus == http.StatusForbidden) {
			return uzqrDomainError(err)
		}
		s.log.Warnf("uzqr status for sale %s: %v", sale.Id, err)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}

// CancelUzqrInvoice — "To'lovni bekor qilish" tugmasi. Javobda status=2 bo'lsa — xaridor ulgurib
// to'lagan, sotuv to'langan deb davom ettiriladi.
func (s *Services) CancelUzqrInvoice(ctx context.Context, user *domain.EmployeeClaims, saleId string) (*domain.UzqrInvoice, error) {
	sale, err := s.uzqrSaleForCashier(ctx, user, saleId)
	if err != nil {
		return nil, err
	}

	var res *domain.UzqrInvoice
	err = s.uzqrRunLocked(ctx, sale.Id, domain.NewError(http.StatusConflict, "uzqr.request.in_progress"), func(tx *gorm.DB) error {
		invoices, err := s.uzqrInvoicesBySale(ctx, tx, sale.Id)
		if err != nil {
			return err
		}
		if len(invoices) == 0 {
			return domain.NewError(http.StatusNotFound, "uzqr.invoice.not.found")
		}
		res = &invoices[0]
		ps, err := s.uzqrPaymentService(ctx, tx, sale.StoreId)
		if err != nil {
			return err
		}
		if ps == nil {
			return domain.NewError(http.StatusBadRequest, "uzqr.not.configured")
		}
		res, err = s.uzqrCancel(ctx, tx, ps, res)
		return err
	})
	if err != nil {
		s.log.Warnf("uzqr cancel for sale %s: %v", sale.Id, err)
		return nil, uzqrDomainError(err)
	}
	return res, nil
}

// CheckUzqrSettings — dorixona kalitini tekshirish: bo'sh invoice/create. Hujjat 1.3.2:
// 400 — ulanish to'g'ri (parametrlar bo'sh), 401 — kalit yoki INN noto'g'ri.
func (s *Services) CheckUzqrSettings(ctx context.Context, storeId string) (*domain.UzqrCheckResponse, error) {
	res := &domain.UzqrCheckResponse{StoreId: storeId}
	ps, err := s.uzqrPaymentService(ctx, s.db, storeId)
	if err != nil {
		return nil, err
	}
	if ps == nil {
		res.Message = "uzqr.not.configured"
		return res, nil
	}

	err = s.uzqrDo(ctx, ps.SecretKey, "", http.MethodPost, uzqrPathInvoiceCreate, nil, map[string]any{}, nil)
	var ae *uzqrAPIError
	switch {
	case err == nil:
		res.Ok, res.HttpStatus, res.Message = true, http.StatusOK, "ok"
	case errors.As(err, &ae):
		res.HttpStatus, res.ErrorCode, res.Message = ae.HTTPStatus, ae.Code, ae.Message
		res.Ok = ae.HTTPStatus == http.StatusBadRequest
	default:
		res.Message = err.Error()
	}
	return res, nil
}

// endregion

// region Sale flow hooks

// ensureUzqrPaid — /sale/final: sotuvdagi Yagona QR summasi UzQR'da to'langan invoyslar summasiga
// teng bo'lishi shart. Dorixonada UzQR kaliti yo'q va QR yaratilmagan bo'lsa — eski tartib (summa qo'lda).
// QR to'langan, lekin kassir to'lov turini almashtirgan bo'lsa ham bloklanadi (pul hisobsiz qolmasin).
func (s *Services) ensureUzqrPaid(ctx context.Context, tx *gorm.DB, sale *domain.Sale, amount float64) error {
	invoices, err := s.uzqrInvoicesBySale(ctx, tx, sale.Id)
	if err != nil {
		return err
	}
	if len(invoices) == 0 && amount <= 0 {
		return nil
	}
	ps, err := s.uzqrPaymentService(ctx, tx, sale.StoreId)
	if err != nil {
		return err
	}
	if len(invoices) == 0 {
		if ps == nil {
			return nil
		}
		return domain.NewError(http.StatusFailedDependency, "uzqr.payment.not.completed")
	}

	var paid float64
	for i := range invoices {
		inv := &invoices[i]
		if inv.Status == uzqrStatusPending && ps != nil {
			if amount > 0 {
				// kassa polling'i to'lovni hali ko'rmagan bo'lishi mumkin
				inv, err = s.uzqrRefreshStatus(ctx, tx, ps, inv)
			} else {
				// Yagona QR'siz yopilyapti — ochiq QR bekor qilinadi, aks holda xaridor keyin to'lashi mumkin
				inv, err = s.uzqrCancel(ctx, tx, ps, inv)
			}
			if err != nil && isDomainError(err) {
				return err
			}
			if err != nil {
				s.log.Warnf("uzqr check on final for sale %s: %v", sale.Id, err)
			}
		}
		if inv.Status == uzqrStatusPaid {
			paid += inv.Amount
		}
	}

	if amountsEqual(paid, amount) {
		return nil
	}
	if paid == 0 {
		return domain.NewError(http.StatusFailedDependency, "uzqr.payment.not.completed")
	}
	s.log.Warnf("uzqr amount mismatch for sale %s: paid=%.2f, final=%.2f", sale.Id, paid, amount)
	return domain.NewError(http.StatusBadRequest, "uzqr.payment.amount.mismatch")
}

// SendUzqrReceiptsForSale — chek soliqqa yuborilgach, uning havolasini UzQR'ga beradi (hujjat 2.4.7).
// Fonda ishlaydi: xato sotuvni to'xtatmaydi, invoys receipt_sent_at bo'sh qoladi.
func (s *Services) SendUzqrReceiptsForSale(saleId, receiptUrl string) {
	defer func() {
		if r := recover(); r != nil {
			s.log.Errorf("panic in SendUzqrReceiptsForSale(%s): %v\n%s", saleId, r, debug.Stack())
		}
	}()
	if receiptUrl == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*uzqrRequestTimeout)
	defer cancel()

	invoices, err := s.uzqrInvoicesBySale(ctx, s.db, saleId)
	if err != nil {
		return
	}
	var ps *domain.PaymentService
	for i := range invoices {
		inv := &invoices[i]
		if inv.Status != uzqrStatusPaid || inv.PayId == nil || inv.ReceiptSentAt != nil {
			continue
		}
		if ps == nil {
			if ps, err = s.uzqrPaymentService(ctx, s.db, inv.StoreId); err != nil || ps == nil {
				s.log.Errorf("uzqr receipt for sale %s: no payment service (err=%v)", saleId, err)
				return
			}
		}
		err := s.uzqrDo(ctx, ps.SecretKey, saleId, http.MethodPost, uzqrPathReceiptSend, nil,
			domain.UzqrReceiptSendDto{PayId: *inv.PayId, FiscalReceiptUrl: receiptUrl}, nil)
		if err != nil {
			s.log.Warnf("uzqr receipt/send for sale %s pay_id %s: %v", saleId, *inv.PayId, err)
			continue
		}
		_ = s.updateUzqrInvoice(ctx, s.db, inv.Id, map[string]any{
			"receipt_url":     receiptUrl,
			"receipt_sent_at": time.Now(),
		})
	}
}

// endregion
