package domain

import (
	"time"
	"github.com/pharma-crm-backend/pkg/utils"
)

// StoreProduct structure
type StoreProduct struct {
	Id                  string              `gorm:"id" json:"id"`
	ProductId           string              `gorm:"product_id" json:"product_id"`
	ProductMaterialCode int                 `gorm:"product_material_code" json:"product_material_code"`
	StoreId             string              `gorm:"store_id" json:"store_id"`
	Quantity            string              `gorm:"quantity" json:"quantity"`
	PackQuantity        int                 `gorm:"pack_quantity" json:"pack_quantity"`
	UnitQuantity        int                 `gorm:"unit_quantity" json:"unit_quantity"`
	UQuantity           int                 `gorm:"u_quantity" json:"u_quantity"`
	UnitPerPack         int                 `gorm:"unit_per_pack" json:"unit_per_pack"`
	SmallQuantity       int                 `gorm:"small_quantity" json:"small_quantity"`
	RetailPrice         float64             `gorm:"retail_price" json:"retail_price"`
	SupplyPrice         float64             `gorm:"supply_price" json:"supply_price"`
	// MaxPrice - products.max_price (referens narx). Javobga chiqmaydi, faqat
	// ichki tekshiruvlar uchun to'ldiriladi.
	MaxPrice            float64             `gorm:"max_price" json:"-"`
	BonusAmount         float64             `gorm:"bonus_amount" json:"bonus_amount"`
	BonusPercent        int                 `gorm:"bonus_percent" json:"bonus_percent"`
	Vat                 int                 `gorm:"vat" json:"vat"`
	Markup              float64             `gorm:"markup" json:"markup"`
	ShortName           string              `gorm:"short_name" json:"short_name"`
	ExpireDate          *time.Time          `gorm:"expire_date" json:"expire_date"`
	CreatedAt           *time.Time          `gorm:"created_at" json:"created_at"`
	UpdatedAt           *time.Time          `gorm:"updated_at" json:"updated_at"`
	Barcode             string              `gorm:"barcode" json:"barcode"`
	SerialNumber        string              `gorm:"serial_number" json:"serial_number"`
	IsMarking           bool                `gorm:"is_marking" json:"is_marking"`
	Product             NullStruct[Product] `gorm:"-" json:"product"`
	StoreName           string              `gorm:"store_name" json:"-"`
	Store               NullStruct[Store]   `gorm:"-" json:"store"`
}

type StoreProductUpdateRequest struct {
	StoreID       string `json:"store_id"`
	Quantity      int    `json:"quantity"`
	SmallQuantity int    `json:"small_quantity"`
}

type UpdateUnitQuantityRequest struct {
	UnitQuantity int `json:"unit_quantity"`
}

// Store Product Request structure for creating
type StoreProductRequest struct {
	StoreID          string  `gorm:"store_id" json:"store_id"`
	ProductID        string  `gorm:"product_id" json:"product_id"`
	PackQuantity     int     `gorm:"pack_quantity" json:"pack_quantity"`
	UnitQuantity     int     `gorm:"unit_quantity" json:"unit_quantity"`
	SmallQuantity    int     `gorm:"store_id" json:"small_quantity"`
	RetailPrice      float64 `gorm:"retail_price" json:"retail_price"`
	SupplyPrice      float64 `gorm:"supply_price" json:"supply_price"`
	Vat              int     `gorm:"vat" json:"vat"`
	Markup           float64 `gorm:"markup" json:"markup"`
	MeasurementValue int     `gorm:"-" json:"measurement_value"`
	BonusPercent     float64 `gorm:"bonus_percent" json:"bonus_percent"`
	ExpireDate       string  `gorm:"expire_date" json:"expire_date"`
}

