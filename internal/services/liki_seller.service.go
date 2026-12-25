package services

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/pharma-crm-backend/domain"
	"github.com/pharma-crm-backend/domain/constants"
)

// Liki Seller API: https://api.liki.uz/documentation/seller
// Ma'lumotni biz yuboramiz (push): tovarlar, aptekalar, qoldiq/narx.
// Buyurtmalarni biz so'rab olamiz (polling) va statusini biz yuboramiz.
// Hozircha hammasi qo'lda, bizning /v1/liki/seller/* endpointlari orqali chaqiriladi; cron keyin ulanadi.

const (
	likiRequestTimeout = 60 * time.Second
	// /seller/products ga bitta so'rovda yuboriladigan tovarlar soni
	likiProductsBatchSize = 1000
	// /seller/pharmacies/import limiti: bitta so'rovda 10 000 tadan ko'p emas
	likiPharmaciesBatchSize = 10000
)

// Liki hujjatda ixtiyoriy deydi, lekin amalda codifier yoki cityNameUZ siz aptekani rad etadi
// ("The fiels city codifier or cityNameUZ is required"). stores da shahar ustuni yo'q,
// shuning uchun hamma aptekaga shu nom yoziladi. Toshkentdan tashqari apteka qo'shilsa, buni o'zgartirish kerak.
const likiCityName = "Tashkent"

var likiWeekDays = []string{"mon", "tue", "wed", "thu", "fri", "sat", "sun"}

// region HTTP

// likiRequest Liki API'ga so'rov yuboradi va javob status kodi bilan body'ni qaytaradi.
// 2xx dan boshqa javob xato sifatida qaytadi (502, Liki javobi matni bilan).
func (s *Services) likiRequest(ctx context.Context, method, path string, query url.Values, headers map[string]string, body any) (int, []byte, error) {
	token := strings.Trim(strings.TrimSpace(s.cfg.LikiApiToken), `"'`)
	if token == "" {
		s.log.Errorf("liki api is not configured (LIKI_API_TOKEN), %s %s is not sent", method, path)
		return 0, nil, domain.NewError(http.StatusFailedDependency, "LIKI_API_TOKEN is not configured")
	}

	endpoint := strings.TrimRight(s.cfg.LikiApiUrl, "/") + path
	if len(query) > 0 {
		endpoint += "?" + query.Encode()
	}

	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			s.log.Errorf("could not marshal liki %s body: %v", path, err)
			return 0, nil, domain.InternalServerError
		}
		reader = bytes.NewReader(data)
	}

	ctx, cancel := context.WithTimeout(ctx, likiRequestTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, method, endpoint, reader)
	if err != nil {
		s.log.Errorf("could not construct liki request %s %s: %v", method, path, err)
		return 0, nil, domain.InternalServerError
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", constants.ContentTypeJson)
	req.Header.Set("User-Agent", "pharma-crm/1.0")
	if body != nil {
		req.Header.Set(constants.HeaderContentType, constants.ContentTypeJson)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}

	resp, err := (&http.Client{}).Do(req)
	if err != nil {
		s.log.Errorf("liki request %s %s failed: %v", method, path, err)
		return 0, nil, domain.NewError(http.StatusBadGateway, "liki request failed: "+err.Error())
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(resp.Body)
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		s.log.Errorf("liki %s %s: status %d, body: %s", method, path, resp.StatusCode, string(respBody))
		return resp.StatusCode, respBody, domain.NewError(http.StatusBadGateway,
			fmt.Sprintf("liki: status %d, body: %s", resp.StatusCode, string(respBody)))
	}

	return resp.StatusCode, respBody, nil
}

