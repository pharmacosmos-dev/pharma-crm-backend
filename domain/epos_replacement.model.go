package domain

import (
	"encoding/json"
	"time"
)

// EposReplacementParams: EPOS chekida almashtirilgan tovarlar hisoboti filtrlari.
type EposReplacementParams struct {
	StartDate  string `form:"start_date"`  // RFC3339 yoki YYYY-MM-DD
	EndDate    string `form:"end_date"`    // RFC3339 yoki YYYY-MM-DD
	StoreId    string `form:"store_id"`    // apteka
	SellerId   string `form:"seller_id"`   // sotuvchi
	Reason     string `form:"reason"`      // alishtirish sababi, masalan EPOS_SOLD
	Product    string `form:"product"`     // muammoli tovar nomi bo'yicha qidiruv
	Marking    string `form:"marking"`     // markirovka bo'yicha qidiruv
	SaleNumber string `form:"sale_number"` // chek (savdo) raqami
	Limit      int    `form:"limit"`
	Offset     int    `form:"offset"`
}

// EposReplacement: epos_body dagi bitta almashtirilgan tovar (items[] elementi).
// Amount va Price — frontend EPOS'ga yuborgan qiymatlar, o'zgartirilmagan.
type EposReplacement struct {
	LogId      string    `gorm:"column:log_id" json:"log_id"`
	CreatedAt  time.Time `gorm:"column:created_at" json:"created_at"` // vaqt
	SaleId     string    `gorm:"column:sale_id" json:"sale_id"`
	SaleNumber string    `gorm:"column:sale_number" json:"sale_number"` // chek raqami
	SaleStage  *int      `gorm:"column:sale_stage" json:"sale_stage"`   // 9 — savdo yakunlangan, 5 — EPOS xato bergan
	StoreId    *string   `gorm:"column:store_id" json:"store_id"`
	StoreName  *string   `gorm:"column:store_name" json:"store_name"` // apteka
	SellerId   string    `gorm:"column:seller_id" json:"seller_id"`
	SellerName *string   `gorm:"column:seller_name" json:"seller_name"` // sotuvchi
	CartItemId string    `gorm:"column:cart_item_id" json:"cart_item_id"`
	ProductId  string    `gorm:"column:product_id" json:"product_id"`

	ProductName       string   `gorm:"column:product_name" json:"product_name"`         // muammoli tovar
	Marking           string   `gorm:"column:marking" json:"marking"`                   // muammoli markirovka
	OriginalAmount    *float64 `gorm:"column:original_amount" json:"original_amount"`   // muammoli tovar soni
	OriginalPrice     *float64 `gorm:"column:original_price" json:"original_price"`     // qiymat (summa)
	OriginalBarcode   string   `gorm:"column:original_barcode" json:"original_barcode"` //
	OriginalClassCode string   `gorm:"column:original_class_code" json:"original_class_code"`

	Reasons      json.RawMessage `gorm:"column:reasons" json:"reasons" swaggertype:"array,string"`           // alishtirish sababi
	Replacements json.RawMessage `gorm:"column:replacements" json:"replacements" swaggertype:"array,object"` // o'rniga berilgan tovar(lar): name, amount, price, barcode, class_code, package_code
}

// EposReplacementNameCount: tovar nomi bo'yicha necha marta uchragani (Excel eksport uchun).
type EposReplacementNameCount struct {
	Name         string `gorm:"column:name" json:"name"`
	Count        int64  `gorm:"column:count" json:"count"`
	SaleCount    int64  `gorm:"column:sale_count" json:"sale_count"`       // cheklar (savdolar) soni
	UnitPerPack  *int   `gorm:"column:unit_per_pack" json:"unit_per_pack"` // products.unit_per_pack
	MaterialCode *int   `gorm:"column:material_code" json:"material_code"` // products.material_code
	PackQty      int64  `gorm:"column:pack_qty" json:"pack_qty"`           // jami: butun pochkalar (amount / 1000)
	UnitQty      int64  `gorm:"column:unit_qty" json:"unit_qty"`           // jami: pochkaga to'lmagan donalar
}

// EposReplacementReasonCount: sabab bo'yicha soni.
type EposReplacementReasonCount struct {
	Reason string `gorm:"column:reason" json:"reason"`
	Count  int64  `gorm:"column:count" json:"count"`
}

// EposReplacementSummary: filtrlangan natija bo'yicha umumiy ko'rsatkichlar.
type EposReplacementSummary struct {
	TotalCount int64                        `gorm:"column:total_count" json:"total_count"` // almashtirilgan tovarlar soni
	TotalPrice float64                      `gorm:"column:total_price" json:"total_price"` // original price yig'indisi
	SaleCount  int64                        `gorm:"column:sale_count" json:"sale_count"`   // cheklar soni
	StoreCount int64                        `gorm:"column:store_count" json:"store_count"` // aptekalar soni
	ByReason   []EposReplacementReasonCount `gorm:"-" json:"by_reason"`
}
