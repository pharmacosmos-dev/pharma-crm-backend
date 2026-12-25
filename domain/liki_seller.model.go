package domain

import "encoding/json"

// Liki Seller API (https://api.liki.uz/documentation/seller) bilan ishlash modellari.
// Bu integratsiyada ma'lumotni biz yuboramiz: tovarlar, aptekalar, qoldiq va narx.
// Buyurtmalarni ham biz so'rab olamiz va statusini biz yuboramiz.

// region Liki'ga yuboriladigan body'lar

// LikiProduct — POST /seller/products elementi.
// code — products.material_code, keyingi barcha so'rovlarda tovar shu kod bilan bog'lanadi.
type LikiProduct struct {
	Code       string `json:"code"`
	NameUz     string `json:"name_uz"`
	NameRu     string `json:"name_ru"`
	ProducerUz string `json:"producer_uz"`
	ProducerRu string `json:"producer_ru"`
	Barcode    string `json:"barcode,omitempty"`
	IkpuCode   string `json:"ikpu_code,omitempty"`
}

// LikiPharmacy — POST /seller/pharmacies/import elementi.
// code — stores.store_code, keyin /seller/avail/pharmacies/{pharmacy_code} va buyurtmalarda shu kod keladi.
type LikiPharmacy struct {
	Code               string                 `json:"code"`
	NameUz             string                 `json:"nameUZ"`
	NameRu             string                 `json:"nameRU"`
	BrandNameUz        string                 `json:"brandNameUZ,omitempty"`
	BrandNameRu        string                 `json:"brandNameRU,omitempty"`
	Filial             string                 `json:"filial,omitempty"`
	Latitude           float64                `json:"latitude"`
	Longitude          float64                `json:"longitude"`
	CityNameUz         string                 `json:"cityNameUZ,omitempty"`
	LocalizedAddressUz string                 `json:"localizedAddressUZ,omitempty"`
	LocalizedAddressRu string                 `json:"localizedAddressRU,omitempty"`
	Phone              string                 `json:"phone,omitempty"`
	OperatingMode      map[string][][2]string `json:"operatingMode"`
	IsOrderAvailable   int                    `json:"isOrderAvailable"`
	IsActive           int                    `json:"isActive"`
}

// LikiAvailItem — POST /seller/avail/pharmacies/{pharmacy_code} elementi.
// qty — butun qadoqlar soni, price — liki.uz'dagi onlayn bron narxi (1 qadoq uchun).
type LikiAvailItem struct {
	Code         string   `json:"code"`
	Qty          int      `json:"qty"`
	Price        float64  `json:"price"`
	PriceOffline *float64 `json:"priceOffline,omitempty"`
}

// LikiOrderStatusRequest — POST /seller/orders/setstatus/packs body.
// statusCode: 2 — qabul qilindi, 3 — bron qilindi, 4 — bajarildi, 5 — bekor qilindi.
// items — hujjatda majburiy, lekin tuzilishi yozilmagan: Liki javobi kelguncha
// kelgan qiymat o'zgartirilmasdan uzatiladi.
type LikiOrderStatusRequest struct {
	OrderID         int64           `json:"orderID" binding:"required"`
	OrderSellerCode string          `json:"orderSellerCode,omitempty"`
	StatusCode      int             `json:"statusCode" binding:"required,oneof=2 3 4 5"`
	BookDate        string          `json:"bookDate,omitempty"`
	Comment         string          `json:"comment,omitempty"`
	Items           json.RawMessage `json:"items,omitempty" swaggertype:"object"`
}

// region Liki javoblari

type LikiError struct {
	ErrMsg string `json:"errmsg"`
	Data   string `json:"data"`
}

// LikiSendResponse — products, pharmacies/import va avail javoblari (200 yoki 202).
type LikiSendResponse struct {
	Message        string      `json:"message"`
	Errors         []LikiError `json:"errors,omitempty"`
	NotFoundCodes  []any       `json:"not_found_codes,omitempty"`
	NotLinkedCodes []any       `json:"not_linked_codes,omitempty"`
}

type LikiOrderItem struct {
	SelProductCode   string  `json:"selProductCode"`
	SelProductName   string  `json:"selProductName"`
	SelProductTmName string  `json:"selProductTmName"`
	ItemQuantity     float64 `json:"itemQuantity"`
	ItemPrice        float64 `json:"itemPrice"`
	ItemQuantityPack float64 `json:"itemQuantityPack"`
	ItemPricePack    float64 `json:"itemPricePack"`
	ItemPack         float64 `json:"itemPack"`
}

type LikiOrder struct {
	OrderID         int64           `json:"orderID"`
	OrderSellerCode any             `json:"orderSellerCode"`
	OrderDt         string          `json:"orderDt"`
	OrderComment    string          `json:"orderComment"`
	PharmacyCode    any             `json:"pharmacyCode"`
	CancelReason    string          `json:"cancelReason"`
	CustomerPhone   string          `json:"customerPhone"`
	Items           []LikiOrderItem `json:"items"`
}

type LikiOrderListResponse struct {
	List     []LikiOrder    `json:"list"`
	Filters  map[string]any `json:"filters"`
	Paginate struct {
		Page     int `json:"page"`
		PageQty  int `json:"pageQty"`
		LastPage int `json:"lastPage"`
	} `json:"paginate"`
}

// region Bizning endpointlar

// LikiPharmaciesSendRequest — qaysi aptekalarni yuborish. Bo'sh bo'lsa barcha faol aptekalar.
type LikiPharmaciesSendRequest struct {
	StoreIds []string `json:"store_ids"`
}

// LikiProductsSendRequest — store_id berilsa faqat shu aptekada qoldig'i bor tovarlar yuboriladi.
type LikiProductsSendRequest struct {
	StoreId string `json:"store_id"`
}

type LikiOrderListQuery struct {
	PharmacyCode string `form:"pharmacy_code"`
	Page         int    `form:"page"`
	DtCreateFrom string `form:"dt_create_from"`
	DtCreateTo   string `form:"dt_create_to"`
}

// LikiSkipped — Liki'ga yuborilmagan yozuv va sababi (majburiy maydon yo'q).
type LikiSkipped struct {
	Code   string `json:"code"`
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

// LikiBatchResult — bitta paket (so'rov) natijasi.
type LikiBatchResult struct {
	StatusCode int              `json:"status_code"`
	Count      int              `json:"count"`
	Response   LikiSendResponse `json:"response"`
}

// LikiSendResult — bizning endpoint javobi: nechta yuborildi, nechtasi o'tkazib yuborildi va Liki nima dedi.
type LikiSendResult struct {
	Sent    int               `json:"sent"`
	Skipped []LikiSkipped     `json:"skipped"`
	Batches []LikiBatchResult `json:"batches"`
}
