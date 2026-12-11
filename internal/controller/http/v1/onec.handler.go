package v1

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"sync"

	"github.com/gin-gonic/gin"
	"github.com/pharma-crm-backend/domain"
	"github.com/pharma-crm-backend/domain/constants"
	"github.com/pharma-crm-backend/pkg/etc"
	"github.com/pharma-crm-backend/pkg/utils"
	"gorm.io/gorm"
)

type ProductOnecHandler struct {
	*Handler
}

func (h *Handler) NewProductOnecHandler(r *gin.RouterGroup) {
	product1c := &ProductOnecHandler{h}
	product1c.ProductOnecRoutes(r)
}

func (h *ProductOnecHandler) ProductOnecRoutes(r *gin.RouterGroup) {
	onec := r.Group("/product1c")
	logger := OnecRequestLogger(h.db, h.log)
	{
		onec.POST("", logger, h.Create)
		onec.GET("/list", h.ListProductByStoreCode)
		onec.POST("/repricing", logger, h.ProductRepricing)
		onec.POST("/multi-repricing", logger, h.MultiProductRepricing)
		onec.POST("/quantity", logger, h.UpdateQuantity)
		onec.POST("/token-asil-belgi", h.GetToken)
		onec.POST("/token-xtrace", h.SaveXtraceToken)
		onec.POST("/max-price-changing", logger, h.CreateMaxPriceChanging)
		onec.POST("/barcode/create-or-update", h.CreateOrUpdateBarcodes)
		onec.POST("/uzumtezkor/repricing-products", logger, h.InsertFromOnec)
		onec.POST("/transfer/create-and-send", h.CreateAndSendForOnec)
		onec.POST("/return/create-and-send", h.CreateAndSendReturnForOnec)
		onec.POST("/report/store-stats", h.StoreReportStats)
		onec.GET("/sale/list", h.GetSales)
		onec.POST("/reserved-products/import", logger, h.ImportReservedProducts)
		onec.POST("/reserve/get-complete", logger, h.GetCompleteReserve)
	}
	r.POST("/generate-token", h.GenerateOnecToken)
}

// Create 	godoc
// @Summary Create a product
// @Description Create a product from the request body
// @Tags 	1C Api
// @Security     BearerAuth
// @Accept 	json
// @Produce json
// @Param 	product body domain.CreateOnecImportDto true "product"
// @Success 200 {object} v1.Response
// @Failure 400 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /product1c [POST]
func (h *ProductOnecHandler) Create(c *gin.Context) {
	var body domain.CreateOnecImportDto
	// bind request body
	if err := c.ShouldBindJSON(&body); err != nil {
		h.log.Errorf("could not bind onec import request: %v", err)
		handleServiceResponse(c, BadRequest, domain.InvalidRequestBodyError)
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), constants.ContextTimeoutForReports)
	defer cancel()

	err := h.service.CreateImportFromOnec(ctx, &body)
	if err != nil {
		handleServiceResponse(c, nil, err)
		return
	}

	handleResponse(c, OK, "CREATED")
}

