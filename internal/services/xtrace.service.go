package services

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/pharma-crm-backend/domain"
	"github.com/pharma-crm-backend/domain/constants"
)

const (
	// firmamiz STIRi: qutining egasi bizmi — shu bilan solishtiriladi
	xtraceOwnerTin         = "303970073"
	xtraceStatusIntroduced = "INTRODUCED"
	xtraceMinCodeLength    = 20
	// dori identifikatsiya kodi: 01 + GTIN(14) + 21 + seriya raqami(13)
	xtracePharmaCodeLength = 31
)

// Kod boshqa firmaniki bo'lsa xTrace 307 bilan ommaviy API'ga yo'naltiradi —
// redirect'ga ergashmaymiz, 307 ning o'zi javob.
var xtraceClient = &http.Client{
	Timeout: 15 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

// SaveXtraceToken: yangi kalitni saqlaydi. store_code berilsa kalit faqat o'sha do'kon uchun,
// aks holda umumiy. Har birida eng oxirgi kalit ishlatiladi (getXtraceToken).
func (s *Services) SaveXtraceToken(ctx context.Context, req *domain.XtraceTokenRequest) error {
	apiKey := strings.TrimSpace(req.ApiKey)
	if apiKey == "" {
		return domain.InvalidRequestBodyError
	}

	err := s.db.WithContext(ctx).
		Exec(`INSERT INTO xtrace_tokens (api_key, store_code, owner_tin) VALUES (?, ?, NULLIF(?, ''))`,
			apiKey, req.StoreCode, strings.TrimSpace(req.OwnerTin)).Error
	if err != nil {
		// err yozilmaydi: unda kalit bo'lishi mumkin
		s.log.Errorf("could not save xtrace token")
		return domain.InternalServerError
	}

	return nil
}

// xtraceIdentificationCode: to'liq DataMatrix'dan tekshiruv (kripto) qismini olib tashlaydi.
// "91"/"92" qidirilmaydi — ular seriya raqami ichida ham uchraydi.
func xtraceIdentificationCode(marking string) string {
	code := strings.TrimLeft(strings.TrimSpace(marking), "\x1d")
	if i := strings.IndexByte(code, '\x1d'); i >= 0 {
		return code[:i]
	}
	if len(code) > xtracePharmaCodeLength {
		return code[:xtracePharmaCodeLength]
	}
	return code
}

// gtinFromMarking: markirovkadan GTIN — "01" dan keyingi 14 raqam.
// 0104780049626862217Swi... -> 04780049626862. Format boshqacha bo'lsa "".
func gtinFromMarking(marking string) string {
	code := xtraceIdentificationCode(marking)
	if len(code) < 16 || !strings.HasPrefix(code, "01") {
		return ""
	}
	gtin := code[2:16]
	for _, r := range gtin {
		if r < '0' || r > '9' {
			return ""
		}
	}
	return gtin
}

// GetXtraceInfo: markirovkaning xTrace'dagi holati — kimniki, sotish mumkinmi, seriyasi va muddati.
// storeId — qaysi do'kon uchun so'ralmoqda: do'konning o'z kaliti bo'lsa o'sha ishlatiladi.
func (s *Services) GetXtraceInfo(ctx context.Context, marking, storeId string) (*domain.XtraceInfo, error) {
	code := xtraceIdentificationCode(marking)
	if len(code) < xtraceMinCodeLength {
		return nil, domain.InvalidQueryError
	}

	apiKey, ownerTin, err := s.getXtraceToken(ctx, storeId)
	if err != nil {
		return nil, err
	}

	body, err := json.Marshal(map[string]any{
		"codes":          []string{code},
		"addCodeHistory": false,
		"addChildCodes":  false,
	})
	if err != nil {
		s.log.Errorf("could not marshal xtrace request: %v", err)
		return nil, domain.InternalServerError
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		s.cfg.Integration.XtraceApiUrl+"/public/api/cod/private/codes", bytes.NewReader(body))
	if err != nil {
		s.log.Errorf("could not create xtrace request: %v", err)
		return nil, domain.InternalServerError
	}
	req.Header.Set("Content-Type", "application/json;charset=UTF-8")
	req.Header.Set("Authorization", "Bearer "+apiKey)

	resp, err := xtraceClient.Do(req)
	if err != nil {
		s.log.Errorf("could not send xtrace request: %v", err)
		return nil, domain.XtraceNotOperationalError
	}
	defer resp.Body.Close()

	res := &domain.XtraceInfo{Code: code}

	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusTemporaryRedirect:
		res.Found = true
		return res, nil
	default:
		respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		// xTrace xato javobida Authorization headerni qaytaradi — kalit log'ga tushmasin
		s.log.Errorf("xtrace returned %d: %s", resp.StatusCode, strings.ReplaceAll(string(respBody), apiKey, "***"))
		switch resp.StatusCode {
		case http.StatusBadRequest:
			return nil, domain.InvalidQueryError
		case http.StatusUnauthorized:
			return nil, domain.XtraceTokenInvalidError
		}
		return nil, domain.XtraceNotOperationalError
	}

	var data domain.XtraceCodesResponse
	if err = json.NewDecoder(resp.Body).Decode(&data); err != nil {
		s.log.Errorf("could not decode xtrace response: %v", err)
		return nil, domain.XtraceNotOperationalError
	}
	if len(data.Results) == 0 {
		res.Found = len(data.ForbiddenCodes) > 0
		return res, nil
	}

	item := data.Results[0]
	turnover := item.TurnoverData

	res.Found = true
	res.IsOurs = turnover.OwnerInfo.OwnerTin == ownerTin
	res.Status = item.CodeData.Status
	res.OwnerTin = turnover.OwnerInfo.OwnerTin
	res.OwnerName = turnover.OwnerInfo.OwnerName["uz"]
	res.Gtin = item.ProductData.Gtin
	res.Series = item.ProductData.ProductSeries
	res.ProductionDate = item.ProductData.ProductionDate
	res.ExpirationDate = item.ProductData.ExpirationDate
	res.PartialQuantity = turnover.PartialQuantity
	res.WithdrawalDate = turnover.WithdrawalDate
	res.WithdrawalReason = turnover.WithdrawalReason

	expiresAt, err := time.Parse(time.RFC3339, res.ExpirationDate)
	expired := err == nil && expiresAt.Before(time.Now())
	res.CanSell = res.IsOurs && res.Status == xtraceStatusIntroduced && !expired

	// shtrix-kod markirovkaning o'zidan olinadi, xTrace GTIN bermasa ham ishlaydi
	gtin := gtinFromMarking(marking)
	if gtin == "" {
		gtin = res.Gtin
	}
	res.UnitPerPack, err = s.getUnitPerPackByGtin(ctx, gtin)
	if err != nil {
		return nil, err
	}
	if res.UnitPerPack != nil {
		stock := 0
		if res.CanSell {
			stock = *res.UnitPerPack
			if res.PartialQuantity != nil {
				stock = int(math.Round(*res.PartialQuantity * float64(stock)))
			}
		}
		res.StockQuantity = &stock
	}

	return res, nil
}

