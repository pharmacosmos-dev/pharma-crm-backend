package domain

// XtraceTokenRequest: 1C beradigan xTrace (Asl Belgisi) API kaliti.
type XtraceTokenRequest struct {
	ApiKey string `json:"api_key" binding:"required"`
	// yuborilmasa umumiy kalit (hamma do'konlar), yuborilsa faqat shu do'kon uchun
	StoreCode *int `json:"store_code"`
	// kalit egasining STIRi; yuborilmasa firmamiz STIRi olinadi
	OwnerTin string `json:"owner_tin"`
}

// XtraceInfo: markirovkaning xTrace'dagi holati.
// Boshqa firmaga tegishli kod uchun xTrace tafsilot bermaydi: faqat Found to'ladi.
// PartialQuantity — qutining qolgan ulushi (0.867 = 86.7%), butun qutida null.
// StockQuantity — yana nechta dona sotish mumkin; mahsulot bazamizda topilmasa null.
type XtraceInfo struct {
	Code             string   `json:"code"`
	Found            bool     `json:"found"`
	IsOurs           bool     `json:"is_ours"`
	CanSell          bool     `json:"can_sell"`
	Status           string   `json:"status"`
	OwnerTin         string   `json:"owner_tin"`
	OwnerName        string   `json:"owner_name"`
	Gtin             string   `json:"gtin"`
	Series           string   `json:"series"`
	ProductionDate   string   `json:"production_date"`
	ExpirationDate   string   `json:"expiration_date"`
	PartialQuantity  *float64 `json:"partial_quantity"`
	UnitPerPack      *int     `json:"unit_per_pack"`
	StockQuantity    *int     `json:"stock_quantity"`
	WithdrawalDate   string   `json:"withdrawal_date"`
	WithdrawalReason string   `json:"withdrawal_reason"`
}

// XtraceCodesResponse: POST /public/api/cod/private/codes javobi.
type XtraceCodesResponse struct {
	Results        []XtraceCode `json:"results"`
	ForbiddenCodes []string     `json:"forbiddenCodes"`
}

type XtraceCode struct {
	CodeData struct {
		Status string `json:"status"`
	} `json:"codeData"`
	ProductData struct {
		Gtin           string `json:"gtin"`
		ProductSeries  string `json:"productSeries"`
		ProductionDate string `json:"productionDate"`
		ExpirationDate string `json:"expirationDate"`
	} `json:"productData"`
	TurnoverData struct {
		OwnerInfo struct {
			OwnerTin  string            `json:"ownerTin"`
			OwnerName map[string]string `json:"ownerName"`
		} `json:"ownerInfo"`
		PartialQuantity  *float64 `json:"partialQuantity"`
		WithdrawalDate   string   `json:"withdrawalDate"`
		WithdrawalReason string   `json:"withdrawalReason"`
	} `json:"turnoverData"`
}