// Get product list godoc
// @Summary Get product list by store_code
// @Description Get product list by store_code
// @Tags 	1C Api
// @Security     BearerAuth
// @Accept 	json
// @Produce json
// @Param   limit 			query int false "Limit"
// @Param   offset 			query int false "Offset"
// @Param 	store_code 		query string false "Store CODE"
// @Param 	material_code 	query string false "Material Code"
// @Success 200 {object} v1.Response
// @Failure 400 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /product1c/list [GET]
func (h *ProductOnecHandler) ListProductByStoreCode(c *gin.Context) {
	var (
		storeCode    = c.Query("store_code")
		materialCode = c.Query("material_code")
	)
	// parse limit and offset
	limitStr := c.DefaultQuery("limit", "10000000")
	offsetStr := c.DefaultQuery("offset", "0")

	limit, err := strconv.Atoi(limitStr)
	if err != nil {
		handleServiceResponse(c, BadRequest, domain.InvalidQueryError)
		return
	}

	offset, err := strconv.Atoi(offsetStr)
	if err != nil {
		handleServiceResponse(c, BadRequest, domain.InvalidQueryError)
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), constants.DefaultContextTimeout)
	defer cancel()

	query := h.db.WithContext(ctx).
		Select(
			"sp.id",
			"p.material_code",
			"p.name",
			"s.name as store_name",
			"s.store_code",
			"p.barcode",
			"COALESCE(pr.code, '') as manufacturer",
			"ROUND(sp.unit_quantity::numeric/p.unit_per_pack, 4) as quantity",
			"sp.serial_number",
			"COALESCE(sp.expire_date, '3000-01-01') AS expire_date",
			"sp.retail_price",
			"sp.supply_price",
			"ROUND((sp.unit_quantity::numeric/p.unit_per_pack) * retail_price, 2) AS sum",
		).
		Table("store_products sp").
		Joins("JOIN products p ON sp.product_id = p.id").
		Joins("JOIN stores s ON sp.store_id = s.id").
		Joins("LEFT JOIN producers pr ON p.producer_id = pr.id").
		Where("sp.unit_quantity > 0")

	if storeCode != "" {
		store, err := h.service.GetStoreByField("store_code", storeCode)
		if err != nil {
			handleServiceResponse(c, InternalError, domain.InternalServerError)
			return
		}
		query = query.Where("sp.store_id = ?", store.Id)
	}

	if materialCode != "" {
		code, err := strconv.ParseInt(materialCode, 10, 64)
		if err != nil {
			handleServiceResponse(c, InternalError, domain.InvalidQueryError)
			return
		}
		productId, err := h.service.GetProductIdByCode(ctx, code)
		if err != nil {
			handleServiceResponse(c, InternalError, err)
			return
		}
		query = query.Where("sp.product_id = ?", productId)
	}

	var res []domain.OnecProductRes
	err = query.WithContext(ctx).Limit(limit).Offset(offset).Find(&res).Error
	if err != nil {
		h.log.Errorf("could not get product list: %v", err)
		handleServiceResponse(c, InternalError, domain.InternalServerError)
		return
	}

	handleResponse(c, OK, res)
}

// Update retail price by 1C
// @Summary Update retail price by 1C
// @Description Update retail price by 1C
// @Tags 	1C Api
// @Security     BearerAuth
// @Accept 	json
// @Produce json
// @Param 	product body domain.OnecRepricingRequest true "product"
// @Success 200 {object} v1.Response
// @Failure 400 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /product1c/repricing [POST]
func (h *ProductOnecHandler) ProductRepricing(c *gin.Context) {
	var (
		body  domain.OnecRepricingRequest
		store domain.Store
	)
	// bind request body
	if err := c.ShouldBindJSON(&body); err != nil {
		handleServiceResponse(c, BadRequest, domain.InvalidRequestBodyError)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), constants.DefaultContextTimeout)
	defer cancel()

	// get store info
	err := h.db.WithContext(ctx).First(&store, "store_code = ?", body.Apteka.StoreCode).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			handleServiceResponse(c, NotFound, domain.NotFoundError)
			return
		}
		h.log.Errorf("could not get store info: %v", err)
		handleServiceResponse(c, InternalError, domain.InternalServerError)
		return
	}

	// validate products exists or no
	if len(body.Товары) < 1 {
		handleResponse(c, BadRequest, "received.empty.products")
		return
	}

	// start transaction
	tx := h.db.Begin()
	defer func() {
		if r := recover(); r != nil {
			tx.Rollback()
		}
	}()

	// check if price revalution already exists
	var res *domain.PriceRevalution
	err = tx.WithContext(ctx).First(&res, "name = ? ", body.Dok.DocumentNumber).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			// create new price revalution
			res, err = h.service.CreateRepricingByOnec(ctx, tx, &domain.RepricingRequest{
				Name:      body.Dok.DocumentNumber,
				StoreId:   store.Id,
				CreatedBy: nil,
				Type:      "retail_price",
				Status:    constants.GeneralStatusCompleted,
			})
			if err != nil {
				_ = tx.Rollback()
				h.log.Errorf("could not create new price_revalution: %v", err)
				handleServiceResponse(c, InternalError, domain.NotFoundError)
				return
			}
		} else {
			// Handle any other database error (not RecordNotFound)
			_ = tx.Rollback()
			handleServiceResponse(c, InternalError, domain.InternalServerError)
			return
		}
	}

	// collect price revalution details
	var products []domain.PriceRevalutionDetailRequest
	for _, v := range body.Товары {
		// get product_id by material_code
		var productId string
		productId, err = h.service.GetProductIdByCode(ctx, int64(v.MaterialCode))
		if err != nil {
			_ = tx.Rollback()
			handleServiceResponse(c, nil, domain.NotFoundError)
			return
		}
		// update retail price by store_product id
		err = h.service.UpdateRetailPrice(ctx, tx, v.Id, v.NewRetailPrice)
		if err != nil {
			_ = tx.Rollback()
			h.log.Errorf("could not update retail_price: %v", err)
			handleServiceResponse(c, InternalError, domain.InternalServerError)
			return
		}
		// collect detail data
		products = append(products, domain.PriceRevalutionDetailRequest{
			PriceRevalutionId: res.Id,
			ProductId:         productId,
			StoreProductId:    v.Id,
			OldRetailPrice:    v.RetailPrice,
			NewRetailPrice:    v.NewRetailPrice,
			OldSupplyPrice:    v.SupplyPrice,
			OldExpireDate:     v.ExpireDate,
			SerialNumber:      v.SerialNumber,
		})
	}

	// create price revalution details
	err = h.service.CreatePriceRevalutionDetail(ctx, tx, products)
	if err != nil {
		_ = tx.Rollback()
		handleServiceResponse(c, InternalError, domain.InternalServerError)
		return
	}

	// commit transaction
	if err = tx.Commit().Error; err != nil {
		h.log.Errorf("could not commit product repricing transaction: %v", err)
		handleServiceResponse(c, InternalError, domain.InternalServerError)
		return
	}

	handleResponse(c, OK, "UPDATED")
}

