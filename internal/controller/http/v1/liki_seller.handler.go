package v1

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/pharma-crm-backend/domain"
	"github.com/pharma-crm-backend/internal/services"
)

// Liki Seller API (https://api.liki.uz/documentation/seller) ga ma'lumot yuborish.
// Bu endpointlarni biz o'zimiz (admin panel / qo'lda) chaqiramiz, Liki emas.
// Keyinchalik shu service funksiyalari cron'dan ham chaqiriladi.

type LikiSellerHandler struct {
	*Handler
}

func (h *Handler) NewLikiSellerHandler(r *gin.RouterGroup) {
	liki := &LikiSellerHandler{h}
	liki.LikiSellerRoutes(r)
}

func (h *LikiSellerHandler) LikiSellerRoutes(r *gin.RouterGroup) {
	seller := r.Group("/liki/seller")
	seller.POST("/products", h.SendProducts)
	seller.POST("/pharmacies", h.SendPharmacies)
	seller.POST("/stocks/:store_code", h.SendStocks)
	seller.GET("/orders/:mode", h.GetOrders)
	seller.POST("/orders/status", h.SetOrderStatus)
}

// Butun katalog yoki to'liq qoldiq yuborilishi bir daqiqadan oshishi mumkin.
const likiSellerTimeout = 5 * time.Minute

func likiSellerContext(c *gin.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(c.Request.Context(), likiSellerTimeout)
}

// Send Products godoc
// @Summary 	Send products to Liki
// @Description Tovarlar ma'lumotnomasini Liki'ga yuboradi (Liki: POST /seller/products), 1000 tadan paket qilib.
// @Description Retseptsiz va onlayn narxi (uzum) kiritilgan tovarlar yuboriladi. Tovar kodi — products.material_code, material_code siz tovar skipped da qaytadi.
// @Description store_id berilsa faqat shu aptekada kamida bitta butun qadog'i bor tovarlar yuboriladi.
// @Description Nomi yoki ishlab chiqaruvchisi (va davlati) yo'q tovarlar yuborilmaydi va skipped da qaytadi.
// @Description batches[].response — Liki javobi: 202 bo'lsa rad etilganlar errors[] da.
// @Tags 		Liki Seller
// @Security    BearerAuth
// @Accept 		json
// @Produce 	json
// @Param 		body body domain.LikiProductsSendRequest false "store_id (ixtiyoriy)"
// @Success 	200 {object} Response{data=domain.LikiSendResult}
// @Failure 	400 {object} Response
// @Failure 	424 {object} Response "LIKI_API_TOKEN sozlanmagan"
// @Failure 	502 {object} Response "Liki xato qaytardi"
// @Router 		/liki/seller/products [POST]
func (h *LikiSellerHandler) SendProducts(c *gin.Context) {
	var body domain.LikiProductsSendRequest
	if c.Request.ContentLength > 0 {
		if err := c.ShouldBindJSON(&body); err != nil {
			handleResponse(c, BadRequest, "invalid request body")
			return
		}
	}

	body.StoreId = strings.TrimSpace(body.StoreId)
	if body.StoreId != "" {
		if _, err := uuid.Parse(body.StoreId); err != nil {
			handleResponse(c, BadRequest, "invalid store_id")
			return
		}
	}

	ctx, cancel := likiSellerContext(c)
	defer cancel()

	res, err := h.service.SendLikiProducts(ctx, body.StoreId)
	handleLikiSellerResponse(c, res, err)
}

