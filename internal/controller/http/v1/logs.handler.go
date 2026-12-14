package v1

import (
	"context"
	"fmt"

	"github.com/gin-gonic/gin"
	"github.com/xuri/excelize/v2"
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
		logs.GET("/epos-replacements/export-excel", h.ExportEposReplacements)
	}
}

// eposPackUnitText: jami miqdor bitta matnda — "10up(7/10)": 10 pochka va 10 donali pochkadan 7 dona.
// Qoldiq dona bo'lmasa faqat "10up". unit_per_pack noma'lum bo'lsa 1 deb olinadi (service bilan bir xil).
func eposPackUnitText(r domain.EposReplacementNameCount) string {
	upp := 1
	if r.UnitPerPack != nil && *r.UnitPerPack > 0 {
		upp = *r.UnitPerPack
	}
	if r.UnitQty == 0 {
		return fmt.Sprintf("%dup", r.PackQty)
	}
	return fmt.Sprintf("%dup(%d/%d)", r.PackQty, r.UnitQty, upp)
}

// ExportEposReplacements godoc
// @Summary      EPOS almashtirilgan tovarlar — Excel
// @Description  1-list: muammoli tovar (original.name) va necha marta muammo bo'lgani. 2-list: o'rniga berilgan tovar (replacements[].name) va necha marta qo'llanilgani. Filtrlar /logs/epos-replacements bilan bir xil, limit/offset yo'q.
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
// @Success      200  {object}  v1.Response
// @Failure      400  {object}  v1.Response
// @Failure      500  {object}  v1.Response
// @Router       /logs/epos-replacements/export-excel [GET]
func (h *LogHandler) ExportEposReplacements(c *gin.Context) {
	var params domain.EposReplacementParams
	if err := c.ShouldBindQuery(&params); err != nil {
		handleServiceResponse(c, nil, domain.InvalidQueryError)
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), constants.ContextTimeoutForReports)
	defer cancel()

	originals, replacements, err := h.service.GetEposReplacementNameCounts(ctx, &params)
	if err != nil {
		handleServiceResponse(c, nil, err)
		return
	}

	f := excelize.NewFile()
	defer f.Close()

	originalRows := make([][]any, 0, len(originals))
	for _, r := range originals {
		var upp, materialCode any
		if r.UnitPerPack != nil {
			upp = *r.UnitPerPack
		}
		if r.MaterialCode != nil {
			materialCode = *r.MaterialCode
		}
		originalRows = append(originalRows, []any{materialCode, r.Name, upp, r.SaleCount, r.Count, eposPackUnitText(r)})
	}
	replacementRows := make([][]any, 0, len(replacements))
	for _, r := range replacements {
		var upp, materialCode any
		if r.UnitPerPack != nil {
			upp = *r.UnitPerPack
		}
		if r.MaterialCode != nil {
			materialCode = *r.MaterialCode
		}
		replacementRows = append(replacementRows, []any{materialCode, r.Name, upp, r.SaleCount, r.Count, eposPackUnitText(r)})
	}

	sheets := []struct {
		name    string
		headers []string
		widths  []float64
		rows    [][]any
	}{
		{"Muammoli tovarlar", []string{"Material kod", "Tovar nomi", "Pochkadagi dona (unit_per_pack)", "Cheklar soni", "Muammo soni", "Jami (pochka/dona)"}, []float64{16, 60, 18, 18, 18, 20}, originalRows},
		{"O'rniga berilgan", []string{"Material kod", "Tovar nomi", "Pochkadagi dona (unit_per_pack)", "Cheklar soni", "Qo'llanilgan soni", "Jami (pochka/dona)"}, []float64{16, 60, 18, 18, 18, 20}, replacementRows},
	}
	for i, sh := range sheets {
		if i == 0 {
			_ = f.SetSheetName("Sheet1", sh.name)
		} else if _, err := f.NewSheet(sh.name); err != nil {
			h.log.Errorf("could not create excel sheet: %v", err)
			handleServiceResponse(c, nil, domain.InternalServerError)
			return
		}
		if err := setExcelHeaders(f, sh.name, sh.headers); err != nil {
			h.log.Errorf("could not set excel headers: %v", err)
			handleServiceResponse(c, nil, domain.InternalServerError)
			return
		}
		for k, w := range sh.widths {
			col, _ := excelize.ColumnNumberToName(k + 1)
			_ = f.SetColWidth(sh.name, col, col, w)
		}
		for j, r := range sh.rows {
			cell, _ := excelize.CoordinatesToCellName(1, j+2)
			_ = f.SetSheetRow(sh.name, cell, &r)
		}
	}

	saveExcelToUploads(c, f, *h.log, "epos_replacements")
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
