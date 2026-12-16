package services

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/pharma-crm-backend/domain"
	"github.com/pharma-crm-backend/domain/constants"
	"github.com/pharma-crm-backend/pkg/utils"
)

func (s *Services) CreateReceiptAndPay(
	ctx context.Context,
	sale *domain.Sale,
	fiscal *domain.FiscalData,
	token string,
) (domain.ReceiptCreateResponseDto, error) {
	var response domain.ReceiptCreateResponseDto

	createDto := domain.NewReceiptCreateRequestDto(
		utils.Abs(int(sale.Payme)),
		strconv.Itoa(sale.SaleNumber),
	)
	var createReceiptBody domain.Receiptable = createDto

	// Qayta urinish (eski oqimda stage=6 dan, tax_free da pending'dan keyin): oldingi chek to'langan yoki
	// hali jarayonda bo'lsa yangi chek YARATILMAYDI — aks holda mijozdan ikki marta yechiladi.
	if prev, handled, err := s.reusePreviousPaymeReceipt(ctx, sale, fiscal, token, createDto.Amount); handled {
		return prev, err
	}

	// Create receipt and pay
	receipt, err := s.CreateReceipt(
		ctx,
		createReceiptBody,
		*sale,
		token,
	)
	if err != nil {
		return response, err
	}

	response, err = s.PayReceipt(
		ctx,
		domain.NewReceiptPayRequestDto(
			receipt.Receipt.Id,
			sale.OtpCode,
		),
		*sale,
		token,
	)
	// Chek id'si xato/pending holatda ham qaytadi — keyin receipts.check / set_fiscal_data uchun kerak
	if response.Receipt.Id == "" {
		response.Receipt.Id = receipt.Receipt.Id
	}
	if err != nil {
		return response, err
	}

	// set fiscal data
	if fiscal != nil {
		go s.SetFiscalDataReceipt(
			ctx, domain.NewReceiptSetFiscalRequestDto(
				receipt.Receipt.Id,
				*fiscal,
			),
			*sale,
			token,
		)
	}

	return response, nil
}