// Update retail price by 1C
// @Summary Update retail price by 1C
// @Description Update retail price by 1C
// @Tags 	1C Api
// @Security     BearerAuth
// @Accept 	json
// @Produce json
// @Param 	product body domain.OnecUpdateQuantityRequest true "product"
// @Success 200 {object} v1.Response
// @Failure 400 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /product1c/quantity [POST]
func (h *ProductOnecHandler) UpdateQuantity(c *gin.Context) {
	var body domain.OnecUpdateQuantityRequest
	// bind request body
	if err := c.ShouldBindJSON(&body); err != nil {
		handleServiceResponse(c, BadRequest, domain.InvalidRequestBodyError)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), constants.DefaultContextTimeout)
	defer cancel()
	// update quantity service
	err := h.service.UpdateProductQuantity(ctx, &body)
	if err != nil {
		handleServiceResponse(c, InternalError, err)
		return
	}
	handleResponse(c, OK, "UPDATED")
}

// MultiProductRepricing godoc
// Update retail price by 1C for multiple aptekas
// @Summary Update retail price by 1C (multi-apteka)
// @Description Update retail price by 1C for multiple aptekas
// @Tags 	1C Api
// @Security     BearerAuth
// @Accept 	json
// @Produce json
// @Param 	request body domain.OnecMultiRepricingRequest true "repricing request"
// @Success 200 {object} v1.Response
// @Failure 400 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /product1c/multi-repricing [POST]
func (h *ProductOnecHandler) MultiProductRepricing(c *gin.Context) {
	var body domain.OnecMultiRepricingRequest
	// bind request body
	if err := c.ShouldBindJSON(&body); err != nil {
		handleServiceResponse(c, BadRequest, domain.InvalidRequestBodyError)
		return
	}

	if len(body.Aptekas) < 1 {
		handleResponse(c, BadRequest, "received.empty.aptekas")
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), constants.DefaultContextTimeout)
	defer cancel()

	// start transaction (bitta hujjat bo‘yicha umumiy transaction)
	tx := h.db.Begin()
	defer func() {
		if r := recover(); r != nil {
			tx.Rollback()
		}
	}()

	for _, aptekaReq := range body.Aptekas {
		// get store info
		var store domain.Store
		if err := tx.WithContext(ctx).First(&store, "store_code = ?", aptekaReq.Apteka.StoreCode).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				_ = tx.Rollback()
				handleServiceResponse(c, NotFound, domain.NotFoundError)
				return
			}
			_ = tx.Rollback()
			h.log.Errorf("could not get store info: %v", err)
			handleResponse(c, InternalError, domain.InternalServerError)
			return
		}

		if len(aptekaReq.Товары) < 1 {
			continue // skip empty products
		}

		// check if price revalution already exists
		var res *domain.PriceRevalution
		err := tx.WithContext(ctx).First(&res, "name = ? AND store_id = ?", body.Dok.DocumentNumber, store.Id).Error
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				// create new price revalution for this store
				res, err = h.service.CreateRepricingByOnec(ctx, tx, &domain.RepricingRequest{
					Name:      body.Dok.DocumentNumber,
					StoreId:   store.Id,
					CreatedBy: nil,
					Type:      "retail_price",
					Status:    constants.GeneralStatusCompleted,
				})
				if err != nil {
					_ = tx.Rollback()
					h.log.Errorf("could not create price_revalution: %v", err)
					handleServiceResponse(c, InternalError, domain.InternalServerError)
					return
				}
			}
		}

		// collect details
		var products []domain.PriceRevalutionDetailRequest
		for _, v := range aptekaReq.Товары {
			// get product_id by material_code
			var productId string
			productId, err = h.service.GetProductIdByCode(ctx, int64(v.MaterialCode))
			if err != nil {
				_ = tx.Rollback()
				h.log.Errorf("could not get product_id: %v", err)
				handleServiceResponse(c, nil, domain.NotFoundError)
				return
			}

			// update retail price
			if err = h.service.UpdateRetailPrice(ctx, tx, v.Id, v.NewRetailPrice); err != nil {
				_ = tx.Rollback()
				h.log.Errorf("could not update retail_price: %v", err)
				handleServiceResponse(c, InternalError, domain.InternalServerError)
				return
			}

			products = append(products, domain.PriceRevalutionDetailRequest{
				PriceRevalutionId: res.Id,
				ProductId:         productId,
				StoreProductId:    v.Id,
				OldRetailPrice:    v.RetailPrice,
				NewRetailPrice:    v.NewRetailPrice,
				OldSupplyPrice:    v.SupplyPrice,
				OldExpireDate:     v.ExpireDate,
				SerialNumber:      v.SerialNumber,
			})
		}

		// create details
		if err = h.service.CreatePriceRevalutionDetail(ctx, tx, products); err != nil {
			_ = tx.Rollback()
			handleServiceResponse(c, InternalError, err)
			return
		}
	}

	// commit transaction
	if err := tx.Commit().Error; err != nil {
		h.log.Errorf("could not commit multi repricing transaction: %v", err)
		handleServiceResponse(c, InternalError, domain.InternalServerError)
		return
	}

	handleResponse(c, OK, "CREATED")
}