// likiSend paketni yuboradi va javobini LikiBatchResult ga o'giradi.
// 202 — qisman qabul qilingan: rad etilganlar errors[] da keladi, ular log qilinadi.
func (s *Services) likiSend(ctx context.Context, path string, headers map[string]string, items any, count int) (domain.LikiBatchResult, error) {
	status, body, err := s.likiRequest(ctx, http.MethodPost, path, nil, headers, items)
	if err != nil {
		return domain.LikiBatchResult{}, err
	}

	res := domain.LikiBatchResult{StatusCode: status, Count: count}
	if err = json.Unmarshal(body, &res.Response); err != nil {
		s.log.Warnf("liki %s: could not parse response %q: %v", path, string(body), err)
		res.Response.Message = string(body)
	}

	if len(res.Response.Errors) > 0 {
		s.log.Warnf("liki %s: %d of %d rejected, first: %s (%s)", path, len(res.Response.Errors), count,
			res.Response.Errors[0].ErrMsg, res.Response.Errors[0].Data)
	}
	if len(res.Response.NotFoundCodes) > 0 || len(res.Response.NotLinkedCodes) > 0 {
		s.log.Warnf("liki %s: not_found_codes %d, not_linked_codes %d", path,
			len(res.Response.NotFoundCodes), len(res.Response.NotLinkedCodes))
	}

	return res, nil
}

// region Products

// SendLikiProducts tovarlar ma'lumotnomasini Liki'ga yuboradi (POST /seller/products).
// Retseptsiz va onlayn narxi (uzum) kiritilgan tovarlar yuboriladi — /v1/liki/product/list bilan bir xil.
// storeId berilsa faqat shu aptekada kamida bitta butun qadog'i bor tovarlar yuboriladi.
func (s *Services) SendLikiProducts(ctx context.Context, storeId string) (*domain.LikiSendResult, error) {
	var rows []struct {
		Id       string `gorm:"column:id"`
		Code     string `gorm:"column:code"`
		NameUz   string `gorm:"column:name_uz"`
		NameRu   string `gorm:"column:name_ru"`
		Producer string `gorm:"column:producer"`
		Country  string `gorm:"column:country"`
		Barcode  string `gorm:"column:barcode"`
		Mxik     string `gorm:"column:mxik"`
	}

	var (
		filter = ""
		args   = []any{constants.ServiceTypeUzum}
	)
	if storeId != "" {
		filter = `AND EXISTS (
			SELECT 1 FROM store_products sp
			WHERE sp.product_id = p.id
			AND sp.store_id = ?
			AND p.unit_per_pack > 0
			AND sp.unit_quantity >= p.unit_per_pack
		)`
		args = append(args, storeId)
	}

	query := `
	SELECT
		p.id,
		COALESCE(p.material_code::text, '') AS code,
		COALESCE(NULLIF(TRIM(p.name_uz), ''), p.name) AS name_uz,
		COALESCE(NULLIF(TRIM(p.name_ru), ''), p.name) AS name_ru,
		COALESCE(TRIM(prod.name), '')                 AS producer,
		COALESCE(TRIM(cnt.name), '')                  AS country,
		COALESCE(NULLIF(TRIM(p.barcode), ''), pb.barcode, '') AS barcode,
		COALESCE(NULLIF(TRIM(p.mxik), ''), pb.mxik, '')       AS mxik
	FROM products p
	LEFT JOIN producers prod ON prod.id = p.producer_id
	LEFT JOIN countries cnt  ON cnt.id = p.country_id
	LEFT JOIN LATERAL (
		SELECT barcode, NULLIF(TRIM(mxik), '') AS mxik
		FROM product_barcodes
		WHERE product_id = p.id
		AND barcode IS NOT NULL AND barcode <> ''
		ORDER BY is_marking DESC, created_at DESC
		LIMIT 1
	) pb ON TRUE
	WHERE p.requires_prescription = false
	AND EXISTS (
		SELECT 1 FROM online_products_price opp
		WHERE opp.product_id = p.id AND opp.type = ?
	)
	` + filter + `
	ORDER BY p.created_at, p.id;`

	if err := s.db.WithContext(ctx).Raw(query, args...).Scan(&rows).Error; err != nil {
		s.log.Errorf("could not get products for liki sync: %v", err)
		return nil, domain.InternalServerError
	}

	res := &domain.LikiSendResult{Skipped: []domain.LikiSkipped{}, Batches: []domain.LikiBatchResult{}}
	products := make([]domain.LikiProduct, 0, len(rows))
	for _, r := range rows {
		// producer_uz/producer_ru majburiy; Liki misolidagidek "Ishlab chiqaruvchi, Davlat"
		producer := strings.TrimSpace(r.Producer)
		if r.Country != "" {
			if producer == "" {
				producer = r.Country
			} else {
				producer += ", " + r.Country
			}
		}

		nameUz, nameRu := strings.TrimSpace(r.NameUz), strings.TrimSpace(r.NameRu)
		switch {
		case r.Code == "" || r.Code == "0":
			res.Skipped = append(res.Skipped, domain.LikiSkipped{Code: r.Id, Name: r.NameRu, Reason: "material_code is empty"})
			continue
		case nameUz == "" || nameRu == "":
			res.Skipped = append(res.Skipped, domain.LikiSkipped{Code: r.Id, Name: r.NameRu, Reason: "name is empty"})
			continue
		case producer == "":
			res.Skipped = append(res.Skipped, domain.LikiSkipped{Code: r.Id, Name: r.NameRu, Reason: "producer and country are empty"})
			continue
		}

		products = append(products, domain.LikiProduct{
			Code:       r.Code,
			NameUz:     nameUz,
			NameRu:     nameRu,
			ProducerUz: producer,
			ProducerRu: producer,
			Barcode:    strings.TrimSpace(r.Barcode),
			IkpuCode:   strings.TrimSpace(r.Mxik),
		})
	}

	for start := 0; start < len(products); start += likiProductsBatchSize {
		end := min(start+likiProductsBatchSize, len(products))
		batch, err := s.likiSend(ctx, "/seller/products", nil, products[start:end], end-start)
		if err != nil {
			return res, err
		}
		res.Batches = append(res.Batches, batch)
		res.Sent += end - start
	}

	s.log.Infof("liki products sync: sent %d, skipped %d (store %q)", res.Sent, len(res.Skipped), storeId)
	return res, nil
}

