package services

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/pharma-crm-backend/domain"
	"github.com/pharma-crm-backend/domain/constants"
	"gorm.io/gorm"
)

// Payment onlayn to'lovni (Click/Payme/Alif) o'tkazadi. paymentRef — provayderdagi to'lov id'si
// (Payme receipt._id, Click payment_id), xato yoki "natija noma'lum" holatida ham bo'lishi mumkin.
func (s *Services) Payment(
	ctx context.Context,
	tx *gorm.DB,
	sale *domain.Sale,
	fiscal *domain.FiscalData,
) (paymentRef string, err error) {

	if sale.Click > 0 {
		payService, err := s.GetPaymentServiceByStoreId(ctx, tx, sale.StoreId, constants.PaymentTypeClick)
		if err != nil {
			return "", err
		}
		res, err := s.ClickPass(ctx, payService, sale)
		if res != nil {
			paymentRef = res.PaymentId
		}
		if err != nil {
			return paymentRef, err
		}
		return paymentRef, nil
	}

	if sale.Payme > 0 {
		payService, err := s.GetPaymentServiceByStoreId(ctx, tx, sale.StoreId, constants.PaymentTypePayme)
		if err != nil {
			return "", err
		}
		token := s.generatePaymeToken(payService)

		res, err := s.CreateReceiptAndPay(ctx, sale, fiscal, token)
		paymentRef = res.Receipt.Id
		if err != nil {
			return paymentRef, err
		}
		return paymentRef, nil
	}

	if sale.Alif > 0 {
		payService, err := s.GetPaymentServiceByStoreId(ctx, tx, sale.StoreId, constants.PaymentTypeAlif)
		if err != nil {
			return "", err
		}
		_, err = s.AlifPay(ctx, payService, sale)
		if err != nil {
			return "", err
		}
		return "", nil
	}

	return "", nil
}

// hasOnlinePayment — sotuvda provayder orqali yechiladigan summa bormi (Payment() chaqiriladimi).
func hasOnlinePayment(sale *domain.Sale) bool {
	return sale.Click > 0 || sale.Payme > 0 || sale.Alif > 0
}

// isPaymentPending — to'lov natijasi noma'lum (202): Payme pending, Click "qabul qilindi",
// tarmoq xatosi. Bunday holatda to'lov turini almashtirish ham, qayta to'lash ham mumkin emas.
func isPaymentPending(err error) bool {
	if err == nil {
		return false
	}
	var de *domain.Error
	return errors.As(err, &de) && de.Code == http.StatusAccepted
}

// recheckPendingPayment — stage=7 (to'lov natijasi noma'lum) sotuvning to'lov holatini qayta tekshiradi.
// paid=true — pul yechilgan; err=nil va paid=false — to'lov o'tmagan (to'lov turini almashtirish mumkin);
// isPaymentPending(err) — hali noma'lum.
func (s *Services) recheckPendingPayment(ctx context.Context, tx *gorm.DB, sale *domain.Sale) (paid bool, err error) {
	if sale.Payme > 0 {
		if sale.PaymentReceiptId == "" {
			s.log.Errorf("pending payme sale %s has no payment_receipt_id", sale.Id)
			return false, domain.NewError(http.StatusAccepted, "payme.payment.pending")
		}
		payService, err := s.GetPaymentServiceByStoreId(ctx, tx, sale.StoreId, constants.PaymentTypePayme)
		if err != nil {
			return false, err
		}
		checkCtx, cancel := context.WithTimeout(ctx, constants.DefaultContextTimeout)
		defer cancel()

		state, err := s.CheckReceipt(checkCtx, sale.PaymentReceiptId, *sale, s.generatePaymeToken(payService))
		if err != nil {
			s.log.Errorf("receipts.check failed for pending sale %s: %v", sale.Id, err)
			return false, domain.PaymePendingError
		}
		switch state {
		case constants.PaymeReceiptStatePaid:
			return true, nil
		case constants.PaymeReceiptStateCreated, constants.PaymeReceiptStateCancelled, 21:
			// chek to'lanmagan yoki bekor qilingan — pul yechilmagan
			s.log.Infof("pending payme sale %s resolved as not paid, state=%d", sale.Id, state)
			return false, nil
		default:
			return false, domain.PaymePendingError
		}
	}

	if sale.Click > 0 {
		return s.recheckPendingClick(ctx, tx, sale)
	}

	// Alif: to'lov holatini tekshirish hali ulanmagan — sotuv stage=7 da qoladi, admin provayder
	// kabinetidan tekshirib qo'lda hal qiladi. Kassir to'lov turini almashtira olmaydi
	// (aks holda pul keyin yechilsa mijoz ikki marta to'laydi).
	return false, domain.NewError(http.StatusAccepted, "payment.pending.manual_check")
}

// tashkentZone — Click status_by_mti sanasi (YYYY-MM-DD) uchun mahalliy kun (UTC+5, yozgi vaqt yo'q)
var tashkentZone = time.FixedZone("Asia/Tashkent", 5*60*60)