// GetToken godoc
// @Summary Save Asil Belgi Token
// @Description Save new Asil Belgi token (provided by 1C), deactivate old tokens
// @Tags 	1C Api
// @Security     BearerAuth
// @Accept 	json
// @Produce json
// @Param 	token body domain.AsilBelgiTokenRequest true "token"
// @Success 200 {object} v1.Response
// @Failure 400 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /product1c/token-asil-belgi [POST]
func (h *ProductOnecHandler) GetToken(c *gin.Context) {
	var (
		body domain.AsilBelgiTokenRequest
		err  error
	)

	// bind request body
	err = c.ShouldBindJSON(&body)
	if err != nil {
		h.log.Warn("ERROR on binding request body: %v", err)
		handleResponse(c, BadRequest, "invalid.request.body")
		return
	}

	// start transaction
	tx := h.db.Begin()
	defer func() {
		if r := recover(); r != nil {
			_ = tx.Rollback()
		}
	}()

	// save new token (service call)
	err = h.service.SaveAsilBelgiToken(tx, &body)
	if err != nil {
		_ = tx.Rollback()
		h.log.Warn("ERROR on saving Asil Belgi token: %v", err)
		handleResponse(c, InternalError, "failed.to.save.token")
		return
	}

	// commit
	if err = tx.Commit().Error; err != nil {
		handleResponse(c, InternalError, "not.committed.transaction")
		return
	}

	handleResponse(c, OK, "UPDATED")
}