// region Pharmacies

// "08:00-22:00", "8:00 - 22:00", "08.00–22.00"
var likiWorkHoursRe = regexp.MustCompile(`^\s*(\d{1,2})[:.](\d{2})\s*[-–—]\s*(\d{1,2})[:.](\d{2})\s*$`)

// likiOperatingMode stores.work_hours / is_fullday dan haftalik jadval tuzadi.
// Bizda kunlar bo'yicha jadval yo'q, shuning uchun 7 kunning hammasiga bir xil vaqt yoziladi
// (Liki yuborilmagan kunni dam olish deb hisoblaydi).
func likiOperatingMode(workHours string, isFullday bool) (map[string][][2]string, bool) {
	period := [2]string{"00:00", "23:59"}

	if !isFullday {
		m := likiWorkHoursRe.FindStringSubmatch(workHours)
		if m == nil {
			return nil, false
		}

		h1, _ := strconv.Atoi(m[1])
		m1, _ := strconv.Atoi(m[2])
		h2, _ := strconv.Atoi(m[3])
		m2, _ := strconv.Atoi(m[4])
		if h2 == 24 && m2 == 0 {
			h2, m2 = 23, 59
		}
		if h1 > 23 || h2 > 23 || m1 > 59 || m2 > 59 {
			return nil, false
		}

		from := fmt.Sprintf("%02d:%02d", h1, m1)
		to := fmt.Sprintf("%02d:%02d", h2, m2)
		if from == "00:00" && (to == "00:00" || to == "23:59") {
			to = "23:59"
		}
		period = [2]string{from, to}
	}

	mode := make(map[string][][2]string, len(likiWeekDays))
	for _, d := range likiWeekDays {
		mode[d] = [][2]string{period}
	}
	return mode, true
}