// reusePreviousPaymeReceipt — shu sotuv uchun oldin yaratilgan Payme chekining holatini tekshiradi.
// handled=false — oldingi chek yo'q, to'lanmagan (0) yoki bekor qilingan (50/21): odatdagidek yangi chek
// yaratiladi (avvalgi xatti-harakat). handled=true:
//   - 4 (to'langan), summa bir xil → o'sha chek muvaffaqiyatli to'lov sifatida qaytadi, yangisi yaratilmaydi;
//   - 4, summa boshqa → 409, qo'lda hal qilinadi (mijoz eski summani to'lagan);
//   - 1/2/3/5 (jarayonda / hold) yoki Payme'ga ulanib bo'lmadi → 202 pending.
func (s *Services) reusePreviousPaymeReceipt(
	ctx context.Context,
	sale *domain.Sale,
	fiscal *domain.FiscalData,
	token string,
	amount int,
) (domain.ReceiptCreateResponseDto, bool, error) {
	var resp domain.ReceiptCreateResponseDto

	var prev struct {
		ReceiptId string `gorm:"column:receipt_id"`
		Amount    int64  `gorm:"column:amount"`
	}
	err := s.db.WithContext(ctx).Raw(`
		SELECT response->'result'->'receipt'->>'_id'                 AS receipt_id,
		       COALESCE((payload->'params'->>'amount')::bigint, 0)    AS amount
		FROM payment_requests
		WHERE transaction_id = ? AND method = ? AND payment_provider = ?
		  AND COALESCE(response->'result'->'receipt'->>'_id', '') <> ''
		ORDER BY seq_id DESC
		LIMIT 1`,
		sale.Id, constants.ActionCreateReceipt, constants.PaymentTypePayme,
	).Scan(&prev).Error
	if err != nil {
		s.log.Errorf("could not get previous payme receipt for sale %s: %v", sale.Id, err)
		return resp, true, domain.InternalServerError
	}
	if prev.ReceiptId == "" {
		return resp, false, nil // birinchi urinish
	}

	state, err := s.CheckReceipt(ctx, prev.ReceiptId, *sale, token)
	if err != nil {
		if err == domain.InternalServerError {
			// Payme'ga ulanib bo'lmadi — oldingi chek holati noma'lum, yangisini yaratish xavfli
			s.log.Warnf("previous payme receipt %s check failed for sale %s, pending", prev.ReceiptId, sale.Id)
			return resp, true, domain.PaymePendingError
		}
		// Payme chek bo'yicha xato qaytardi (eskirgan/topilmadi) — undan foydalanib bo'lmaydi
		s.log.Warnf("previous payme receipt %s unusable for sale %s: %v", prev.ReceiptId, sale.Id, err)
		return resp, false, nil
	}

	switch state {
	case constants.PaymeReceiptStateCreated, constants.PaymeReceiptStateCancelled, 21:
		return resp, false, nil
	case constants.PaymeReceiptStatePaid:
		if prev.Amount != int64(amount) {
			s.log.Errorf("previous payme receipt %s for sale %s is PAID with amount %d, current amount %d",
				prev.ReceiptId, sale.Id, prev.Amount, amount)
			return resp, true, domain.NewError(http.StatusConflict, fmt.Sprintf(
				"payme.previous.receipt.paid (receipt %s, amount %d)", prev.ReceiptId, prev.Amount/constants.SumsToTiyns))
		}
		s.log.Infof("previous payme receipt %s for sale %s already paid, reusing", prev.ReceiptId, sale.Id)
		resp.Receipt.Id = prev.ReceiptId
		if fiscal != nil {
			go s.SetFiscalDataReceipt(ctx, domain.NewReceiptSetFiscalRequestDto(prev.ReceiptId, *fiscal), *sale, token)
		}
		return resp, true, nil
	default:
		s.log.Warnf("previous payme receipt %s for sale %s still processing, state=%d", prev.ReceiptId, sale.Id, state)
		resp.Receipt.Id = prev.ReceiptId
		return resp, true, domain.PaymePendingError
	}
}

func (s *Services) CreateReceipt(
	ctx context.Context,
	receipt domain.Receiptable,
	sale domain.Sale,
	token string,
) (domain.ReceiptCreateResponseDto, error) {
	var result domain.PaymeResponseWrapper[domain.ReceiptCreateResponseDto]

	// Prepare payload
	payload, err := s.newPaymePayloadWrapper(
		ctx,
		constants.ActionCreateReceipt,
		sale.Id,
		receipt,
	)
	if err != nil {
		return result.Result, domain.InternalServerError
	}

	// Prepare request body
	jsonBytes, err := json.Marshal(payload)
	if err != nil {
		s.log.Errorf("could not marshal create receipt payload: %v", err)
		return result.Result, domain.InternalServerError
	}

	// Send request to create receipt
	var response *http.Response
	if err := s.PaymeRequest(
		&response, s.cfg.PaymeApiUrl, jsonBytes, token,
	); err != nil {
		s.log.Errorf("could not send create receipt request: %v", err)
		return result.Result, domain.InternalServerError
	}
	defer utils.Close(response.Body, s.log)

	// Decode response
	result, bytes, err := DecodePaymeResponse[domain.ReceiptCreateResponseDto](response.Body)
	_ = s.updatePaymeRequestInDb(ctx, payload.Id, bytes, constants.ActionCreateReceipt)
	if err != nil {
		s.log.Errorf("could not decode create receipt response: %v", err)
		return result.Result, err
	}

	return result.Result, nil
}