// recheckPendingClick — stage=7 dagi Click to'lovining holati.
// payment_id ma'lum bo'lsa — GET /payment/status; bo'lmasa (click_pass ga javob kelmagan) —
// GET /payment/status_by_mti orqali bizning sale.Id (click_pass dagi transaction_id) bo'yicha topiladi.
// Har qanday aniq bo'lmagan javob "hali noma'lum" (202) — rad deb hisoblanmaydi.
func (s *Services) recheckPendingClick(ctx context.Context, tx *gorm.DB, sale *domain.Sale) (bool, error) {
	pending := domain.NewError(http.StatusAccepted, "click.payment.pending")

	click, err := s.GetPaymentServiceByStoreId(ctx, tx, sale.StoreId, constants.PaymentTypeClick)
	if err != nil {
		return false, err
	}

	paymentId := sale.PaymentReceiptId
	if paymentId == "" {
		// To'lov bugun yoki kecha (yarim tun atrofida) yaratilgan bo'lishi mumkin
		now := time.Now().In(tashkentZone)
		for _, day := range []time.Time{now, now.AddDate(0, 0, -1)} {
			res, err := s.ClickStatusByMerchantTransId(ctx, click, sale.Id, day)
			if err != nil {
				s.log.Warnf("click status_by_mti for sale %s (%s): %v", sale.Id, day.Format(time.DateOnly), err)
				continue
			}
			if res.PaymentId.String() != "" {
				paymentId = res.PaymentId.String()
				break
			}
		}
		if paymentId == "" {
			// Click'da topilmadi yoki javob noaniq. "Topilmadi" javobining aniq ko'rinishi staging'da
			// tasdiqlanmaguncha rad deb hisoblanmaydi — admin tekshiradi.
			s.log.Warnf("click payment not found by merchant_trans_id for pending sale %s", sale.Id)
			return false, pending
		}
		if err := s.updateSaleFields(ctx, tx, sale.Id, map[string]any{"payment_receipt_id": paymentId}); err != nil {
			return false, err
		}
		sale.PaymentReceiptId = paymentId
	}

	res, err := s.ClickCheckPaymentStatus(ctx, click, paymentId, sale.Id)
	if err != nil || res == nil || res.PaymentStatus == nil {
		s.log.Warnf("click payment status for pending sale %s (payment_id %s) unknown: %v", sale.Id, paymentId, err)
		return false, pending
	}

	switch status := *res.PaymentStatus; {
	case status == constants.ClickPaymentSucceedCode:
		return true, nil
	case status < 0:
		s.log.Infof("pending click sale %s resolved as not paid, payment_status=%d (%s)", sale.Id, status, res.ErrorNote)
		return false, nil
	default:
		// 0 — yaratilgan, 1 — qayta ishlanmoqda
		return false, pending
	}
}

// sendPaymeFiscalAsync — Payme chekiga fiskal ma'lumotni yuboradi (receipts.set_fiscal_data).
// Yangi oqimda (to'lov /final da) fiskal ma'lumot faqat epos-result da paydo bo'ladi.
func (s *Services) sendPaymeFiscalAsync(sale domain.Sale, fiscal domain.FiscalData) {
	if sale.Payme <= 0 || sale.PaymentReceiptId == "" || fiscal.FiscalSign == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()

		payService, err := s.GetPaymentServiceByStoreId(ctx, s.db, sale.StoreId, constants.PaymentTypePayme)
		if err != nil {
			s.log.Errorf("set_fiscal_data: could not get payme service for sale %s: %v", sale.Id, err)
			return
		}
		_, err = s.SetFiscalDataReceipt(
			ctx,
			domain.NewReceiptSetFiscalRequestDto(sale.PaymentReceiptId, fiscal),
			sale,
			s.generatePaymeToken(payService),
		)
		if err != nil {
			s.log.Errorf("set_fiscal_data failed for sale %s: %v", sale.Id, err)
		}
	}()
}

// Save payment request to database
func (h *Services) SaveRequest(ctx context.Context, req *domain.PaymentRequest) error {
	query := `
	INSERT INTO payment_requests (
		request_id, 
		method, 
		payload, 
		transaction_id, 
		payment_provider
		)
		VALUES (?, ?, ?, ?, ?)`
	err := h.db.WithContext(ctx).Exec(
		query,
		req.RequestId,
		req.Method,
		req.Payload,
		req.TransactionID,
		req.PaymentProvider).Error
	if err != nil {
		h.log.Warn("ERROR on saving payment request: %v", err)
		return err
	}
	return nil
}

// Save payment response to database
func (h *Services) SaveResponse(ctx context.Context, req *domain.PaymentRequest) error {
	err := h.db.Exec(
		`UPDATE 
			payment_requests 
		SET 
			response = ? 
		WHERE 
			transaction_id = ? AND 
			method = ?`,
		req.Response,
		req.TransactionID,
		req.Method,
	).Error
	if err != nil {
		h.log.Warn("ERROR on saving payment response: %v", err)
		return err
	}
	return nil
}

func (s *Services) GetPaymentTypesMap(ctx context.Context) ([]domain.PaymentType, error) {
	var res []domain.PaymentType
	err := s.db.WithContext(ctx).Find(&res).Error
	if err != nil {
		s.log.Errorf("could not get payment_types: %v", err)
		return nil, domain.InternalServerError
	}

	return res, nil
}
