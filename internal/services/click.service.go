package services

import (
	"context"
	"crypto/sha1"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/pharma-crm-backend/domain"
	"github.com/pharma-crm-backend/domain/constants"
	"github.com/pharma-crm-backend/pkg/utils"
)

// ClickPass implements PaymentService
func (s *Services) ClickPass(ctx context.Context, click *domain.PaymentService, sale *domain.Sale) (*domain.ClickPassResponse, error) {
	// Click Pass request body
	payload := domain.ClickPassRequest{
		ServiceId:     click.ServiceID,
		OtpData:       sale.OtpCode,
		CashboxCode:   sale.CashboxId,
		Amount:        sale.Click,
		TransactionId: sale.Id,
	}

	reqId, err := s.createClickRequestInDb(ctx, payload, constants.ActionClickPassCreate, sale.Id)
	if err != nil {
		return nil, err
	}
	// generate click pass auth token
	token := s.generateClickToken(click.SecretKey, click.MerchantUserID)

	// Prepare request body
	jsonBytes, err := json.Marshal(payload)
	if err != nil {
		s.log.Errorf("could not marshal create receipt payload: %v", err)
		return nil, domain.InternalServerError
	}
	// Send request to create receipt
	var response *http.Response
	if err := s.ClickRequest(
		&response,
		s.cfg.ClickApiUrl+constants.ClickPassCreatePath,
		jsonBytes,
		token,
	); err != nil {
		s.log.Errorf("could not send click_pass create request: %v", err)
		// Javob kelmadi (tarmoq/timeout/HTTP xato): Click to'lovni qabul qilgan-qilmagani noma'lum.
		// Darhol bizning sale.Id (transaction_id) bo'yicha qidiriladi; topilmasa — "natija noma'lum" (202):
		// rad deb hisoblansa kassir to'lov turini almashtiradi va mijozdan ikki marta pul olinishi mumkin.
		unknown := domain.NewError(http.StatusAccepted, "click.payment.unknown")
		res, err := s.clickFindByMerchantTransId(ctx, click, sale.Id)
		if err != nil || res == nil {
			return nil, unknown
		}
		result := domain.ClickPassResponse{PaymentId: res.PaymentId.String()}
		return &result, s.clickResolveNow(ctx, click, sale.Id, &result, unknown)
	}

	defer utils.Close(response.Body, s.log)

	result, bytes, err := DecodeClickResponse[domain.ClickPassResponse](response.Body)
	_ = s.updateClickRequestInDb(ctx, reqId, bytes, constants.ActionClickPassCreate)
	if err != nil {
		s.log.Errorf("could not decode create click_pass response: %v", err)
		// "Платеж принят на обработку" / "уже существует" / "ранее был принят" (202): prod'da 60 kunda
		// 146 ta shunday payment_id ning hammasi Click'da yakuniy rad bo'lib chiqqan. Darhol holat so'raladi —
		// rad bo'lsa oddiy xato qaytadi (kassir to'lov turini almashtiradi), noma'lum bo'lsagina 202 qoladi.
		if isPaymentPending(err) && result.PaymentId != "" {
			return &result, s.clickResolveNow(ctx, click, sale.Id, &result, err)
		}
		return &result, err
	}

	return &result, nil
}

// clickResolveSettle — Click "qabul qilindi" deganidan keyin holat so'rashdan oldingi kutish
const clickResolveSettle = 1500 * time.Millisecond

// clickResolveNow — click_pass natijasi noma'lum bo'lganda to'lov holatini darhol so'raydi
// (GET /payment/status). payment_status=2 — nil (to'lov o'tdi, result yangilanadi);
// <0 — oddiy rad xatosi (4xx); 0/1 yoki javob yo'q — pendingErr (202) o'zgarmasdan qaytadi.
func (s *Services) clickResolveNow(
	ctx context.Context,
	click *domain.PaymentService,
	saleId string,
	result *domain.ClickPassResponse,
	pendingErr error,
) error {
	select {
	case <-ctx.Done():
		return pendingErr
	case <-time.After(clickResolveSettle):
	}

	res, err := s.ClickCheckPaymentStatus(ctx, click, result.PaymentId, saleId)
	if err != nil || res == nil || res.PaymentStatus == nil {
		s.log.Warnf("click status right after click_pass for sale %s (payment_id %s) unknown: %v", saleId, result.PaymentId, err)
		return pendingErr
	}

	status := *res.PaymentStatus
	result.PaymentStatus = status
	switch {
	case status == constants.ClickPaymentSucceedCode:
		s.log.Infof("click payment %s for sale %s confirmed by status check", result.PaymentId, saleId)
		result.ErrorCode = 0
		return nil
	case status < 0:
		// Yakuniy rad. Kassirga Click'ning asl sababi ko'rsatiladi (status javobida bo'lsa — o'sha,
		// bo'lmasa click_pass dagi xabar), kod — payment_status.
		note := res.ErrorNote
		if note == "" || strings.EqualFold(note, "success") {
			note = result.ErrorNote
		}
		s.log.Infof("click payment %s for sale %s declined, payment_status=%d (%s)", result.PaymentId, saleId, status, note)
		return clickDeclinedError(status, note)
	default:
		return pendingErr
	}
}