func (s *Services) PayReceipt(
	ctx context.Context,
	data domain.ReceiptPayRequestDto,
	sale domain.Sale,
	token string,
) (domain.ReceiptCreateResponseDto, error) {
	var result domain.PaymeResponseWrapper[domain.ReceiptCreateResponseDto]
	payload, err := s.newPaymePayloadWrapper(
		ctx,
		constants.ActionPayReceipt,
		sale.Id,
		data,
	)
	if err != nil {
		return result.Result, domain.InternalServerError
	}

	// Prepare request body
	jsonBytes, err := json.Marshal(payload)
	if err != nil {
		s.log.Errorf("could not marshal pay receipt payload: %v", err)
		return result.Result, domain.InternalServerError
	}

	var response *http.Response
	payErr := s.PaymePayReceiptRequest(ctx, &response, s.cfg.PaymeApiUrl, jsonBytes, token)
	if payErr != nil {
		s.log.Errorf("could not send pay receipt request: %v", payErr)
		// Javob umuman kelmadi (tarmoq/timeout): natija noma'lum, holat tekshiriladi
		return s.checkReceiptAfterPayFailure(ctx, data.Id, sale, token, payErr, false)
	}
	defer utils.Close(response.Body, s.log)

	// Decode response
	result, bytes, err := DecodePaymeResponse[domain.ReceiptCreateResponseDto](response.Body)
	_ = s.updatePaymeRequestInDb(ctx, payload.Id, bytes, constants.ActionPayReceipt)
	if err != nil {
		s.log.Errorf("could not decode pay receipt response: %v", err)
		if result.Error.Valid && isPaymeBusinessErrorCode(result.Error.Value.Code) {
			return result.Result, err
		}
		// result.Error.Valid — Payme javob berdi va rad etdi (masalan -32999, -31260):
		// chek state=0 bo'lsa bu yakuniy rad, pending emas
		return s.checkReceiptAfterPayFailure(ctx, data.Id, sale, token, err, result.Error.Valid)
	}

	return result.Result, nil
}

// isPaymeBusinessErrorCode — Payme'ning aniq biznes rad etishlari (OTP, karta, mablag',
// servis ishlamayapti): chek to'lanmagani aniq, receipts.check shart emas.
func isPaymeBusinessErrorCode(code int) bool {
	return paymeKnownError(code) != nil
}

// paymeKnownError tanilgan Payme kodlarini mavjud domain xatolariga xaritalaydi.
// Faqat HTTP kodi va zaxira xabar uchun ishlatiladi — javobga Payme'ning o'z xabari chiqadi.
func paymeKnownError(code int) *domain.Error {
	switch code {
	case constants.PaymeServerNotOperationalErrorCode, constants.PaymeTemporarilyUnavailableErrorCode:
		return domain.PaymeNotOperationalError
	case constants.PaymeIncorrectOTPError:
		return domain.IncorrectOTPError
	case constants.PaymeCardNotFoundError:
		return domain.CardNotFoundError
	case constants.PaymeInvalidExpiryDateErrorCode:
		return domain.IncorrectCardExpiryDateError
	case constants.PaymeOTPExpiredErrorCode:
		return domain.OTPExpiredError
	case constants.PaymeInsufficientFundsErrorCode:
		return domain.InsufficientFunds
	default:
		return nil
	}
}

// paymeErrorToDomain Payme JSON-RPC xatosini domain xatosiga aylantiradi.
// HTTP kodi tanilgan xato turidan olinadi (402 mablag' yetmaydi, 400 noto'g'ri OTP, 408 OTP
// muddati o'tgan, ...), notanish kodlar uchun 424. Xabar esa Payme'niki o'zgarmagan holda
// qaytadi — kassir aniq sababni ko'radi ("Недостаточно денег на карте (payme -31630)"),
// kalit so'z ("insufficient.funds") emas. Payme xabar bermasa tanilgan xatoning kaliti qoladi.
func paymeErrorToDomain(code int, message string) *domain.Error {
	base := paymeKnownError(code)

	httpCode := http.StatusFailedDependency
	if base != nil {
		httpCode = base.Code
	}
	if message == "" {
		if base != nil {
			message = base.Message
		} else {
			message = "payme error"
		}
	}

	return domain.NewError(httpCode, fmt.Sprintf("%s (payme %d)", message, code))
}

