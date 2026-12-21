package domain

import (
	"bytes"
	"encoding/json"
	"time"
)

// UzQR (Yagona QR) — POS API, "ТИ UzQR API POS 1.2"

// UzqrInvoiceRequest — kassa: sotuv uchun dinamik QR yaratish
type UzqrInvoiceRequest struct {
	SaleId string  `json:"sale_id" binding:"required"`
	Amount float64 `json:"amount" binding:"required" example:"125000"`
}

// UzqrSaleRequest — kassa: sotuvning joriy invoysi ustida amal (bekor qilish)
type UzqrSaleRequest struct {
	SaleId string `json:"sale_id" binding:"required"`
}

// UzqrInvoice — uzqr_invoices qatori va kassaga javob.
// Status: 0 — yaratilmoqda, 1 — to'lov kutilmoqda, 2 — to'landi, 3 — rad etildi / bekor qilindi.
type UzqrInvoice struct {
	Id            string     `gorm:"column:id" json:"id"`
	SaleId        string     `gorm:"column:sale_id" json:"sale_id"`
	StoreId       string     `gorm:"column:store_id" json:"-"`
	ExternalId    string     `gorm:"column:external_id" json:"external_id"`
	InvoiceId     *string    `gorm:"column:invoice_id" json:"invoice_id"`
	Amount        float64    `gorm:"column:amount" json:"amount"`
	QrText        *string    `gorm:"column:qr_text" json:"qr_text"`
	Status        int        `gorm:"column:status" json:"status"`
	PayId         *string    `gorm:"column:pay_id" json:"pay_id"`
	PayerPhone    *string    `gorm:"column:payer_phone" json:"payer_phone"`
	CardType      *string    `gorm:"column:card_type" json:"card_type"`
	CardNo        *string    `gorm:"column:card_no" json:"card_no"`
	ReceiptUrl    *string    `gorm:"column:receipt_url" json:"-"`
	ReceiptSentAt *time.Time `gorm:"column:receipt_sent_at" json:"-"`
	CancelledAt   *time.Time `gorm:"column:cancelled_at" json:"-"`
	CreatedAt     time.Time  `gorm:"column:created_at" json:"created_at"`
	ExpiresAt     time.Time  `gorm:"-" json:"expires_at"`
}

// UzqrCheckResponse — sozlamani tekshirish natijasi (bo'sh invoice/create: 400 — ulanish to'g'ri)
type UzqrCheckResponse struct {
	StoreId    string `json:"store_id"`
	Ok         bool   `json:"ok"`
	HttpStatus int    `json:"http_status"`
	ErrorCode  int    `json:"error_code"`
	Message    string `json:"message"`
}

// region UzQR API DTO

type UzqrCreateInvoiceDto struct {
	ExternalId string `json:"external_id"`
	Amount     string `json:"amount"`
}

type UzqrCreateInvoiceResult struct {
	InvoiceId string `json:"invoice_id"`
	QrText    string `json:"qr_text"`
}

type UzqrInvoiceStatusResult struct {
	InvoiceId  string         `json:"invoice_id"`
	Status     UzqrFlexString `json:"status"`
	PayId      *string        `json:"pay_id"`
	PayerPhone *string        `json:"payer_phone"`
	CardType   UzqrFlexString `json:"card_type"`
	CardNo     *string        `json:"card_no"`
}

type UzqrInvoiceIdDto struct {
	InvoiceId string `json:"invoice_id"`
}

type UzqrReceiptSendDto struct {
	PayId            string `json:"pay_id"`
	FiscalReceiptUrl string `json:"fiscal_receipt_url"`
}

type UzqrErrorBody struct {
	Error *struct {
		ErrorCode   int    `json:"error_code"`
		Message     string `json:"message"`
		UserMessage string `json:"user_message"`
	} `json:"error"`
}

// UzqrFlexString — hujjatda raqam deb yozilgan, misollarda esa satr ("2") kelgan maydonlar uchun
type UzqrFlexString string

func (f *UzqrFlexString) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || bytes.Equal(b, []byte("null")) {
		*f = ""
		return nil
	}
	if b[0] == '"' {
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		*f = UzqrFlexString(s)
		return nil
	}
	*f = UzqrFlexString(b)
	return nil
}

// endregion