// Send Pharmacies godoc
// @Summary 	Send pharmacies to Liki
// @Description Aptekalarni Liki'ga yuboradi (Liki: POST /seller/pharmacies/import). Apteka kodi — stores.store_code.
// @Description store_ids bo'sh bo'lsa barcha faol aptekalar yuboriladi. Liki ularni 5 daqiqa ichida qo'llaydi.
// @Description Koordinata stores.location ("lat,long") dan, ish vaqti stores.work_hours ("08:00-22:00") yoki is_fullday dan olinadi
// @Description va haftaning 7 kuniga bir xil yoziladi. Bular noto'g'ri bo'lgan apteka yuborilmaydi va skipped da qaytadi.
// @Tags 		Liki Seller
// @Security    BearerAuth
// @Accept 		json
// @Produce 	json
// @Param 		body body domain.LikiPharmaciesSendRequest false "store_ids (ixtiyoriy)"
// @Success 	200 {object} Response{data=domain.LikiSendResult}
// @Failure 	400 {object} Response
// @Failure 	424 {object} Response "LIKI_API_TOKEN sozlanmagan"
// @Failure 	502 {object} Response "Liki xato qaytardi"
// @Router 		/liki/seller/pharmacies [POST]
func (h *LikiSellerHandler) SendPharmacies(c *gin.Context) {
	var body domain.LikiPharmaciesSendRequest
	if c.Request.ContentLength > 0 {
		if err := c.ShouldBindJSON(&body); err != nil {
			handleResponse(c, BadRequest, "invalid request body")
			return
		}
	}

	ids := make([]string, 0, len(body.StoreIds))
	for _, id := range body.StoreIds {
		if id = strings.TrimSpace(id); id != "" {
			ids = append(ids, id)
		}
	}
	if bad, ok := services.IsValidLikiStoreIds(ids); !ok {
		handleResponse(c, BadRequest, "invalid store_id: "+bad)
		return
	}

	ctx, cancel := likiSellerContext(c)
	defer cancel()

	res, err := h.service.SendLikiPharmacies(ctx, ids)
	handleLikiSellerResponse(c, res, err)
}

// Send Stocks godoc
// @Summary 	Send store stock and prices to Liki
// @Description Aptekadagi qoldiq va narxni Liki'ga yuboradi (Liki: POST /seller/avail/pharmacies/{store_code}).
// @Description qty — eng katta partiyadagi butun qadoqlar soni (onlayn buyurtma bitta partiyadan yoziladi),
// @Description price — online_products_price (uzum) narxi, priceOffline — store_products.retail_price.
// @Description full_sync=true (default) bo'lsa Full-Sync: 1 yuboriladi: Liki paketda yo'q tovarlarni shu aptekadan o'chiradi.
// @Description Javobdagi not_found_codes — Liki'da yo'q tovarlar (avval /liki/seller/products yuboring),
// @Description not_linked_codes — Liki hali o'z katalogiga bog'lamagan tovarlar (ularning qoldig'i saqlanmaydi).
// @Tags 		Liki Seller
// @Security    BearerAuth
// @Produce 	json
// @Param 		store_code 	path 	int 	true 	"Store code"
// @Param 		full_sync 	query 	bool 	false 	"Full-Sync (default true)"
// @Success 	200 {object} Response{data=domain.LikiSendResult}
// @Failure 	400 {object} Response
// @Failure 	404 {object} Response
// @Failure 	424 {object} Response "LIKI_API_TOKEN sozlanmagan"
// @Failure 	502 {object} Response "Liki xato qaytardi"
// @Router 		/liki/seller/stocks/{store_code} [POST]
func (h *LikiSellerHandler) SendStocks(c *gin.Context) {
	storeCode := strings.TrimSpace(c.Param("store_code"))
	if _, err := strconv.Atoi(storeCode); err != nil {
		handleResponse(c, BadRequest, "invalid store_code")
		return
	}

	fullSync := true
	if v := c.Query("full_sync"); v != "" {
		parsed, err := strconv.ParseBool(v)
		if err != nil {
			handleResponse(c, BadRequest, "invalid full_sync")
			return
		}
		fullSync = parsed
	}

	ctx, cancel := likiSellerContext(c)
	defer cancel()

	res, err := h.service.SendLikiStocks(ctx, storeCode, fullSync)
	handleLikiSellerResponse(c, res, err)
}