const (
	paymeCheckAttempts   = 3               // receipts.check: birinchi + 2 ta qayta so'rov
	paymeCheckRetryDelay = 2 * time.Second // qayta so'rovlar orasidagi kutish
)

// paymeReceiptStateFinal — receipts.check holati yakuniymi (qayta so'rash shart emas).
// 0 faqat Payme pay'ni aniq rad etgandan keyin yakuniy; tarmoq xatosida u hali o'zgarishi mumkin.
func paymeReceiptStateFinal(state int, paymeRejected bool) bool {
	switch state {
	case constants.PaymeReceiptStatePaid, constants.PaymeReceiptStateCancelled, 21:
		return true
	case constants.PaymeReceiptStateCreated:
		return paymeRejected
	default:
		return false
	}
}

// paymeRejected — receipts.pay ga Payme aniq `error` javob qaytargan (javob kelgan, u rad etgan).
// false bo'lsa javob umuman kelmagan (tarmoq/timeout) va natija noma'lum.
func (s *Services) checkReceiptAfterPayFailure(
	ctx context.Context,
	receiptId string,
	sale domain.Sale,
	token string,
	originalErr error,
	paymeRejected bool,
) (domain.ReceiptCreateResponseDto, error) {
	var empty domain.ReceiptCreateResponseDto
	s.log.Infof("receipts.pay failed for sale %s, checking via receipts.check", sale.Id)

	// Chek "jarayonda" (1/2/3/5) yoki check o'tmagan bo'lsa — bir necha soniyadan keyin yana so'raladi:
	// ko'p holatda to'lov shu orada yakunlanadi va sotuv pending'da qolmaydi. Yakuniy holatlar
	// (4, 50/21, rad etilgandan keyingi 0) birinchi javobdayoq qaytadi — oldingi xatti-harakat.
	var state int
	var err error
	for attempt := 0; attempt < paymeCheckAttempts; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
			case <-time.After(paymeCheckRetryDelay):
			}
			if ctx.Err() != nil {
				break
			}
		}
		state, err = s.CheckReceipt(ctx, receiptId, sale, token)
		if err == nil && paymeReceiptStateFinal(state, paymeRejected) {
			break
		}
	}
	if err != nil {
		s.log.Errorf("receipts.check also failed for sale %s: %v", sale.Id, err)
		return empty, domain.PaymePendingError
	}

	switch state {
	case constants.PaymeReceiptStatePaid:
		// to'lov tasdiqlandi
		s.log.Infof("receipts.check confirmed payment for sale %s (receipt: %s, state: %d)", sale.Id, receiptId, state)
		return empty, nil
	case constants.PaymeReceiptStateCancelled, 21:
		// payme tomonidan bekor qilindi — originalErr qaytariladi, tx rollback bo'ladi
		s.log.Warnf("receipts.check: receipt cancelled for sale %s, state=%d", sale.Id, state)
		return empty, originalErr
	case constants.PaymeReceiptStateCreated:
		if paymeRejected {
			// Payme aniq rad etdi va chek hali to'lanmagan (state=0): bu yakuniy xato,
			// hech narsa jarayonda emas — Payme xabari qaytadi (424), kassir to'lov turini
			// almashtira oladi. Tarmoq xatosida esa (paymeRejected=false) pending qoladi.
			s.log.Warnf("receipts.check: receipt not paid after payme rejection for sale %s, returning error: %v", sale.Id, originalErr)
			return empty, originalErr
		}
		s.log.Warnf("receipts.check: receipt still processing for sale %s, state=%d, marking as pending", sale.Id, state)
		return empty, domain.PaymePendingError
	default:
		// state 1,2,3,5... — hali jarayonda (hold bo'lishi mumkin), pending sifatida saqlash
		s.log.Warnf("receipts.check: receipt still processing for sale %s, state=%d, marking as pending", sale.Id, state)
		return empty, domain.PaymePendingError
	}
}

