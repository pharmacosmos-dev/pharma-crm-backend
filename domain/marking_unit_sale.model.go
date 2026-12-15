package domain

import (
	"encoding/json"
	"time"

	"github.com/pharma-crm-backend/pkg/utils"
)

// MarkingUnitSale: markirovka bo'yicha sotilgan va qolgan donalar.
type MarkingUnitSale struct {
	Id             string     `gorm:"column:id" json:"id"`
	Marking        string     `gorm:"column:marking" json:"marking"`
	ProductId      string     `gorm:"column:product_id" json:"product_id"`
	ProductName    string     `gorm:"column:product_name" json:"product_name"`
	StoreId        string     `gorm:"column:store_id" json:"store_id"`
	StoreName      string     `gorm:"column:store_name" json:"store_name"`
	StoreProductId string     `gorm:"column:store_product_id" json:"store_product_id"`
	UnitPerPack    int        `gorm:"column:unit_per_pack" json:"unit_per_pack"`
	SoldQuantity   int        `gorm:"column:sold_quantity" json:"sold_quantity"`
	StockQuantity  int        `gorm:"column:stock_quantity" json:"stock_quantity"`
	ExtraQuantity  int        `gorm:"column:extra_quantity" json:"extra_quantity"` // qoldiqdan tashqari yana sotish imkoniyati (dona)
	IsBlocked      bool       `gorm:"column:is_blocked" json:"is_blocked"`
	CreatedAt      *time.Time `gorm:"column:created_at" json:"created_at"`
	UpdatedAt      *time.Time `gorm:"column:updated_at" json:"updated_at"`
}

// MarkingStock: markirovkaning o'z bazamizdagi holati. IsBlocked — boshqa sotib bo'lmaydi.
type MarkingStock struct {
	IsBlocked     bool `gorm:"column:is_blocked" json:"is_blocked"`
	SoldQuantity  int  `gorm:"column:sold_quantity" json:"sold_quantity"`
	StockQuantity int  `gorm:"column:stock_quantity" json:"stock_quantity"`
	ExtraQuantity int  `gorm:"column:extra_quantity" json:"extra_quantity"` // qoldiqdan tashqari yana sotish imkoniyati (dona)
	// Sales: shu markirovka sotilgan yakunlangan savdolar (qisqa, yangisi birinchi):
	// [{"sale_number":16112505,"completed_at":"2026-12-13T17:29:44.014825Z","employee_name":"ASRORBEK OLIMOV"}]
	Sales json.RawMessage `gorm:"column:sales" json:"sales" swaggertype:"array,object"`
}

// CartItemMarkingResponse: cart_item'ga qo'shilgan markirovka holati.
// Tekshirib bo'lmagan qismi null bo'ladi. Error faqat bloklangan markirovka rad etilganda (409) to'ladi.
type CartItemMarkingResponse struct {
	Error           string        `json:"error,omitempty"`
	Xtrace          *XtraceInfo   `json:"xtrace"`
	MarkingUnitSale *MarkingStock `json:"marking_unit_sale"`
}

// MarkingUnitSaleQueryParams structure
type MarkingUnitSaleQueryParams struct {
	Marking string `form:"marking"`
	Limit   int    `form:"limit"`
	Offset  int    `form:"offset"`
}

// MarkingInfo: bitta markirovka bo'yicha to'liq ma'lumot va savdolar tarixi.
type MarkingInfo struct {
	MarkingUnitSale
	// MarkingVariants: bazadagi shu 31 belgili kodga ega barcha markirovkalar (dumi o'zgartirilib
	// sotilganlari ham, masalan oxiridagi "/" -> "."). Sales va WithdrawalSales shular bo'yicha qidiriladi.
	MarkingVariants   []string                `gorm:"-" json:"marking_variants"`
	Sales             []MarkingInfoSale       `gorm:"-" json:"sales"`
	Xtrace            *XtraceInfo             `gorm:"-" json:"xtrace"` // Asl Belgisi; xTrace javob bermasa null
	WithdrawalMatched *bool                   `gorm:"-" json:"withdrawal_matched"`
	WithdrawalSales   []MarkingWithdrawalSale `gorm:"-" json:"withdrawal_sales"`
}

// MarkingWithdrawalSale: withdrawal_date ga chek vaqti to'g'ri kelgan savdo.
// CheckTime — chek vaqti (UTC): check_url dagi c= (soliq vaqti), bo'lmasa completed_at, bo'lmasa updated_at.
// DiffSeconds — CheckTime - withdrawal_date (soniya).
type MarkingWithdrawalSale struct {
	MarkingInfoSale
	Stage       int     `gorm:"column:stage" json:"stage"`
	PaymentType *string `gorm:"column:payment_type" json:"payment_type"`
	// PaymentTypes: savdodagi 0 dan katta to'lov summalari — [{"type":"cash","amount":539600}, ...]
	PaymentTypes json.RawMessage `gorm:"column:payment_types" json:"payment_types" swaggertype:"array,object"`
	CheckTime    time.Time       `gorm:"column:check_time" json:"check_time"`
	DiffSeconds  int64           `gorm:"column:diff_seconds" json:"diff_seconds"`
}

// MarkingInfoSale: markirovka qatnashgan yakunlangan savdo (stage 9) yoki vozvrat
// (stage 11, sale_type RETURN).
// UnitQuantity — savdo qatoridagi donalardan shu markirovkaga tushgani: markings tartibida
// har bir markirovkaga bittadan pachka (unit_per_pack), oxirgisiga qolgan dona. Vozvratda —
// qaytarilgan dona (musbat): sold_quantity = SALE donalari - RETURN donalari.
type MarkingInfoSale struct {
	SaleId       string            `gorm:"column:sale_id" json:"sale_id"`
	CartItemId   string            `gorm:"column:cart_item_id" json:"-"`
	SaleNumber   int               `gorm:"column:sale_number" json:"sale_number"`
	SaleType     string            `gorm:"column:sale_type" json:"sale_type"`
	IsCanceled   bool              `gorm:"column:is_canceled" json:"is_canceled"`
	UnitQuantity int               `gorm:"column:unit_quantity" json:"unit_quantity"`
	MarkingCount int               `gorm:"column:marking_count" json:"marking_count"`
	Markings     utils.StringArray `gorm:"column:markings" json:"-"`
	StoreId      string            `gorm:"column:store_id" json:"store_id"`
	StoreName    string            `gorm:"column:store_name" json:"store_name"`
	EmployeeId   string            `gorm:"column:employee_id" json:"employee_id"`
	EmployeeName string            `gorm:"column:employee_name" json:"employee_name"`
	CompletedAt  *time.Time        `gorm:"column:completed_at" json:"completed_at"`
}
