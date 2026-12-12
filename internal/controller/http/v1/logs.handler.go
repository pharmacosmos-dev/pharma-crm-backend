package v1

import (
	"context"

	"github.com/gin-gonic/gin"
	"github.com/pharma-crm-backend/domain"
	"github.com/pharma-crm-backend/domain/constants"
	"github.com/pharma-crm-backend/pkg/utils"
)

type LogHandler struct {
	*Handler
}

func (h *Handler) NewLogHandler(r *gin.RouterGroup) {
	helper := &LogHandler{h}
	helper.LogRoutes(r)
}

func (h *LogHandler) LogRoutes(r *gin.RouterGroup) {
	logs := r.Group("/logs")
	{
		logs.GET("", h.FetchLogs)
		logs.GET("/epos-replacements", h.EposReplacements)
	}
}

// EposReplacements godoc
// @Summary      EPOS chekida almashtirilgan tovarlar hisoboti
// @Description  epos-result ga frontend yuborgan epos_body dan: apteka, sotuvchi, chek raqami, muammoli tovar va markirovka, soni, o'rniga berilgan tovar(lar) va soni, summa, sabab, vaqt. summary — filtrlangan natija bo'yicha jami (soni, summa, cheklar, aptekalar, sabablar bo'yicha).
// @Tags         Logs
// @Security     BearerAuth
// @Produce      json
// @Param        start_date   query  string  false  "Boshlanish vaqti: RFC3339 (2026-12-12T00:00:00+05:00) yoki YYYY-MM-DD (Toshkent sanasi)"
// @Param        end_date     query  string  false  "Tugash vaqti: RFC3339 (shu soniya ham kiradi) yoki YYYY-MM-DD (shu kun ham kiradi)"
// @Param        store_id     query  string  false  "Apteka ID"
// @Param        seller_id    query  string  false  "Sotuvchi (employee) ID"
// @Param        reason       query  string  false  "Alishtirish sababi, masalan EPOS_SOLD"
// @Param        product      query  string  false  "Muammoli tovar nomi bo'yicha qidiruv"
// @Param        marking      query  string  false  "Markirovka bo'yicha qidiruv"
// @Param        sale_number  query  string  false  "Chek (savdo) raqami"
// @Param        limit        query  int     false  "Limit"
// @Param        offset       query  int     false  "Offset"
// @Success      200  {object}  v1.Response{data=[]domain.EposReplacement}
// @Failure      400  {object}  v1.Response
// @Failure      500  {object}  v1.Response
// @Router       /logs/epos-replacements [GET]
func (h *LogHandler) EposReplacements(c *gin.Context) {
	var params domain.EposReplacementParams
	if err := c.ShouldBindQuery(&params); err != nil {
		handleServiceResponse(c, nil, domain.InvalidQueryError)
		return
	}
	params.Limit, params.Offset = defaultLimitOffset(params.Limit, params.Offset)

	ctx, cancel := context.WithTimeout(context.Background(), constants.ContextTimeoutForReports)
	defer cancel()

	res, summary, err := h.service.GetEposReplacements(ctx, &params)
	if err != nil {
		handleServiceResponse(c, nil, err)
		return
	}

	result := utils.ListResponse(res, summary.TotalCount, params.Limit, params.Offset)
	result["summary"] = summary

	handleResponse(c, OK, result)
}

// FetLogs godoc
// @Summary Get all transaction stats
// @Description Get all transaction stats
// @Tags 	Logs
// @Security     BearerAuth
// @Produce json
// @Param   start_date 	query string false "Start Date"
// @Param   end_date 	query string false "End Date"
// @Param   provider_type query string false "Type might be -> (payme, click, alif, epos, dmed, uzum, revolution, max_price, transfers, return, packaging, epos_body)"
// @Param   limit  query int false "Limit"
// @Param   offset query int false "Offset"
// @Success 200 {object} v1.Response
// @Failure 400 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /logs [GET]
func (h *LogHandler) FetchLogs(c *gin.Context) {
	var params domain.LogParams
	if err := c.ShouldBindQuery(&params); err != nil {
		handleServiceResponse(c, nil, domain.InvalidQueryError)
		return
	}

	params.Limit, params.Offset = defaultLimitOffset(params.Limit, params.Offset)

	ctx, cancel := context.WithTimeout(context.Background(), constants.DefaultContextTimeout)
	defer cancel()

	res, totalCount, err := h.service.GetLogs(ctx, &params)
	if err != nil {
		handleServiceResponse(c, nil, err)
		return
	}

	result := utils.ListResponse(res, totalCount, params.Limit, params.Offset)

	handleResponse(c, OK, result)
}