func likiParseLocation(location string) (float64, float64, bool) {
	parts := strings.Split(strings.TrimSpace(location), ",")
	if len(parts) != 2 {
		return 0, 0, false
	}
	lat, err1 := strconv.ParseFloat(strings.TrimSpace(parts[0]), 64)
	long, err2 := strconv.ParseFloat(strings.TrimSpace(parts[1]), 64)
	if err1 != nil || err2 != nil || lat == 0 || long == 0 {
		return 0, 0, false
	}
	return lat, long, true
}

func digitsOnly(v string) string {
	var b strings.Builder
	for _, c := range v {
		if c >= '0' && c <= '9' {
			b.WriteRune(c)
		}
	}
	return b.String()
}

// SendLikiPharmacies aptekalarni Liki'ga yuboradi (POST /seller/pharmacies/import).
// storeIds bo'sh bo'lsa barcha faol aptekalar yuboriladi. Apteka kodi — stores.store_code.
// Liki ma'lumotni fon rejimida 5 daqiqa ichida qo'llaydi.
func (s *Services) SendLikiPharmacies(ctx context.Context, storeIds []string) (*domain.LikiSendResult, error) {
	var stores []domain.Store

	q := s.db.WithContext(ctx).Table("stores").
		Select("id, store_code, name, detailed_name, phone, address, location, work_hours, is_fullday").
		Where("is_active = true")
	if len(storeIds) > 0 {
		q = q.Where("id IN (?)", storeIds)
	}
	if err := q.Order("store_code").Scan(&stores).Error; err != nil {
		s.log.Errorf("could not get stores for liki sync: %v", err)
		return nil, domain.InternalServerError
	}

	res := &domain.LikiSendResult{Skipped: []domain.LikiSkipped{}, Batches: []domain.LikiBatchResult{}}

	if len(storeIds) > 0 && len(stores) < len(storeIds) {
		found := make(map[string]struct{}, len(stores))
		for _, st := range stores {
			found[st.Id] = struct{}{}
		}
		for _, id := range storeIds {
			if _, ok := found[id]; !ok {
				res.Skipped = append(res.Skipped, domain.LikiSkipped{Code: id, Reason: "store not found or not active"})
			}
		}
	}

	pharmacies := make([]domain.LikiPharmacy, 0, len(stores))
	for _, st := range stores {
		name := strings.TrimSpace(st.Name)
		if name == "" {
			res.Skipped = append(res.Skipped, domain.LikiSkipped{Code: st.Id, Reason: "name is empty"})
			continue
		}

		lat, long, ok := likiParseLocation(st.Location)
		if !ok {
			res.Skipped = append(res.Skipped, domain.LikiSkipped{Code: st.Id, Name: name,
				Reason: fmt.Sprintf("invalid location %q, expected \"lat,long\"", st.Location)})
			continue
		}

		mode, ok := likiOperatingMode(st.WorkHours, st.IsFullday)
		if !ok {
			res.Skipped = append(res.Skipped, domain.LikiSkipped{Code: st.Id, Name: name,
				Reason: fmt.Sprintf("invalid work_hours %q, expected \"08:00-22:00\" or is_fullday", st.WorkHours)})
			continue
		}

		pharmacies = append(pharmacies, domain.LikiPharmacy{
			Code:               strconv.Itoa(st.StoreCode),
			NameUz:             name,
			NameRu:             name,
			Filial:             strings.TrimSpace(st.DetailedName),
			Latitude:           lat,
			Longitude:          long,
			CityNameUz:         likiCityName,
			LocalizedAddressUz: strings.TrimSpace(st.Address),
			LocalizedAddressRu: strings.TrimSpace(st.Address),
			Phone:              digitsOnly(st.Phone),
			OperatingMode:      mode,
			IsOrderAvailable:   1,
			IsActive:           1,
		})
	}

	for start := 0; start < len(pharmacies); start += likiPharmaciesBatchSize {
		end := min(start+likiPharmaciesBatchSize, len(pharmacies))
		batch, err := s.likiSend(ctx, "/seller/pharmacies/import", nil, pharmacies[start:end], end-start)
		if err != nil {
			return res, err
		}
		res.Batches = append(res.Batches, batch)
		res.Sent += end - start
	}

	s.log.Infof("liki pharmacies sync: sent %d, skipped %d", res.Sent, len(res.Skipped))
	return res, nil
}