func (s *Services) CheckReceipt(
	ctx context.Context,
	receiptId string,
	sale domain.Sale,
	token string,
) (int, error) {
	var result domain.PaymeResponseWrapper[domain.ReceiptCheckResponseDto]

	payload, err := s.newPaymePayloadWrapper(
		ctx,
		constants.ActionCheckReceipt,
		sale.Id,
		domain.ReceiptCheckRequestDto{Id: receiptId},
	)
	if err != nil {
		return 0, domain.InternalServerError
	}

	jsonBytes, err := json.Marshal(payload)
	if err != nil {
		s.log.Errorf("could not marshal check receipt payload: %v", err)
		return 0, domain.InternalServerError
	}

	var response *http.Response
	if err := s.PaymeRequest(&response, s.cfg.PaymeApiUrl, jsonBytes, token); err != nil {
		s.log.Errorf("could not send check receipt request: %v", err)
		return 0, domain.InternalServerError
	}
	defer utils.Close(response.Body, s.log)

	result, bytes, err := DecodePaymeResponse[domain.ReceiptCheckResponseDto](response.Body)
	_ = s.updatePaymeRequestInDb(ctx, payload.Id, bytes, constants.ActionCheckReceipt)
	if err != nil {
		s.log.Errorf("could not decode check receipt response: %v", err)
		return 0, err
	}

	return result.Result.State, nil
}

func (s *Services) CancelReceipt(
	ctx context.Context,
	data domain.ReceiptCancelRequestDto,
	sale domain.Sale,
	token string,
) (domain.ReceiptCreateResponseDto, error) {
	var result domain.PaymeResponseWrapper[domain.ReceiptCreateResponseDto]
	payload, err := s.newPaymePayloadWrapper(
		ctx,
		constants.ActionCancelReceipt,
		sale.Id,
		data,
	)
	if err != nil {
		return result.Result, domain.InternalServerError
	}

	// Prepare request body
	jsonBytes, err := json.Marshal(payload)
	if err != nil {
		s.log.Errorf("could not marshal cancel receipt payload: %v", err)
		return result.Result, domain.InternalServerError
	}

	// Send request to hold receipt
	var response *http.Response
	if err := s.PaymeRequest(
		&response, s.cfg.PaymeApiUrl, jsonBytes, token,
	); err != nil {
		s.log.Errorf("could not send cancel receipt request: %v", err)
		return result.Result, domain.InternalServerError
	}
	defer utils.Close(response.Body, s.log)

	// Decode response
	result, bytes, err := DecodePaymeResponse[domain.ReceiptCreateResponseDto](response.Body)
	_ = s.updatePaymeRequestInDb(ctx, payload.Id, bytes, constants.ActionCancelReceipt)
	if err != nil {
		s.log.Errorf("could not decode cancel receipt response: %v", err)
		return result.Result, err
	}

	return result.Result, nil
}

func (s *Services) SetFiscalDataReceipt(
	ctx context.Context,
	data domain.ReceiptSetFiscalRequestDto,
	sale domain.Sale,
	token string,
) (domain.ReceiptCreateResponseDto, error) {
	var result domain.PaymeResponseWrapper[domain.ReceiptCreateResponseDto]
	payload, err := s.newPaymePayloadWrapper(
		ctx,
		constants.ActionSetFiscalData,
		sale.Id,
		data,
	)
	if err != nil {
		return result.Result, domain.InternalServerError
	}

	// Prepare request body
	jsonBytes, err := json.Marshal(payload)
	if err != nil {
		s.log.Errorf("could not marshal pay receipt payload: %v", err)
		return result.Result, domain.InternalServerError
	}

	var response *http.Response
	if err := s.PaymeRequest(
		&response, s.cfg.PaymeApiUrl, jsonBytes, token,
	); err != nil {
		s.log.Errorf("could not send pay receipt request: %v", err)
		return result.Result, domain.InternalServerError
	}
	defer utils.Close(response.Body, s.log)

	// Decode response
	result, bytes, err := DecodePaymeResponse[domain.ReceiptCreateResponseDto](response.Body)
	_ = s.updatePaymeRequestInDb(ctx, payload.Id, bytes, constants.ActionSetFiscalData)
	if err != nil {
		s.log.Errorf("could not decode pay receipt response: %v", err)
		return result.Result, err
	}

	return result.Result, nil
}

