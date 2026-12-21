package v1

import (
	"context"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/pharma-crm-backend/domain"
)

// UzQR (Yagona QR) — kassa uchun dinamik QR to'lovi.
// Kassa oqimi: POST /uzqr/invoice → QR ko'rsatiladi → har 3 s GET /uzqr/invoice/status →
// status=2 bo'lgach /sale/final (Yagona QR summasi bilan) → EPOS → /sale/epos-result.

// uzqrHandlerTimeout — QR yaratishda eski QR bekor qilinib yangisi yaratilishi mumkin: 2 x 20 s
const uzqrHandlerTimeout = 45 * time.Second

type UzqrHandler struct {
	*Handler
}

func (h *Handler) NewUzqrHandler(r *gin.RouterGroup) {
	uzqr := &UzqrHandler{h}
	uzqr.UzqrRoutes(r)
}

func (h *UzqrHandler) UzqrRoutes(r *gin.RouterGroup) {
	uzqr := r.Group("/uzqr")
	{
		uzqr.POST("/invoice", h.CreateInvoice)
		uzqr.GET("/invoice/status", h.InvoiceStatus)
		uzqr.POST("/invoice/cancel", h.CancelInvoice)
		uzqr.GET("/check", h.CheckSettings)
	}
}

// CreateInvoice godoc
// @Summary 	Yagona QR: sotuv uchun dinamik QR yaratish
// @Description Shu summadagi kutilayotgan QR bo'lsa o'sha qaytadi; summa o'zgargan bo'lsa eskisi bekor qilinadi.
// @Description qr_text — QR rasmi shu matndan chiziladi. status: 0 yaratilmoqda, 1 to'lov kutilmoqda, 2 to'landi, 3 rad/bekor.
// @Description Xatolar: uzqr.not.configured (400), uzqr.sale.already.paid (409), uzqr.request.in_progress (409),
// @Description uzqr.auth.failed / uzqr.unavailable (424).
// @Tags 	uzqr
// @Security BearerAuth
// @Accept 	json
// @Produce json
// @Param 	input body domain.UzqrInvoiceRequest true "sale_id va Yagona QR summasi"
// @Success 200 {object} v1.Response{data=domain.UzqrInvoice}
// @Failure 400 {object} v1.Response
// @Failure 409 {object} v1.Response
// @Failure 424 {object} v1.Response
// @Router /uzqr/invoice [post]
func (h *UzqrHandler) CreateInvoice(c *gin.Context) {
	user := h.service.GetSignedUser(c)
	if user.UserId == "" {
		handleServiceResponse(c, nil, domain.UnauthorizedError)
		return
	}
	var body domain.UzqrInvoiceRequest
	if err := c.ShouldBindJSON(&body); err != nil {
		handleServiceResponse(c, nil, domain.BadRequestError)
		return
	}
	// UzQR so'rovi 20 s gacha (hujjat), so'rov konteksti bekor bo'lsa ham invoys holati saqlansin
	ctx, cancel := context.WithTimeout(context.Background(), uzqrHandlerTimeout)
	defer cancel()

	res, err := h.service.CreateUzqrInvoice(ctx, user, &body)
	handleServiceResponse(c, res, err)
}

// InvoiceStatus godoc
// @Summary 	Yagona QR: to'lov holati (polling, har 3 soniyada)
// @Description status=2 — to'landi (pay_id bor), /sale/final ga o'tiladi. status=3 — rad etildi / bekor, polling to'xtaydi.
// @Description UzQR vaqtincha javob bermasa xato emas, oxirgi ma'lum holat qaytadi.
// @Tags 	uzqr
// @Security BearerAuth
// @Produce json
// @Param 	sale_id query string true "sale id"
// @Success 200 {object} v1.Response{data=domain.UzqrInvoice}
// @Failure 404 {object} v1.Response
// @Router /uzqr/invoice/status [get]
func (h *UzqrHandler) InvoiceStatus(c *gin.Context) {
	user := h.service.GetSignedUser(c)
	if user.UserId == "" {
		handleServiceResponse(c, nil, domain.UnauthorizedError)
		return
	}
	saleId := c.Query("sale_id")
	if saleId == "" {
		handleServiceResponse(c, nil, domain.BadRequestError)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), uzqrHandlerTimeout)
	defer cancel()

	res, err := h.service.GetUzqrInvoiceStatus(ctx, user, saleId)
	handleServiceResponse(c, res, err)
}

// CancelInvoice godoc
// @Summary 	Yagona QR: to'lovni kutishni bekor qilish
// @Description Javobda status=2 bo'lsa xaridor ulgurib to'lagan — sotuv to'langan deb davom ettiriladi.
// @Tags 	uzqr
// @Security BearerAuth
// @Accept 	json
// @Produce json
// @Param 	input body domain.UzqrSaleRequest true "sale_id"
// @Success 200 {object} v1.Response{data=domain.UzqrInvoice}
// @Failure 404 {object} v1.Response
// @Failure 424 {object} v1.Response
// @Router /uzqr/invoice/cancel [post]
func (h *UzqrHandler) CancelInvoice(c *gin.Context) {
	user := h.service.GetSignedUser(c)
	if user.UserId == "" {
		handleServiceResponse(c, nil, domain.UnauthorizedError)
		return
	}
	var body domain.UzqrSaleRequest
	if err := c.ShouldBindJSON(&body); err != nil {
		handleServiceResponse(c, nil, domain.BadRequestError)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), uzqrHandlerTimeout)
	defer cancel()

	res, err := h.service.CancelUzqrInvoice(ctx, user, body.SaleId)
	handleServiceResponse(c, res, err)
}

// CheckSettings godoc
// @Summary 	Yagona QR: dorixona kalitini tekshirish
// @Description UzQR'ga bo'sh invoice/create yuboriladi: 400 — kalit to'g'ri (ok=true), 401 — kalit yoki INN noto'g'ri.
// @Tags 	uzqr
// @Security BearerAuth
// @Produce json
// @Param 	store_id query string false "dorixona (bo'sh bo'lsa — foydalanuvchining dorixonasi)"
// @Success 200 {object} v1.Response{data=domain.UzqrCheckResponse}
// @Router /uzqr/check [get]
func (h *UzqrHandler) CheckSettings(c *gin.Context) {
	user := h.service.GetSignedUser(c)
	if user.UserId == "" {
		handleServiceResponse(c, nil, domain.UnauthorizedError)
		return
	}
	storeId := c.Query("store_id")
	if storeId == "" {
		storeId = user.StoreId
	}
	if storeId == "" {
		handleServiceResponse(c, nil, domain.BadRequestError)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), uzqrHandlerTimeout)
	defer cancel()

	res, err := h.service.CheckUzqrSettings(ctx, storeId)
	handleServiceResponse(c, res, err)
}