// clickDeclinedError — holat so'rovi tasdiqlagan rad: "qabul qilindi" degan matn kassirni chalg'itmasligi
// uchun 202 emas, 402 (mablag' yetmaydi) yoki 424 qaytadi.
func clickDeclinedError(status int, note string) *domain.Error {
	httpCode := http.StatusFailedDependency
	if strings.Contains(note, clickInsufficientFundsNote) {
		httpCode = domain.InsufficientFunds.Code
	}
	if note == "" || clickNoteIsPending(note) {
		note = "Click: платеж не проведен"
	}
	return domain.NewError(httpCode, fmt.Sprintf("%s (click %d)", note, status))
}

// clickFindByMerchantTransId — click_pass ga javob kelmaganda to'lovni sale.Id bo'yicha qidiradi
// (bugungi, Toshkent kuni). Topilmasa yoki javob aniq bo'lmasa — nil.
func (s *Services) clickFindByMerchantTransId(ctx context.Context, click *domain.PaymentService, saleId string) (*domain.ClickPaymentStatusResponse, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(clickResolveSettle):
	}
	res, err := s.ClickStatusByMerchantTransId(ctx, click, saleId, time.Now().In(tashkentZone))
	if err != nil {
		return nil, err
	}
	if res.PaymentId.String() == "" || res.PaymentId.String() == "0" {
		return nil, nil
	}
	return res, nil
}

// ClickCheckPaymentStatus — to'lov holati payment_id bo'yicha.
// GET /payment/status/:service_id/:payment_id (docs.click.uz → Merchant API → Click Pass).
// payment_status: <0 xato, 0 yaratilgan, 1 qayta ishlanmoqda, 2 muvaffaqiyatli.
func (s *Services) ClickCheckPaymentStatus(ctx context.Context, click *domain.PaymentService, paymentId, saleId string) (*domain.ClickPaymentStatusResponse, error) {
	path := fmt.Sprintf("/payment/status/%d/%s", click.ServiceID, url.PathEscape(paymentId))
	return s.clickMerchantRequest(ctx, click, http.MethodGet, path, constants.ActionClickPassCheck, saleId)
}

// ClickStatusByMerchantTransId — to'lovni bizning id (click_pass dagi transaction_id = sale.Id) va
// to'lov sanasi bo'yicha topadi. payment_id bizga kelmagan holat (tarmoq xatosi) uchun.
// GET /payment/status_by_mti/:service_id/:merchant_trans_id/YYYY-MM-DD (docs.click.uz → Merchant API → Запросы).
// Javobda payment_status yo'q — faqat payment_id; holat keyin ClickCheckPaymentStatus bilan olinadi.
func (s *Services) ClickStatusByMerchantTransId(ctx context.Context, click *domain.PaymentService, saleId string, date time.Time) (*domain.ClickPaymentStatusResponse, error) {
	path := fmt.Sprintf("/payment/status_by_mti/%d/%s/%s", click.ServiceID, url.PathEscape(saleId), date.Format(time.DateOnly))
	return s.clickMerchantRequest(ctx, click, http.MethodGet, path, constants.ActionClickPassCheck, saleId)
}

// ClickPassCancelPayment — to'lovni bekor qilish (pul mijozga qaytadi).
// DELETE /payment/reversal/:service_id/:payment_id. Shartlar (hujjat): to'lov muvaffaqiyatli bo'lgan,
// joriy oy ichida (o'tgan oyniki — faqat oyning 1-kuni), onlayn karta; UZCARD rad etishi mumkin.
func (s *Services) ClickPassCancelPayment(ctx context.Context, click *domain.PaymentService, paymentId, saleId string) (*domain.ClickPaymentStatusResponse, error) {
	path := fmt.Sprintf("/payment/reversal/%d/%s", click.ServiceID, url.PathEscape(paymentId))
	return s.clickMerchantRequest(ctx, click, http.MethodDelete, path, constants.ActionClickPassCancel, saleId)
}

// clickMerchantRequest — Click Merchant API'ga body'siz so'rov (GET/DELETE). So'rov va javob
// payment_requests ga yoziladi. Click error_code < 0 qaytarsa — javob ham, xato ham qaytadi.
func (s *Services) clickMerchantRequest(
	ctx context.Context,
	click *domain.PaymentService,
	method, path, action, saleId string,
) (*domain.ClickPaymentStatusResponse, error) {
	reqId, err := s.createClickRequestInDb(ctx, map[string]any{"method": method, "path": path}, action, saleId)
	if err != nil {
		return nil, err
	}

	reqCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, method, s.cfg.ClickApiUrl+path, nil)
	if err != nil {
		return nil, fmt.Errorf("click %s %s: create request: %w", method, path, err)
	}
	req.Header.Set(constants.HeaderAuth, s.generateClickToken(click.SecretKey, click.MerchantUserID))
	req.Header.Set(constants.HeaderContentType, constants.ContentTypeJson)
	req.Header.Set("Accept", constants.ContentTypeJson)

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("click %s %s: %w", method, path, err)
	}
	defer utils.Close(resp.Body, s.log)

	body, err := io.ReadAll(resp.Body)
	_ = s.updateClickRequestInDb(ctx, reqId, body, action)
	if err != nil {
		return nil, fmt.Errorf("click %s %s: read body: %w", method, path, err)
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		return nil, fmt.Errorf("click %s %s: status %d, body: %s", method, path, resp.StatusCode, string(body))
	}

	var result domain.ClickPaymentStatusResponse
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("click %s %s: decode: %w", method, path, err)
	}
	if result.ErrorCode < 0 {
		return &result, fmt.Errorf("click %s %s: error_code %d: %s", method, path, result.ErrorCode, result.ErrorNote)
	}
	return &result, nil
}