// region Stocks

// SendLikiStocks aptekadagi qoldiq va narxni Liki'ga yuboradi (POST /seller/avail/pharmacies/{store_code}).
//
// qty — eng katta partiyadagi butun qadoqlar soni: onlayn buyurtma ham bitta partiyadan yoziladi
// (GetOrCheckOnlineCartItems), /v1/liki/store-product/quantity bilan bir xil. Bron qilingan
// onlayn buyurtmalar store_products.unit_quantity dan allaqachon ayirilgan (reserveOnlineSaleStock).
// price — online_products_price (uzum) dagi so'nggi narx; narxi yo'q tovar yuborilmaydi.
//
// fullSync bo'lsa Full-Sync: 1 yuboriladi va Liki bu paketda yo'q tovarlarni aptekadan o'chiradi,
// shuning uchun bunday paket bo'laklarga bo'linmaydi — hammasi bitta so'rovda ketadi.
func (s *Services) SendLikiStocks(ctx context.Context, storeCode string, fullSync bool) (*domain.LikiSendResult, error) {
	var exists bool
	if err := s.db.WithContext(ctx).Raw("SELECT EXISTS (SELECT 1 FROM stores WHERE store_code = ?)", storeCode).Scan(&exists).Error; err != nil {
		s.log.Errorf("could not check store_code %s for liki stock sync: %v", storeCode, err)
		return nil, domain.InternalServerError
	}
	if !exists {
		return nil, domain.NewError(http.StatusNotFound, "store_code not found")
	}

	var rows []struct {
		Code         string  `gorm:"column:code"`
		Qty          int     `gorm:"column:qty"`
		Price        float64 `gorm:"column:price"`
		OfflinePrice float64 `gorm:"column:offline_price"`
	}

	query := `
	SELECT DISTINCT ON (sp.product_id)
		p.material_code::text                AS code,
		(sp.unit_quantity / p.unit_per_pack) AS qty,
		ROUND(opp.retail_price)              AS price,
		ROUND(COALESCE(sp.retail_price, 0))  AS offline_price
	FROM store_products sp
	JOIN products p ON p.id = sp.product_id
	JOIN LATERAL (
		SELECT retail_price
		FROM online_products_price
		WHERE product_id = sp.product_id AND type = ?
		ORDER BY created_at DESC
		LIMIT 1
	) opp ON TRUE
	WHERE sp.store_id = (SELECT id FROM stores WHERE store_code = ? LIMIT 1)
	AND p.requires_prescription = false
	AND p.unit_per_pack > 0
	AND p.material_code IS NOT NULL
	AND p.material_code <> 0
	AND sp.unit_quantity >= p.unit_per_pack
	AND opp.retail_price > 0
	ORDER BY sp.product_id, sp.unit_quantity DESC;`

	if err := s.db.WithContext(ctx).Raw(query, constants.ServiceTypeUzum, storeCode).Scan(&rows).Error; err != nil {
		s.log.Errorf("could not get store_products of store_code %s for liki stock sync: %v", storeCode, err)
		return nil, domain.InternalServerError
	}

	res := &domain.LikiSendResult{Skipped: []domain.LikiSkipped{}, Batches: []domain.LikiBatchResult{}}

	// Full-Sync bilan bo'sh paket aptekadagi hamma tovarni o'chirib yuboradi: buni tasodifan qilmaslik uchun.
	if len(rows) == 0 {
		return res, domain.NewError(http.StatusBadRequest, "store has no products with stock and online price, nothing to send")
	}

	items := make([]domain.LikiAvailItem, 0, len(rows))
	for _, r := range rows {
		item := domain.LikiAvailItem{Code: r.Code, Qty: r.Qty, Price: r.Price}
		if r.OfflinePrice > 0 {
			offline := r.OfflinePrice
			item.PriceOffline = &offline
		}
		items = append(items, item)
	}

	var headers map[string]string
	if fullSync {
		headers = map[string]string{"Full-Sync": "1"}
	}

	batch, err := s.likiSend(ctx, "/seller/avail/pharmacies/"+url.PathEscape(storeCode), headers, items, len(items))
	if err != nil {
		return res, err
	}
	res.Batches = append(res.Batches, batch)
	res.Sent = len(items)

	s.log.Infof("liki stock sync of store_code %s: sent %d (full_sync %v)", storeCode, res.Sent, fullSync)
	return res, nil
}