// SaveXtraceToken godoc
// @Summary Save xTrace API key
// @Description Save new xTrace (Asl Belgisi) API key provided by 1C. The latest key is used. Without store_code the key is shared by all stores; with store_code it is used only for that store (owner_tin: that key owner's TIN)
// @Tags 	1C Api
// @Security     BearerAuth
// @Accept 	json
// @Produce json
// @Param 	token body domain.XtraceTokenRequest true "api key"
// @Success 200 {object} v1.Response
// @Failure 400 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /product1c/token-xtrace [POST]
func (h *ProductOnecHandler) SaveXtraceToken(c *gin.Context) {
	var body domain.XtraceTokenRequest
	if err := c.ShouldBindJSON(&body); err != nil {
		handleServiceResponse(c, nil, domain.InvalidRequestBodyError)
		return
	}

	if err := h.service.SaveXtraceToken(c.Request.Context(), &body); err != nil {
		handleServiceResponse(c, nil, err)
		return
	}

	handleResponse(c, OK, "UPDATED")
}

// @Summary Generate 1C token
// @Description Generate 1C token
// @Tags 1C token
// @Accept json
// @Produce json
// @Param 	request body domain.GenerateOnecTokenRequest true "Generate 1C token"
// @Success 200 {object} v1.Response
// @Failure 400 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /generate-token [post]
func (h *ProductOnecHandler) GenerateOnecToken(c *gin.Context) {
	var req domain.GenerateOnecTokenRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		handleServiceResponse(c, BadRequest, domain.InvalidRequestBodyError)
		return
	}

	token, err := etc.Encrypt(req.Password, h.cfg.HashKey)
	if err != nil {
		h.log.Errorf("could not encrypt password: %v", err)
		handleServiceResponse(c, InternalError, domain.InternalServerError)
		return
	}
	handleResponse(c, OK, token)
}

// CreatePriceChanged godoc
// @Summary Create product price changing
// @Description Save product price changing data from 1C
// @Tags        1C Api
// @Security    BearerAuth
// @Accept      json
// @Produce     json
// @Param       request body domain.ProductChangePriceRequest true "product price changed"
// @Success     200 {object} v1.Response
// @Failure     400 {object} v1.Response
// @Failure     500 {object} v1.Response
// @Router      /product1c/max-price-changing [POST]
func (h *ProductOnecHandler) CreateMaxPriceChanging(c *gin.Context) {

	var body domain.ProductChangePriceRequest
	if err := c.ShouldBindJSON(&body); err != nil {
		h.log.Errorf("could not bind price changed request: %v", err)
		handleServiceResponse(c, BadRequest, domain.InvalidRequestBodyError)
		return
	}

	ctx, cancel := context.WithTimeout(
		context.Background(),
		constants.DefaultContextTimeout,
	)
	defer cancel()

	result, err := h.service.CreateProductMaxPriceChanged(ctx, &body)
	if err != nil {
		if notAddErr, ok := err.(*domain.NotAdditionError); ok {
			handleResponse(c, NotFound, notAddErr.Data)
			return
		}
		handleServiceResponse(c, nil, err)
		return
	}

	handleResponse(c, OK, result)
}

// CreateOrUpdateBarcodes godoc
// @Summary Upsert product barcodes and material codes
// @Description Save product barcode and material code data from 1C
// @Tags        1C Api
// @Security    BearerAuth
// @Accept      json
// @Produce     json
// @Param       request body domain.CreateOrUpdateBarcodesRequest true "upsert barcode"
// @Success     200 {object} v1.Response
// @Failure     400 {object} v1.Response
// @Failure     500 {object} v1.Response
// @Router      /product1c/barcode/upsert [POST]
func (h *ProductOnecHandler) CreateOrUpdateBarcodes(c *gin.Context) {
	var body domain.CreateOrUpdateBarcodesRequest
	if err := c.ShouldBindJSON(&body); err != nil {
		h.log.Errorf("could not bind barcode upsert request: %v", err)
		handleServiceResponse(c, BadRequest, domain.InvalidRequestBodyError)
		return
	}

	user := h.service.GetSignedUser(c)
	if user.UserId == "" {
		handleServiceResponse(c, nil, domain.UnauthorizedError)
		return
	}
	body.CreatedBy = user.UserId

	ctx, cancel := context.WithTimeout(
		context.Background(),
		constants.DefaultContextTimeout,
	)
	defer cancel()

	err := h.service.CreateOrUpdateBarcodes(ctx, &body)
	if err != nil {
		handleServiceResponse(c, nil, err)
		return
	}

	handleResponse(c, OK, "SUCCESS")
}