// StoreProductResponse structure for getting searching stores' products
type StoreProductResponse struct {
	ID                   string            `gorm:"id" json:"id"`
	ProductID            string            `gorm:"product_id" json:"product_id"`
	ProductMaterialCode  int               `gorm:"product_material_code" json:"product_material_code"`
	MnnCode              string            `gorm:"mnn_code" json:"mnn_code"`
	HasMnnAnalogs        bool              `gorm:"has_mnn_analogs" json:"has_mnn_analogs"`
	Photos               utils.StringArray `gorm:"photos;type:text[]" json:"photos"`
	StoreID              string            `gorm:"store_id" json:"store_id"`
	Quantity             string            `gorm:"quantity" json:"quantity"`
	Barcode              string            `gorm:"barcode" json:"barcode"`
	IsMarking            bool              `gorm:"is_marking" json:"is_marking"`
	PackQuantity         int               `gorm:"pack_quantity" json:"pack_quantity"`
	UnitQuantity         int               `gorm:"unit_quantity" json:"unit_quantity"`
	UQuantity            int               `gorm:"u_quantity" json:"-"`
	UnitPerPack          int               `gorm:"unit_per_pack" json:"unit_per_pack"`
	RequiresPrescription bool              `gorm:"requires_prescription" json:"requires_prescription"`
	SmallQuantity        int               `gorm:"small_quantity" json:"small_quantity"`
	RetailPrice          float64           `gorm:"retail_price" json:"retail_price"`
	ExpireDate           *time.Time        `gorm:"expire_date" json:"expire_date"`
	ExpireDay            int               `gorm:"expire_day" json:"expire_day"`
	CreatedAt            *time.Time        `gorm:"created_at" json:"created_at"`
	UpdatedAt            *time.Time        `gorm:"updated_at" json:"updated_at"`
	Name                 string            `gorm:"name" json:"name"`
	ProducerName         string            `gorm:"producer_name" json:"producer_name"`
	UnitName             string            `gorm:"unit_name" json:"unit_name"`
	ShortName            string            `gorm:"short_name" json:"short_name"`
	BonusAmount          float64           `gorm:"bonus_amount" json:"bonus_amount"`
	BonusPercent         int               `gorm:"bonus_percent" json:"bonus_percent"`
	BonusStartDate       *time.Time        `gorm:"bonus_start_date" json:"-"`
	BonusEndDate         *time.Time        `gorm:"bonus_end_date" json:"-"`
	CategoryName         string            `gorm:"category_name" json:"category_name"`
}

// StoreProductBarcodeRequest structure for getting store product by barcode
type StoreProductBarcodeRequest struct {
	SaleID        string  `json:"sale_id"`
	ID            string  `json:"id"`
	DiscountType  string  `json:"discount_type"`
	DiscountValue float64 `json:"discount_value"`
}

// StoreProductQueryParam structure for
type StoreProductQueryParam struct {
	Limit   int    `form:"limit"`
	Offset  int    `form:"offset"`
	Search  string `form:"search"`
	StoreId string `form:"store_id"`
	MnnCode string `form:"mnn_code"`
}

// storeProductOnlineItem
type StoreProductOnline struct {
	Id           string     `gorm:"id" json:"id"`
	StoreId      string     `gorm:"store_id" json:"store_id"`
	ProductId    string     `gorm:"product_id" json:"product_id"`
	ProductName  string     `gorm:"product_name" json:"product_name"`
	RetailPrice  float64    `gorm:"retail_price" json:"retail_price"`
	UnitQuantity int        `gorm:"unit_quantity" json:"unit_quantity"`
	Quantity     float64    `gorm:"quantity" json:"quantity"`
	ExpireDate   *time.Time `gorm:"expire_date" json:"expire_date"`
	UnitPerPack  int        `gorm:"unit_per_pack" json:"unit_per_pack"`
	BlisterCount int        `gorm:"blister_count" json:"blister_count"`
}

// ProductExpireStockQueryParam - mahsulot qoldig'ini srok bo'yicha olish filtri
type ProductExpireStockQueryParam struct {
	ProductId string `form:"product_id" binding:"required,uuid"`
	StoreId   string `form:"store_id" binding:"omitempty,uuid"`
}

// ProductExpireStock - bitta srok (expire_date) bo'yicha qoldiq
type ProductExpireStock struct {
	ExpireDate    *string `gorm:"expire_date" json:"expire_date"`
	UnitQuantity  int     `gorm:"unit_quantity" json:"unit_quantity"`
	UnitPerPack   int     `gorm:"unit_per_pack" json:"unit_per_pack"`
	// PackQuantity  int     `gorm:"pack_quantity" json:"pack_quantity"`
	// UnitRemainder int     `gorm:"unit_remainder" json:"unit_remainder"`
	StoreCount    int     `gorm:"store_count" json:"store_count"`
}