// Get Orders godoc
// @Summary 	Get Liki orders
// @Description Liki'dan buyurtmalar ro'yxatini oladi (Liki: GET /seller/orders/list/{mode}), javob o'zgartirilmasdan qaytadi.
// @Description mode: new — yangi buyurtmalar, canceled — yopilgan/bekor qilingan.
// @Description Sana formati: "2026-12-05 09:00:00". pharmacy_code — stores.id.
// @Tags 		Liki Seller
// @Security    BearerAuth
// @Produce 	json
// @Param 		mode 			path 	string 	true 	"new | canceled"
// @Param 		pharmacy_code 	query 	string 	false 	"Store ID"
// @Param 		page 			query 	int 	false 	"Page (default 1)"
// @Param 		dt_create_from 	query 	string 	false 	"2026-12-05 00:00:00"
// @Param 		dt_create_to 	query 	string 	false 	"2026-12-05 23:59:59"
// @Success 	200 {object} Response{data=domain.LikiOrderListResponse}
// @Failure 	400 {object} Response
// @Failure 	424 {object} Response "LIKI_API_TOKEN sozlanmagan"
// @Failure 	502 {object} Response "Liki xato qaytardi"
// @Router 		/liki/seller/orders/{mode} [GET]
func (h *LikiSellerHandler) GetOrders(c *gin.Context) {
	mode := c.Param("mode")
	if mode != "new" && mode != "canceled" {
		handleResponse(c, BadRequest, "mode must be new or canceled")
		return
	}

	var params domain.LikiOrderListQuery
	if err := c.ShouldBindQuery(&params); err != nil {
		handleResponse(c, BadRequest, "invalid query params")
		return
	}

	ctx, cancel := likiSellerContext(c)
	defer cancel()

	res, err := h.service.GetLikiOrders(ctx, mode, &params)
	handleLikiSellerResponse(c, res, err)
}

// Set Order Status godoc
// @Summary 	Set Liki order status
// @Description Buyurtma statusini Liki'ga yuboradi (Liki: POST /seller/orders/setstatus/packs).
// @Description statusCode: 2 — qabul qilindi, 3 — bron qilindi (bookDate bilan, berilmasa 48 soat), 4 — bajarildi, 5 — bekor qilindi (sababi comment da).
// @Description Faqat to'liq bekor qilish mumkin. 4 yoki 5 dan keyin status o'zgarmaydi.
// @Description items — Liki hujjatida majburiy, lekin tuzilishi yozilmagan: kelgan qiymat o'zgartirilmasdan uzatiladi.
// @Tags 		Liki Seller
// @Security    BearerAuth
// @Accept 		json
// @Produce 	json
// @Param 		body body domain.LikiOrderStatusRequest true "status"
// @Success 	200 {object} Response{data=domain.LikiSendResponse}
// @Failure 	400 {object} Response
// @Failure 	424 {object} Response "LIKI_API_TOKEN sozlanmagan"
// @Failure 	502 {object} Response "Liki xato qaytardi"
// @Router 		/liki/seller/orders/status [POST]
func (h *LikiSellerHandler) SetOrderStatus(c *gin.Context) {
	var body domain.LikiOrderStatusRequest
	if err := c.ShouldBindJSON(&body); err != nil {
		handleResponse(c, BadRequest, err.Error())
		return
	}

	ctx, cancel := likiSellerContext(c)
	defer cancel()

	res, err := h.service.SetLikiOrderStatus(ctx, &body)
	handleLikiSellerResponse(c, res, err)
}

// handleLikiSellerResponse xatoda ham to'plangan natijani (masalan, birinchi paketlar yuborilgan bo'lsa) qaytaradi.
func handleLikiSellerResponse(c *gin.Context, data any, err error) {
	if err == nil {
		handleResponse(c, OK, data)
		return
	}

	code, message := http.StatusInternalServerError, err.Error()
	if domainErr, ok := err.(*domain.Error); ok {
		code, message = domainErr.Code, domainErr.Message
	}

	c.JSON(code, Response{
		Ok:      false,
		Code:    code,
		Message: message,
		Data:    data,
	})
}