func (s *Services) newPaymePayloadWrapper(ctx context.Context, method, saleId string, params any) (domain.PaymePayloadWrapper[any], error) {
	// Create payload
	payload := domain.PaymePayloadWrapper[any]{Method: method, Params: params}

	id, err := s.createPaymeRequestInDb(payload, saleId)
	if err != nil {
		return payload, err
	}

	payload.Id = id

	return payload, nil
}

func (s *Services) createPaymeRequestInDb(payload domain.PaymePayloadWrapper[any], saleId string) (int, error) {
	var seqId int

	// Prepare payload
	payloadDb, err := json.Marshal(payload)
	if err != nil {
		s.log.Errorf("could not marshal payme payload: %v", err)
		return seqId, err
	}
	query := `
	INSERT INTO payment_requests (method, payload, transaction_id, payment_provider) VALUES (?, ?, ?, ?) RETURNING seq_id`
	err = s.db.Raw(
		query,
		payload.Method,
		payloadDb,
		saleId,
		constants.PaymentTypePayme,
	).Scan(&seqId).Error
	if err != nil {
		s.log.Errorf("could not create payme request(%d) in db: %v", payload.Id, err)
		return seqId, err
	}

	return seqId, nil
}

func (s *Services) updatePaymeRequestInDb(ctx context.Context, id int, response []byte, method string) error {
	err := s.db.Exec(
		"UPDATE payment_requests SET response = ? WHERE seq_id = ? AND method = ?",
		response, id, method,
	).Error
	if err != nil {
		s.log.Errorf("could not update payme request in db: %v", err)
		return err
	}

	return nil
}

func DecodePaymeResponse[T any](r io.Reader) (domain.PaymeResponseWrapper[T], []byte, error) {
	var result domain.PaymeResponseWrapper[T]

	response, err := io.ReadAll(r)
	if err != nil {
		return result, response, err
	}

	if err := json.Unmarshal(response, &result); err != nil {
		return result, response, err
	}

	if result.Error.Valid {
		// paymeErr := domain.NewError(
		// 	http.StatusFailedDependency,
		// 	fmt.Sprintf("%s (payme %d)", result.Error.Value.Message, result.Error.Value.Code),
		// )

		// // Convert payme errors to out own
		// switch result.Error.Value.Code {
		// case constants.PaymeServerNotOperationalErrorCode, constants.PaymeTemporarilyUnavailableErrorCode:
		// 	return result, response, domain.PaymeNotOperationalError
		// case constants.PaymeIncorrectOTPError:
		// 	return result, response, domain.IncorrectOTPError
		// case constants.PaymeCardNotFoundError:
		// 	return result, response, domain.CardNotFoundError
		// case constants.PaymeInvalidExpiryDateErrorCode:
		// 	return result, response, domain.IncorrectCardExpiryDateError
		// case constants.PaymeOTPExpiredErrorCode:
		// 	return result, response, domain.OTPExpiredError
		// case constants.PaymeInsufficientFundsErrorCode:
		// 	return result, response, domain.InsufficientFunds
		// default:
		// 	return result, response, paymeErr
		// }
		
		// Payme xatosi: HTTP kodi tanilgan turga qarab, xabar Payme'niki (paymeErrorToDomain).
		return result, response, paymeErrorToDomain(result.Error.Value.Code, result.Error.Value.Message)
	}

	return result, response, nil
}

func (s *Services) generatePaymeToken(payService *domain.PaymentService) string {
	return payService.CashboxId + ":" + payService.SecretKey
}