// RepriceForUzumTezkor godoc
// @Summary		Insert uzumtezkor products prices from 1C
// @Description	Save uzumtezkor products price insert data from 1C
// @Tags		1C Api
// @Security	BearerAuth
// @Accept		json
// @Produce		json
// @Param		body body domain.UzumTezkorProductRepriceFromOnecRequest true "1C price items"
// @Success		200 {object} v1.Response
// @Router		/product1c/uzumtezkor/repricing-products [post]
func (h *ProductOnecHandler) InsertFromOnec(c *gin.Context) {

	var req domain.UzumTezkorProductRepriceFromOnecRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		handleResponse(c, BadRequest, err.Error())
		return
	}
	if len(req.Items) == 0 {
		handleResponse(c, BadRequest, "items is empty")
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), constants.DefaultContextTimeout)
	defer cancel()

	if err := h.service.InsertOnlinePricesFromOnec(ctx, &req, ""); err != nil {
		handleServiceResponse(c, nil, err)
		return
	}

	handleResponse(c, OK, "CREATED")
}

// CreateAndSendTransfer godoc
// @Summary Create and send transfer in one step (1C integration)
// @Description Creates transfer, sets expected_count per product (capped at available stock), deducts from source store — all in one transaction. Response contains unfulfilled products with material_code and remaining count.
// @Tags        1C Api
// @Security    BearerAuth
// @Accept      json
// @Produce     json
// @Param body body domain.OnecTransferRequest true "1C transfer request"
// @Success 200 {object} v1.Response{data=domain.OnecTransferResponse}
// @Failure 400 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /product1c/transfer/create-and-send [POST]
func (h *ProductOnecHandler) CreateAndSendForOnec(c *gin.Context) {
	var request domain.OnecTransferRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		handleServiceResponse(c, BadRequest, domain.InvalidRequestBodyError)
		return
	}

	ctx, cancel := context.WithTimeout(c.Request.Context(), constants.DefaultContextTimeout)
	defer cancel()

	lock, _ := h.ordersToMutexes.LoadOrStore(fmt.Sprintf("%d-%d", request.FromStoreCode, request.ToStoreCode), &sync.Mutex{})
	mu := lock.(*sync.Mutex)
	mu.Lock()
	defer mu.Unlock()

	res, err := h.service.CreateTransferForOnec(ctx, &request, "")
	if err != nil {
		if notAddErr, ok := err.(*domain.NotAdditionError); ok {
			handleResponse(c, mapErrorCodeToStatus(notAddErr.Code), notAddErr.Data)
			return
		}
		handleServiceResponse(c, nil, err)
		return
	}

	handleResponse(c, OK, res)
}

// CreateAndSendReturnForOnec godoc
// @Summary Create and send return in one step (1C integration)
// @Description Creates return, sets expected_count per product (capped at available stock), deducts from store — all in one transaction. Response contains unfulfilled products with material_code and remaining count.
// @Tags        1C Api
// @Security    BearerAuth
// @Accept      json
// @Produce     json
// @Param body body domain.OnecReturnRequest true "1C return request"
// @Success 200 {object} v1.Response{data=domain.OnecReturnResponse}
// @Failure 400 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /product1c/return/create-and-send [POST]
func (h *ProductOnecHandler) CreateAndSendReturnForOnec(c *gin.Context) {
	var request domain.OnecReturnRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		handleServiceResponse(c, BadRequest, domain.InvalidRequestBodyError)
		return
	}

	ctx, cancel := context.WithTimeout(c.Request.Context(), constants.DefaultContextTimeout)
	defer cancel()

	res, err := h.service.CreateAndSendReturnForOnec(ctx, &request, "")
	if err != nil {
		handleServiceResponse(c, nil, err)
		return
	}

	handleResponse(c, OK, res)
}