// region Orders

// GetLikiOrders Liki'dan buyurtmalar ro'yxatini oladi (GET /seller/orders/list/{mode}).
// mode: new — yangi buyurtmalar, canceled — yopilgan/bekor qilingan.
func (s *Services) GetLikiOrders(ctx context.Context, mode string, params *domain.LikiOrderListQuery) (*domain.LikiOrderListResponse, error) {
	query := url.Values{}
	if params.PharmacyCode != "" {
		query.Set("pharmacyCode", params.PharmacyCode)
	}
	if params.Page > 0 {
		query.Set("page", strconv.Itoa(params.Page))
	}
	if params.DtCreateFrom != "" {
		query.Set("dtCreateFrom", params.DtCreateFrom)
	}
	if params.DtCreateTo != "" {
		query.Set("dtCreateTo", params.DtCreateTo)
	}

	_, body, err := s.likiRequest(ctx, http.MethodGet, "/seller/orders/list/"+mode, query, nil, nil)
	if err != nil {
		return nil, err
	}

	var res domain.LikiOrderListResponse

	// Buyurtma bo'lmasa Liki hujjatdagi obyekt o'rniga bo'sh massiv "[]" qaytaradi.
	// Massiv kelsa, uni buyurtmalar ro'yxati deb o'qiymiz.
	if trimmed := bytes.TrimSpace(body); len(trimmed) == 0 || trimmed[0] == '[' {
		if len(trimmed) > 0 {
			if err = json.Unmarshal(trimmed, &res.List); err != nil {
				s.log.Errorf("could not parse liki orders list response %q: %v", string(body), err)
				return nil, domain.NewError(http.StatusBadGateway, "could not parse liki response: "+err.Error())
			}
		}
		if res.List == nil {
			res.List = []domain.LikiOrder{}
		}
		return &res, nil
	}

	if err = json.Unmarshal(body, &res); err != nil {
		s.log.Errorf("could not parse liki orders list response %q: %v", string(body), err)
		return nil, domain.NewError(http.StatusBadGateway, "could not parse liki response: "+err.Error())
	}
	if res.List == nil {
		res.List = []domain.LikiOrder{}
	}

	return &res, nil
}

// SetLikiOrderStatus buyurtma statusini Liki'ga yuboradi (POST /seller/orders/setstatus/packs).
func (s *Services) SetLikiOrderStatus(ctx context.Context, req *domain.LikiOrderStatusRequest) (*domain.LikiSendResponse, error) {
	_, body, err := s.likiRequest(ctx, http.MethodPost, "/seller/orders/setstatus/packs", nil, nil, req)
	if err != nil {
		return nil, err
	}

	var res domain.LikiSendResponse
	if err = json.Unmarshal(body, &res); err != nil {
		res.Message = string(body)
	}

	s.log.Infof("liki order %d status %d sent: %s", req.OrderID, req.StatusCode, res.Message)
	return &res, nil
}

// IsValidLikiStoreIds store_ids ro'yxatini tekshiradi (har biri UUID bo'lishi kerak).
func IsValidLikiStoreIds(ids []string) (string, bool) {
	for _, id := range ids {
		if _, err := uuid.Parse(id); err != nil {
			return id, false
		}
	}
	return "", true
}