// Generate click pass and uzum fast pay auth token
func (h *Services) generateClickToken(secretKey string, merchantUserId int) string {
	timestamp := strconv.FormatInt(time.Now().Unix(), 10)
	digest := sha1.Sum([]byte(timestamp + secretKey))
	digestStr := fmt.Sprintf("%x", digest)
	return fmt.Sprintf("%d:%s:%s", merchantUserId, digestStr, timestamp)
}

func (s *Services) createClickRequestInDb(ctx context.Context, payload any, method string, saleId string) (int, error) {
	var seqId int

	// Prepare payload
	payloadDb, err := json.Marshal(payload)
	if err != nil {
		s.log.Errorf("could not marshal payme payload: %v", err)
		return seqId, err
	}
	query := `
	INSERT INTO payment_requests (method, payload, transaction_id, payment_provider) VALUES (?, ?, ?, ?) RETURNING seq_id`
	err = s.db.WithContext(ctx).Raw(
		query,
		method,
		payloadDb,
		saleId,
		constants.PaymentTypeClick,
	).Scan(&seqId).Error
	if err != nil {
		s.log.Errorf("could not create click request (%s) for sale %s in db: %v", method, saleId, err)
		return seqId, err
	}

	return seqId, nil
}

func (s *Services) updateClickRequestInDb(ctx context.Context, id int, response []byte, method string) error {
	err := s.db.WithContext(ctx).Exec(
		"UPDATE payment_requests SET response = ? WHERE seq_id = ? AND method = ?",
		response, id, method,
	).Error
	if err != nil {
		s.log.Errorf("could not update click request in db: %v", err)
		return err
	}

	return nil
}

func DecodeClickResponse[T any](r io.Reader) (domain.ClickPassResponse, []byte, error) {
	var result domain.ClickPassResponse

	response, err := io.ReadAll(r)
	if err != nil {
		return result, response, err
	}

	if err := json.Unmarshal(response, &result); err != nil {
		return result, response, err
	}

	if result.ErrorCode < 0 {
		return result, response, clickErrorToDomain(result.ErrorCode, result.ErrorNote)
	}

	return result, response, nil
}

// clickInsufficientFundsNote — Click'ning "mablag' yetmaydi" xabari (error_note).
const clickInsufficientFundsNote = "Недостаточно средств"

// clickPendingNotes — manfiy error_code bilan kelsa ham rad EMAS: to'lov Click'da qabul qilingan
// yoki qayta ishlanmoqda, pul keyinroq yechilishi mumkin (prod payment_requests da ~4000 ta holat).
var clickPendingNotes = []string{
	"принят на обработку", // Платеж принят на обработку
	"уже существует",      // Платёж уже существует и обрабатывается / Введеный платеж уже существует
	"ранее был принят",    // Платеж ранее был принят
}

// clickErrorToDomain Click xatosini domain xatosiga aylantiradi (Payme'dagi paymeErrorToDomain kabi).
// Xabar Click'ning error_note'i o'zgarmagan holda qaytadi — kassir aniq sababni ko'radi
// ("Недостаточно средств на счете (click -5024)"), "click.not.operational" emas.
// Click bir kod ostida turli sabablarni qaytaradi (-5024 ham "Недостаточно средств",
// ham "Ошибка при списании с кошелька"), shuning uchun HTTP kodi error_note matniga qarab beriladi:
// "qabul qilindi/qayta ishlanmoqda" — 202 (natija noma'lum), "mablag' yetmaydi" — 402, qolgani — 424.
func clickErrorToDomain(code int, note string) *domain.Error {
	httpCode := http.StatusFailedDependency
	switch {
	case clickNoteIsPending(note):
		httpCode = http.StatusAccepted
	case strings.Contains(note, clickInsufficientFundsNote):
		httpCode = domain.InsufficientFunds.Code
	}

	if note == "" {
		note = domain.ClickNotOperationalError.Message
	}

	return domain.NewError(httpCode, fmt.Sprintf("%s (click %d)", note, code))
}

func clickNoteIsPending(note string) bool {
	lower := strings.ToLower(note)
	for _, p := range clickPendingNotes {
		if strings.Contains(lower, p) {
			return true
		}
	}
	return false
}