// StoreReportStats godoc
// @Summary Get store report stats by 1C
// @Description Get store report stats (sales, payment types, returns) with 1C token
// @Tags        1C Api
// @Security    BearerAuth
// @Accept      json
// @Produce     json
// @Param   limit       query int    false "Limit"
// @Param   offset      query int    false "Offset"
// @Param   start_date  query string false "Start Date Format(2025-03)"
// @Param   end_date    query string false "End Date Format(2025-04)"
// @Param   search      query string false "Search"
// @Param   store_id    query string false "Store ID"
// @Param   store_code  query string false "Store CODE"
// @Param   employee_id query string false "Employee ID"
// @Param   body body domain.DashboardBody false "ids"
// @Success 200 {object} v1.Response
// @Failure 400 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /product1c/report/store-stats [POST]
func (h *ProductOnecHandler) StoreReportStats(c *gin.Context) {
	var params domain.ReportQueryParam
	if err := c.ShouldBindQuery(&params); err != nil {
		handleServiceResponse(c, BadRequest, domain.InvalidQueryError)
		return
	}

	var body domain.DashboardBody
	// bind store and company ids
	if c.Request.Body != nil {
		_ = c.ShouldBindJSON(&body)
	}

	params.StoreIds = body.StoreIds
	params.CompanyIds = body.CompanyIds

	params.Limit, params.Offset = defaultLimitOffset(params.Limit, params.Offset)

	ctx, cancel := context.WithTimeout(context.Background(), constants.ContextTimeoutForReports)
	defer cancel()

	if storeCode := c.Query("store_code"); storeCode != "" {
		store, err := h.service.GetStoreByField("store_code", storeCode)
		if err != nil {
			handleServiceResponse(c, nil, err)
			return
		}
		if store.Id == "" {
			handleServiceResponse(c, nil, domain.NotFoundError)
			return
		}
		params.StoreId = store.Id
		params.StoreIds = nil
	}

	res, err := h.service.ReportByStoreStats(ctx, &params)
	if err != nil {
		handleServiceResponse(c, nil, err)
		return
	}

	handleResponse(c, OK, res)
}

// GetSales godoc
// @Summary Get sale list by 1C
// @Description Get sale list with 1C token. Employee role restrictions are not applied.
// @Description If store_code is provided, it is converted to store_id. start_date and end_date must be in RFC3339 format: 2026-09-01T00:00:00+05:00
// @Tags        1C Api
// @Security    BearerAuth
// @Accept      json
// @Produce     json
// @Param   limit             query int      false "Limit"
// @Param   offset            query int      false "Offset"
// @Param   store_code        query string   false "Store CODE"
// @Param   store_id          query string   false "Store ID"
// @Param   store_ids         query []string false "Store IDs" collectionFormat(multi)
// @Param   vendor_id         query string   false "Vendor ID"
// @Param   customer_id       query string   false "Customer ID"
// @Param   cashbox_id        query string   false "Cashbox ID"
// @Param   payment_type_id   query string   false "Payment type ID"
// @Param   search            query string   false "Search"
// @Param   start_date        query string   false "Start date, RFC3339"
// @Param   end_date          query string   false "End date, RFC3339"
// @Param   total_amount_from query int      false "Total amount from"
// @Param   total_amount_to   query int      false "Total amount to"
// @Param   sale_type         query string   false "Sale type"
// @Param   is_corporate      query bool     false "Is corporate"
// @Param   cash              query bool     false "Cash"
// @Param   humo              query bool     false "Humo"
// @Param   uzcard            query bool     false "Uzcard"
// @Param   click             query bool     false "Click"
// @Param   payme             query bool     false "Payme"
// @Param   alif              query bool     false "Alif"
// @Param   uzum              query bool     false "Uzum"
// @Param   uzum_tez_kor      query bool     false "Uzum tez kor"
// @Param   noor              query bool     false "Noor"
// @Param   unified_qr        query bool     false "Unified QR"
// @Success 200 {object} v1.Response
// @Failure 400 {object} v1.Response
// @Failure 404 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /product1c/sale/list [GET]
func (h *ProductOnecHandler) GetSales(c *gin.Context) {
	var params domain.SaleQueryParams
	if err := c.ShouldBindQuery(&params); err != nil {
		h.log.Errorf("bind query error: %v", err)
		handleServiceResponse(c, nil, domain.InvalidQueryError)
		return
	}

	params.Limit, params.Offset = defaultLimitOffset(params.Limit, params.Offset)

	ctx, cancel := context.WithTimeout(context.Background(), constants.ContextTimeoutForReports)
	defer cancel()

	if storeCode := c.Query("store_code"); storeCode != "" {
		store, err := h.service.GetStoreByField("store_code", storeCode)
		if err != nil {
			handleServiceResponse(c, nil, err)
			return
		}
		if store.Id == "" {
			handleServiceResponse(c, nil, domain.NotFoundError)
			return
		}
		params.StoreId = store.Id
		params.StoreIds = nil
	}

	res, totalCount, err := h.service.GetSales(ctx, &params, &domain.EmployeeClaims{})
	if err != nil {
		handleServiceResponse(c, nil, err)
		return
	}

	handleResponse(c, OK, utils.ListResponse(res, totalCount, params.Limit, params.Offset))
}