// getXtraceToken: do'konning o'z kaliti (xtrace_tokens.store_code = stores.store_code) bo'lsa o'sha,
// aks holda umumiy kalit (store_code NULL). Ikkalasida ham eng oxirgisi olinadi.
// ownerTin — kalit egasining STIRi, qutining "bizniki"ligi shu bilan solishtiriladi.
func (s *Services) getXtraceToken(ctx context.Context, storeId string) (apiKey, ownerTin string, err error) {
	var row struct {
		ApiKey   string
		OwnerTin string
	}
	err = s.db.WithContext(ctx).Raw(`
	SELECT xt.api_key, COALESCE(NULLIF(xt.owner_tin, ''), ?) AS owner_tin
	FROM xtrace_tokens xt
	WHERE xt.store_code IS NULL
		OR xt.store_code = (SELECT st.store_code FROM stores st WHERE st.id = NULLIF(?, '')::uuid)
	ORDER BY (xt.store_code IS NOT NULL) DESC, xt.created_at DESC
	LIMIT 1`, xtraceOwnerTin, storeId).Scan(&row).Error
	if err != nil {
		s.log.Errorf("could not get xtrace token for store(%s): %v", storeId, err)
		return "", "", domain.InternalServerError
	}
	if row.ApiKey == "" {
		return "", "", domain.XtraceTokenInvalidError
	}

	return row.ApiKey, row.OwnerTin, nil
}

// GetCartItemStoreId: cart_item savdosining do'koni.
func (s *Services) GetCartItemStoreId(ctx context.Context, cartItemId string) (string, error) {
	var storeId string
	err := s.db.WithContext(ctx).
		Raw(`SELECT s.store_id FROM cart_items ci JOIN sales s ON s.id = ci.sale_id WHERE ci.id = ?`, cartItemId).
		Scan(&storeId).Error
	if err != nil {
		s.log.Errorf("could not get store of cart_item(%s): %v", cartItemId, err)
		return "", domain.InternalServerError
	}

	return storeId, nil
}

// getUnitPerPackByGtin: qutidagi dona soni. Barcode bazada GTIN'ning boshidagi nollarsiz saqlanadi.
// Faqat tasdiqlangan product_barcodes (completed) dan olinadi — products.barcode da bir barcode
// bir nechta mahsulotga xato yozilgan bo'lishi mumkin. Topilmasa yoki soni har xil bo'lsa nil.
func (s *Services) getUnitPerPackByGtin(ctx context.Context, gtin string) (*int, error) {
	barcode := strings.TrimLeft(gtin, "0")
	if barcode == "" {
		return nil, nil
	}

	var units []int
	err := s.db.WithContext(ctx).Raw(`
	SELECT DISTINCT p.unit_per_pack
	FROM product_barcodes pb
	JOIN products p ON p.id = pb.product_id
	WHERE pb.barcode = ? AND pb.status = ? AND p.unit_per_pack > 0`,
		barcode, constants.GeneralStatusCompleted).Scan(&units).Error
	if err != nil {
		s.log.Errorf("could not get unit_per_pack by barcode(%s): %v", barcode, err)
		return nil, domain.InternalServerError
	}
	if len(units) != 1 {
		return nil, nil
	}

	return &units[0], nil
}