// ImportReservedProducts godoc
// @Summary Import reserved products from 1C
// @Description 1C har kuni ~05:00 da rezerv mahsulotlarning TO'LIQ ro'yxatini yuboradi.
// @Description Kelgan mahsulotlar is_active = true (yo'q bo'lsa qo'shiladi, bori yangilanadi),
// @Description bugungi ro'yxatda bo'lmagan eski mahsulotlar is_active = false bo'ladi, yozuvlar o'chirilmaydi.
// @Description index — 1C tartibi, sort_index ustuniga yoziladi; ketma-ket bo'lishi shart emas.
// @Description material_code — yagona identifikator; requestda takrorlansa birinchisi olinadi.
// @Description Importdan keyin fonda barcha do'konlar bo'yicha 15 kunlik savdo dinamikasi
// @Description (sold_quantity_15d, sold_quantity_prev_15d, sold_change_percent) qayta hisoblanadi —
// @Description ro'yxat API'si uni tayyor o'qishi uchun.
// @Tags 	1C Api
// @Security     BearerAuth
// @Accept 	json
// @Produce json
// @Param 	body body domain.ReservedProductImportRequest true "1C ning kunlik to'liq ro'yxati"
// @Success 200 {object} v1.Response{data=domain.ReservedProductImportResult}
// @Failure 400 {object} v1.Response
// @Failure 401 {object} v1.Response
// @Failure 409 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /product1c/reserved-products/import [POST]
func (h *ProductOnecHandler) ImportReservedProducts(c *gin.Context) {
	var body domain.ReservedProductImportRequest
	// bind request body
	if err := c.ShouldBindJSON(&body); err != nil {
		h.log.Errorf("could not bind reserved products import request: %v", err)
		handleServiceResponse(c, BadRequest, domain.InvalidRequestBodyError)
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), constants.ContextTimeoutForReports)
	defer cancel()

	res, err := h.service.ImportReservedProducts(ctx, &body)
	if err != nil {
		handleServiceResponse(c, nil, err)
		return
	}

	handleResponse(c, OK, res)
}

// GetAndCompleteReserve godoc
// @Summary Get and complete store reserve document (1C)
// @Description store_code bo'yicha do'konning menejer tekshirgan ('checked') eng eski rezerv hujjatini
// @Description qatorlari (details) bilan qaytaradi va o'sha zahoti 'done' deb belgilaydi.
// @Description Hujjat bir marta beriladi: keyingi so'rovda u qaytmaydi.
// @Description Bir nechta checked hujjat bo'lsa har so'rovda bittadan, eskisidan boshlab beriladi.
// @Description Tayyor hujjat bo'lmasa 404 qaytadi (xato emas, "hozircha yuboradigan narsa yo'q").
// @Tags 	1C Api
// @Security     BearerAuth
// @Accept 	json
// @Produce json
// @Param 	store_code query int true "Store CODE"
// @Success 200 {object} v1.Response{data=domain.Reserve}
// @Failure 400 {object} v1.Response
// @Failure 401 {object} v1.Response
// @Failure 404 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /product1c/reserve/get-complete [POST]
func (h *ProductOnecHandler) GetCompleteReserve(c *gin.Context) {
	storeCode, err := strconv.Atoi(c.Query("store_code"))
	if err != nil || storeCode <= 0 {
		handleServiceResponse(c, BadRequest, domain.InvalidQueryError)
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), constants.DefaultContextTimeout)
	defer cancel()

	res, err := h.service.TakeStoreReserveForOnec(ctx, storeCode)
	if err != nil {
		handleServiceResponse(c, nil, err)
		return
	}

	handleResponse(c, OK, res)
}
