package v1

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"math"
	"math/big"
	gen "math/rand"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/pharma-crm-backend/domain"
	"github.com/pharma-crm-backend/domain/constants"
	"github.com/pharma-crm-backend/pkg/helper"
	"github.com/pharma-crm-backend/pkg/utils"
	"github.com/xuri/excelize/v2"

	"gorm.io/gorm"
)

type ProductHandler struct {
	*Handler
}

func (h *Handler) NewProductHandler(r *gin.RouterGroup) {
	product := &ProductHandler{h}
	product.ProductRoutes(r)
}

func (h *ProductHandler) ProductRoutes(r *gin.RouterGroup) {
	product := r.Group("/product")
	{
		product.POST("", h.Create)
		product.GET("/:id", h.Get)
		product.GET("/list", h.List)
		product.GET("/product-list", h.ProductList)
		product.GET("/export-excel", h.ExportProductExcel)
		product.PUT("/:id", h.Update)
		product.POST("/excel-upload", h.UploadProduct)
		product.POST("/photos/attach-from-uploads", h.AttachProductPhotosFromUploads)
		product.GET("/producer", h.GetProducerList)
		product.GET("/similar/:id", h.SimilarProducts)
		product.GET("/store/:id", h.GetProductsForSearch)
		product.GET("/store/:id/mnn", h.GetStoreProductsByMnnCode)
		product.GET("/import/:id", h.GetProductImports)
		product.DELETE("/hard-delete", h.HardDelete)
		product.DELETE("/soft-delete", h.SoftDelete)
		product.GET("/store-product/:id", h.ListStoreProductProductId)
		product.POST("/store/barcode", h.AddStoreProductByBarcode)
		product.POST("/generate-barcode", h.GenerateBarcode)
		product.GET("/total-status-count", h.TotalStatusCount)
		product.PUT("/update-barcode/:id", h.UpdateProductUnitValues)
		product.POST("/attach-barcode", h.AttachBarcode)
		product.PATCH("/is-marking", h.UpdateIsMarking)
		product.GET("/:id/product-movement", h.ProductMovements)
		product.GET("/:id/product-movement/export-excel", h.ExportProductMovementsExcel)
		product.GET("/export-arzon", h.ArzonProductExport)
		product.GET("/list-arzon", h.ArzonProductList)
		product.GET("/list-by-import", h.GetProductsByImport)
		product.GET("/export-by-import", h.GetProductsByImportExport)
		product.PUT("/update-mxik-import/:id", h.UpdateProductIkpuForStoreProduct)
		product.PATCH("/store-is-marking", h.UpdateStoreProductIsMarking)
		product.POST("/min-max", h.CreateMinMaxProduct)
		product.PUT("/min-max/:id", h.UpdateMinMaxProduct)
		product.GET("/min-max/:id", h.GetMinMaxProductById)
		product.GET("/list-min-max", h.GetMinMaxProducts)
		product.GET("/export-min-max", h.ExportMinMaxProducts)
		product.POST("/exclude", h.CreateExcludedProduct)
		product.DELETE("/exclude/:id", h.DeleteExcludedProduct)
		product.GET("/excluded-list", h.ListExcludedProducts)
		product.GET("/excluded-export", h.ExportExcludedProductsExcel)
		product.PUT("/update-packaging", h.UpdatePackaging)
		product.PUT("/update-packaging-v2", h.UpdatePackagingV2)
		product.PUT("/revert-packaging", h.UpdatePackagingV3)
		product.PUT("/fix-packaging-quantity", h.FixPackagingQuantity)
		product.POST("/list-store-products", h.ListStoreProducts)
		product.POST("/photo-alert", h.CreateProductPhotoAlert)
		product.POST("/photo-alert/list", h.ListProductPhotoAlert)
		product.DELETE("/photo-alert/:id", h.DeleteProductPhotoAlert)
		product.GET("/:id/dashboard", h.SingleProductDashboard)
		product.GET("/all-dashboard", h.AllProductsDashboard)
		product.GET("/all-dashboard-export", h.ExportAllProductsDashboard)
		product.GET("/movement-units", h.GetMovementUnits)
		product.GET("/movement-units-export", h.ExportMovementUnits)
		product.GET("/movement-units-by-date", h.GetMovementUnitsByDate)
		product.GET("/movement-units-by-date-export", h.ExportMovementUnitsByDate)
		product.GET("/movement-units-by-product-export", h.ExportMovementUnitsByProductId)
		product.GET("/movement-units-before-first-inventory", h.GetMovementUnitsBeforeFirstInventory)
		product.GET("/movement-units-before-first-inventory-export", h.ExportMovementUnitsBeforeFirstInventory)
		product.GET("/movement-units-after-last-inventory", h.GetMovementUnitsAfterLastInventory)
		product.GET("/movement-units-after-last-inventory-export", h.ExportMovementUnitsAfterLastInventory)
		product.GET("/inventory-movements", h.GetInventoryMovements)
		product.GET("/inventory-movements/history", h.GetInventoryMovementHistory)
		product.GET("/inventory-movements-export", h.ExportInventoryMovements)
		product.PUT("/update-ostatok/:store_product_id", h.UpdateOstatok)
		product.POST("/barcode/upsert", h.CreateOrUpdateBarcodes)
		product.GET("/:id/barcodes", h.GetProductBarcodes)
		product.PUT("/:id/barcodes", h.UpdateProductBarcode)
		product.POST("/:id/barcodes", h.CreateProductBarcode)
		product.DELETE("/:id/barcodes", h.DeleteProductBarcode)
		product.GET("/export-product-barcodes", h.ExportProductBarcodes)
		product.GET("/export-products-by-import", h.ExportProductsByImport)
		product.GET("/store-product-import-detail", h.ListStoreProductsWithImportDetail)
		product.PATCH("/store-product/:id/unit-quantity", h.UpdateStoreProductUnitQuantity)
		product.GET("/public-list", h.PublicList)
		product.GET("/reserved-products/list", h.ListReservedProducts)
		product.GET("/expire-stock", h.GetProductExpireStock)
		product.GET("/marking-info", h.GetMarkingInfo)
		product.GET("/xtrace-info", h.GetXtraceInfo)
	}
}

// Create godoc
// @Summary Create a new product
// @Description Create a new product from the request body
// @Tags products
// @Security     BearerAuth
// @Accept json
// @Produce json
// @Param product body domain.ProductRequest true "Product information"
// @Success 201 {object} v1.Response
// @Failure 400 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /product [post]
func (h *ProductHandler) Create(c *gin.Context) {
	var body domain.ProductRequest

	// bind request body
	if err := c.ShouldBindJSON(&body); err != nil {
		h.log.Error(err)
		handleResponse(c, BadRequest, err.Error())
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), constants.DefaultContextTimeout)
	defer cancel()

	res, err := h.service.CreateProduct(ctx, &body)
	if err != nil {
		handleServiceResponse(c, nil, err)
		return
	}

	handleResponse(c, CREATED, res)
}

// Get godoc
// @Summary Get a product
// @Description Get a product from the request body
// @Tags products
// @Security     BearerAuth
// @Accept json
// @Produce json
// @Param id path string true "product ID"
// @Param store_id query string true "Store ID"
// @Success 200 {object} v1.Response
// @Failure 400 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /product/{id} [get]
func (h *ProductHandler) Get(c *gin.Context) {
	var (
		id      = c.Param("id")
		storeId = c.Query("store_id")
	)

	ctx, cancel := context.WithTimeout(context.Background(), constants.DefaultContextTimeout)
	defer cancel()

	res, err := h.service.GetProductById(ctx, id, storeId)
	if err != nil {
		handleServiceResponse(c, nil, err)
		return
	}

	handleResponse(c, OK, res)
}

// Get godoc
// @Summary Get a product
// @Description Get a product from the request body
// @Tags products
// @Security     BearerAuth
// @Accept json
// @Produce json
// @Param limit query int false "Limit"
// @Param offset query int false "Offset"
// @Param search query string false "Search"
// @Param status query string false "Status (active || inactive || low-stock || zero-stock || expired || imminent)"
// @Param store_id query string false "store_id"
// @Param company_id query string false "company_id"
// @Param category_id query string false "Category ID"
// @Param producer_id query string false "Producer ID"
// @Param no_barcode query bool false "No Barcode"
// @Param is_return query bool false "Filter by is_return (true=only returns, false=only non-returns, omit=all)"
// @Param order query string false "Order by (+name || -name || +expire_date || -expire_date)"
// @Param start_date query string false "Filter by store_product arrival date from (e.g. 2026-01-01T00:00:00+05:00)"
// @Param end_date query string false "Filter by store_product arrival date to (e.g. 2026-12-31T23:59:59+05:00)"
// @Success 200 {object} v1.Response
// @Failure 400 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /product/list [get]
func (h *ProductHandler) List(c *gin.Context) {
	user := h.service.GetSignedUser(c)
	if user.UserId == "" {
		handleServiceResponse(c, nil, domain.UnauthorizedError)
		return
	}

	var params domain.ProductQueryParam
	// bind request params
	if err := c.ShouldBindQuery(&params); err != nil {
		handleServiceResponse(c, nil, domain.InvalidQueryError)
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), constants.DefaultContextTimeout)
	defer cancel()

	// switch {
	// 	case user.Role == constants.RoleFranchise:
	// 		// franchise -> barcha store’lari
	// 		storeIds, err := h.service.GetStoreIdsByCompanyId(ctx, user.CompanyId)
	// 		if err != nil {
	// 			handleServiceResponse(c, nil, err)
	// 			return
	// 		}
	// 		params.StoreIds = storeIds
	// 		params.CompanyId = user.CompanyId

	// 	case !helper.IsAdmin(user):
	// 		// oddiy employee
	// 		if user.StoreId != "" {
	// 			params.StoreId = user.StoreId
	// 		}
	// 		params.CompanyId = user.CompanyId

	// 	// admin -> filter yo’q (hammasi)
	// }

	if !helper.IsAdmin(user) {
		if user.StoreId != "" {
			params.StoreId = user.StoreId
		}
		params.CompanyId = user.CompanyId
	}

	// Pagination parameters
	params.Limit, params.Offset = defaultLimitOffset(params.Limit, params.Offset)

	// get products list
	products, totalCount, err := h.service.GetProducts(ctx, &params)
	if err != nil {
		handleServiceResponse(c, InternalError, err)
		return
	}

	// Prepare the response
	result := utils.ListResponse(products, totalCount, params.Limit, params.Offset)

	handleResponse(c, OK, result)
}

// Get godoc
// @Summary Get a product
// @Description Get a product from the request body
// @Tags products
// @Security     BearerAuth
// @Accept json
// @Produce json
// @Param limit query int false "Limit"
// @Param offset query int false "Offset"
// @Param search query string false "Search"
// @Param status query string false "Status (active || inactive || low-stock || zero-stock || expired || imminent)"
// @Param store_id query string false "store_id"
// @Param company_id query string false "company_id"
// @Param producer_id query string false "Producer ID"
// @Param no_barcode query bool false "No Barcode"
// @Param start_date query string false "Filter by store_product arrival date from (e.g. 2026-01-01T00:00:00+05:00)"
// @Param end_date query string false "Filter by store_product arrival date to (e.g. 2026-12-31T23:59:59+05:00)"
// @Param order query string false "Order by (+name || -name || +expire_date || -expire_date)"
// @Success 200 {object} v1.Response
// @Failure 400 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /product/export-excel [get]
func (h *ProductHandler) ExportProductExcel(c *gin.Context) {
	user := h.service.GetSignedUser(c)
	if user.UserId == "" {
		handleServiceResponse(c, nil, domain.UnauthorizedError)
		return
	}

	var params domain.ProductQueryParam
	// bind query param
	if err := c.ShouldBindQuery(&params); err != nil {
		handleServiceResponse(c, BadRequest, domain.InvalidQueryError)
		return
	}

	if !helper.IsAdmin(user) {
		if user.StoreId != "" {
			params.StoreId = user.StoreId
		}
		params.CompanyId = user.CompanyId
	}

	// Pagination parameters
	params.Limit, params.Offset = defaultLimitOffset(params.Limit, params.Offset)

	ctx, cancel := context.WithTimeout(context.Background(), constants.DefaultContextTimeout)
	defer cancel()

	// Create excel file
	f := excelize.NewFile()

	if params.StoreId != "" {
		// get products list
		res, _, err := h.service.GetProducts(ctx, &params)
		if err != nil {
			handleServiceResponse(c, nil, err)
			return
		}

		f, err = h.productListExportByStoreId(f, res)
		if err != nil {
			handleServiceResponse(c, nil, domain.InternalServerError)
			return
		}
	} else {
		res, err := h.service.GetProductsByStores(ctx, &params)
		if err != nil {
			handleServiceResponse(c, nil, err)
			return
		}

		f, err = h.productListExport(f, res)
		if err != nil {
			handleServiceResponse(c, nil, domain.InternalServerError)
			return
		}
	}
	saveExcelToUploads(c, f, *h.log, "products")
}

// Get godoc
// @Summary Get total count of products by status
// @Description Get total count of products by status
// @Tags products
// @Security     BearerAuth
// @Produce json
// @Param limit query int false "Limit"
// @Param offset query int false "Offset"
// @Param search query string false "Search"
// @Param status query string false "Status (active || inactive || low-stock || zero-stock || expired || imminent)"
// @Param store_id query string false "store_id"
// @Param company_id query string false "company_id"
// @Param producer_id query string false "Producer ID"
// @Param no_barcode query bool false "No Barcode"
// @Success 200 {object} v1.Response
// @Failure 400 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /product/total-status-count [get]
func (h *ProductHandler) TotalStatusCount(c *gin.Context) {
	// get user_id from the context
	user := h.service.GetSignedUser(c)
	if user.UserId == "" {
		handleServiceResponse(c, UNAUTHORIZED, domain.UnauthorizedError)
		return
	}

	var params domain.ProductQueryParam
	// bind query param
	if err := c.ShouldBindQuery(&params); err != nil {
		handleServiceResponse(c, nil, domain.InvalidQueryError)
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), constants.DefaultContextTimeout)
	defer cancel()

	if !helper.IsAdmin(user) {
		if user.StoreId != "" {
			params.StoreId = user.StoreId
		}
		params.CompanyId = user.CompanyId
	}

	res, err := h.service.GetProductStats(ctx, &params)
	if err != nil {
		handleServiceResponse(c, InternalError, err)
		return
	}

	handleResponse(c, OK, res)
}

// Get godoc
// @Summary Get a product
// @Description Get a product from the request body
// @Tags products
// @Security     BearerAuth
// @Accept json
// @Produce json
// @Param 	limit query int false "Limit"
// @Param 	offset query int false "Offset"
// @Param   search query string false "Search"
// @Success 200 {object} v1.Response
// @Failure 400 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /product/product-list [get]
func (h *ProductHandler) ProductList(c *gin.Context) {
	var products []struct {
		Id   string `gorm:"id" json:"id"`
		Name string `gorm:"name" json:"name"`
	}
	search := c.Query("search")
	// get pagination parameters
	limit, offset, err := getPaginationParams(c)
	if err != nil {
		handleResponse(c, BadRequest, err.Error())
		return
	}
	// get products list
	query := h.db.Model(&domain.Product{})
	// add search fileter
	if search != "" {
		search = fmt.Sprintf("%%%s%%", search)
		query = query.Where("name ILIKE ? OR barcode LIKE ?", search, search)
	}
	var totalCount int64
	// complete query
	err = query.Select("id", "CASE WHEN material_code IS NOT NULL AND material_code != 0 THEN name || '(' || material_code::text || ')' ELSE name END AS name").
		Count(&totalCount).Limit(limit).Offset(offset).Find(&products).Error
	if err != nil {
		handleResponse(c, InternalError, err.Error())
		return
	}
	// Prepare the response
	data := utils.ListResponse(products, totalCount, limit, offset)
	handleResponse(c, OK, data)
}

// Get godoc
// @Summary 	Update a product
// @Description Update a product from the request body
// @Tags 	products
// @Security     BearerAuth
// @Accept 	json
// @Produce json
// @Param   id path string true "Product ID"
// @Param   input body domain.ProductUpdateRequest true "Product information"
// @Success 200 {object} v1.Response
// @Failure 400 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /product/{id} [put]
func (h *ProductHandler) Update(c *gin.Context) {
	var (
		body      domain.ProductUpdateRequest
		productId = c.Param("id")
	)
	if productId == "" || productId == "undefined" {
		handleResponse(c, BadRequest, "Product ID is required")
		return
	}

	if err := c.ShouldBindJSON(&body); err != nil {
		handleServiceResponse(c, BadRequest, domain.InvalidRequestBodyError)
		return
	}
	product := make(map[string]any)
	if body.Name != "" {
		product["name"] = body.Name
	}
	if body.Description != "" {
		product["description"] = body.Description
	}
	if body.Barcode != "" {
		product["barcode"] = body.Barcode
	}
	if body.UnitTypeId != "" {
		product["unit_type_id"] = body.UnitTypeId
	}
	if body.ProducerId != "" {
		product["producer_id"] = body.ProducerId
	}
	if body.ShelfId != "" {
		product["shelf_id"] = body.ShelfId
	}
	if len(body.Photos) > 0 {
		product["photos"] = body.Photos
	}
	if body.UnitPerPack != 0 {
		product["unit_per_pack"] = body.UnitPerPack
	}
	if body.CategoryId != "" {
		product["category_id"] = body.CategoryId
	}
	if body.MnnCode != "" {
		product["mnn_code"] = body.MnnCode
	}
	product["updated_at"] = time.Now()
	// match array
	body.Photos = utils.StringArray(body.Photos)
	err := h.db.
		Model(&domain.Product{}).
		Where("id = ?", productId).
		Updates(&product).Error
	if err != nil {
		h.log.Errorf("could not update product: %v", err)
		handleServiceResponse(c, InternalError, domain.InternalServerError)
		return
	}

	handleResponse(c, OK, "UPDATED")
}

// Get godoc
// @Summary Get a product
// @Description Get a product from the request body
// @Tags products
// @Security     BearerAuth
// @Accept json
// @Produce json
// @Param limit query int false "Limit"
// @Param offset query int false "Offset"
// @Param search query string false "Search"
// @Success 200 {object} v1.Response
// @Failure 400 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /product/producer [get]
func (h *ProductHandler) GetProducerList(c *gin.Context) {
	var (
		res    []*domain.ProductProducer
		err    error
		search = c.Query("search")
	)
	limit, offset, err := getPaginationParams(c)
	if err != nil {
		h.log.Error(err)
		handleResponse(c, BadRequest, err.Error())
		return
	}

	query := h.db.
		Model(&domain.Product{}).
		Select("DISTINCT manufacturer")
	if search != "" {
		search = fmt.Sprintf("%%%s%%", search)
		query = query.Where("manufacturer ILIKE ?", search)
	}
	err = query.
		Limit(limit).
		Offset(offset).
		Find(&res).Error
	if err != nil {
		h.log.Error(err)
		handleResponse(c, InternalError, err.Error())
		return
	}
	handleResponse(c, OK, res)
}

// SimilarProducts godoc
// @Summary Get similar products
// @Description Get similar products based on category
// @Tags products
// @Security     BearerAuth
// @Accept json
// @Produce json
// @Param id path string true "Product ID"
// @Success 200 {object} v1.Response
// @Failure 400 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /product/similar/{id} [get]
func (h *ProductHandler) SimilarProducts(c *gin.Context) {
	var (
		id  = c.Param("id")
		res []domain.StoreProductResponse
	)

	limit, offset, err := getPaginationParams(c)
	if err != nil {
		h.log.Error(err)
		handleResponse(c, BadRequest, err.Error())
		return
	}
	res, err = h.service.SimilarProducts(c.Request.Context(), id, offset, limit)
	if err != nil {
		h.log.Error(err)
		handleResponse(c, InternalError, err.Error())
		return
	}

	// Step 3: Return the response
	handleResponse(c, OK, res)
}

// StoreProducts godoc
// @Summary Get products by store
// @Description Get products by store
// @Tags products
// @Security     BearerAuth
// @Accept json
// @Produce json
// @Param limit query int false "Limit"
// @Param offset query int false "Offset"
// @Param id path string true "Store ID"
// @Param search query string false "Search"
// @Success 200 {object} v1.Response
// @Failure 400 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /product/store/{id} [get]
func (h *ProductHandler) GetProductsForSearch(c *gin.Context) {
	var (
		params  domain.StoreProductQueryParam
		storeId = c.Param("id")
	)
	// bind query params
	if err := c.ShouldBindQuery(&params); err != nil {
		handleServiceResponse(c, nil, domain.InvalidQueryError)
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), constants.DefaultContextTimeout)
	defer cancel()

	params.StoreId = storeId
	// get limit offset
	params.Limit, params.Offset = defaultLimitOffset(params.Limit, params.Offset)
	// get store products list
	res, err := h.service.GetProductsForSearch(ctx, &params)
	if err != nil {
		handleServiceResponse(c, nil, err)
		return
	}

	handleResponse(c, OK, res)
}

// GetStoreProductsByMnnCode godoc
// @Summary Get store products by mnn_code
// @Description Do'konda qoldig'i bor, mnn_code si teng bo'lgan mahsulotlar
// @Tags products
// @Security     BearerAuth
// @Accept json
// @Produce json
// @Param limit query int false "Limit"
// @Param offset query int false "Offset"
// @Param id path string true "Store ID"
// @Param mnn_code query string true "MNN code"
// @Success 200 {object} v1.Response
// @Failure 400 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /product/store/{id}/mnn [get]
func (h *ProductHandler) GetStoreProductsByMnnCode(c *gin.Context) {
	var (
		params  domain.StoreProductQueryParam
		storeId = c.Param("id")
	)
	// bind query params
	if err := c.ShouldBindQuery(&params); err != nil {
		handleServiceResponse(c, nil, domain.InvalidQueryError)
		return
	}
	params.MnnCode = strings.TrimSpace(params.MnnCode)
	if params.MnnCode == "" {
		handleResponse(c, BadRequest, "mnn_code is required")
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), constants.DefaultContextTimeout)
	defer cancel()

	params.StoreId = storeId
	params.Limit, params.Offset = defaultLimitOffset(params.Limit, params.Offset)
	res, err := h.service.GetStoreProductsByMnnCode(ctx, &params)
	if err != nil {
		handleServiceResponse(c, nil, err)
		return
	}

	handleResponse(c, OK, res)
}

// GetStoreProductByBarcode godoc
// @Summary Get store product by barcode
// @Description Get store product by barcode
// @Tags 	products
// @Security     BearerAuth
// @Accept 	json
// @Produce json
// @Param 	body body domain.StoreProductBarcodeRequest true "Request body"
// @Success 200 {object} v1.Response
// @Failure 400 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /product/store/barcode [POST]
func (h *ProductHandler) AddStoreProductByBarcode(c *gin.Context) {
	var (
		body domain.StoreProductBarcodeRequest
		err  error
	)
	userId, ok := c.Get("user_id")
	if !ok {
		handleResponse(c, UNAUTHORIZED, "User ID not found")
		return
	}
	err = c.ShouldBindJSON(&body)
	if err != nil {
		h.log.Error(err)
		handleResponse(c, BadRequest, err.Error())
		return
	}
	var count int64
	err = h.db.Model(&domain.Sale{}).Where("id = ? AND status = 'completed'", body.SaleID).Count(&count).Error
	if err != nil {
		h.log.Error(err)
		handleResponse(c, InternalError, err.Error())
		return
	}
	if count > 0 {
		handleResponse(c, CONFLICT, "Sale already completed")
		return
	}

	// get store_product by barcode
	var storeProduct domain.StoreProduct
	err = h.db.First(&storeProduct, "id = ?", body.ID).Error
	if err != nil {
		h.log.Error(err)
		handleResponse(c, InternalError, err.Error())
		return
	}
	// get cart_items by store_product_id and status = 'pending'
	var cartItem domain.CartItem
	err = h.db.First(&cartItem, "store_product_id = ? AND status = 'pending' AND sale_id = ?", storeProduct.Id, body.SaleID).Error
	if err == nil {
		// check quantity is enough in store_products table
		if storeProduct.PackQuantity < cartItem.Quantity+1 {
			handleResponse(c, CONFLICT, gin.H{
				"message":                "Not enough Product",
				"pack_quantity":          storeProduct.PackQuantity,
				"unit_quantity":          storeProduct.UnitQuantity,
				"received_pack_quantity": 1,
				"received_unit_quantity": cartItem.UnitQuantity,
			})
			return
		}
		// update cart_item
		newQuantity := cartItem.Quantity + 1
		cartItem.TotalPrice = storeProduct.RetailPrice * float64(newQuantity)
		err = h.db.Exec(`UPDATE cart_items SET quantity = ?, total_price = ? WHERE id = ?`,
			newQuantity, cartItem.TotalPrice, cartItem.Id).Error
		if err != nil {
			h.log.Error(err)
			handleResponse(c, InternalError, err.Error())
			return
		}
		handleResponse(c, OK, "ADDED")
		return
	} else if errors.Is(err, gorm.ErrRecordNotFound) && storeProduct.PackQuantity > 0 {
		// calculation discount price and percent
		var discountPercent, discountPrice, discountAmount float64
		if body.DiscountType == "percent" && body.DiscountValue <= 100 {
			discountAmount = storeProduct.RetailPrice * body.DiscountValue / 100
			discountPercent = body.DiscountValue
		} else if body.DiscountType == "cash" {
			discountAmount = body.DiscountValue
			discountPercent = body.DiscountValue * 100 / storeProduct.RetailPrice
		} else {
			handleResponse(c, BadRequest, "Discount type or value is invalid")
			return
		}
		if discountAmount > 0 {
			discountPrice = storeProduct.RetailPrice - discountAmount
		}
		// create new cart_item
		err = h.db.Exec(`
		INSERT INTO cart_items(
			id, store_product_id, 
			employee_id, sale_id, 
			quantity, unit_price, 
			total_price, status, discount_type, 
			discount_value, discount_price, discount_amount
			) 
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			uuid.New().String(), storeProduct.Id, userId.(string), body.SaleID, 1,
			storeProduct.RetailPrice, storeProduct.RetailPrice, constants.GeneralStatusPending,
			body.DiscountType, discountPercent, discountPrice, discountAmount).Error
		if err != nil {
			h.log.Error(err)
			handleResponse(c, InternalError, err.Error())
			return
		}
		handleResponse(c, OK, "ADDED")
		return

	}

	handleResponse(c, CONFLICT, gin.H{
		"message":                "Not enough Product",
		"pack_quantity":          storeProduct.PackQuantity,
		"unit_quantity":          storeProduct.UnitQuantity,
		"received_pack_quantity": 1,
		"received_unit_quantity": 0,
	})
}

// GetProductImports godoc
// @Summary Get product imports
// @Description Get product imports
// @Tags products
// @Security     BearerAuth
// @Accept 	json
// @Produce json
// @Param id path string true "Product ID"
// @Param store_id query string false "Store ID"
// @Param limit query int false "Limit"
// @Param offset query int false "Offset"
// @Success 200 {object} v1.Response
// @Failure 400 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /product/import/{id} [get]
func (h *ProductHandler) GetProductImports(c *gin.Context) {
	user := h.service.GetSignedUser(c)
	if user.UserId == "" {
		handleServiceResponse(c, nil, domain.UnauthorizedError)
		return
	}
	var (
		storeId    = c.Query("store_id")
		productId  = c.Param("id")
		res        []domain.ImportDetail
		totalCount int64
	)

	// check user role
	if !helper.IsAdmin(user) {
		if user.StoreId != "" {
			storeId = user.StoreId
		}
	}

	// get limit offset
	limit, offset, err := getPaginationParams(c)
	if err != nil {
		h.log.Error(err)
		handleResponse(c, BadRequest, err.Error())
		return
	}
	// build query
	query := h.db.
		Model(&domain.ImportDetail{}).
		Table("import_details imd").
		Preload("Import", func(db *gorm.DB) *gorm.DB {
			return db.Preload("Store")
		}).
		Select(`imd.*, imd.retail_price * imd.received_count AS received_amount, imd.retail_price * imd.accepted_count AS accepted_amount`).
		Where("imd.product_id = ?", productId)
	if storeId != "" {
		query = query.
			Joins("INNER JOIN imports ON imports.id = imd.import_id").
			Where("imports.store_id = ?", storeId)
	}
	// complete query
	err = query.
		Count(&totalCount).
		Limit(limit).Offset(offset).
		Order("imd.created_at DESC").
		Find(&res).Error
	if err != nil {
		h.log.Error(err)
		handleResponse(c, InternalError, err.Error())
		return
	}
	// get _meta data for pagination information
	result := utils.ListResponse(res, totalCount, limit, offset)

	handleResponse(c, OK, result)
}

// ListStoreProductProductId godoc
// @Summary Get store products by product_id
// @Description Get store products by product_id
// @Tags products
// @Security     BearerAuth
// @Accept json
// @Produce json
// @Param 	id 			path  string 	true "ProductId"
// @Param 	limit 		query int 		false "Limit"
// @Param 	offset 		query int 		false "Offset"
// @Param 	store_id 	query string 	false "StoreId"
// @Success 200 {object} v1.Response
// @Failure 400 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /product/store-product/{id} [get]
func (h *ProductHandler) ListStoreProductProductId(c *gin.Context) {
	// get user_id from header context
	user := h.service.GetSignedUser(c)
	if user.UserId == "" {
		handleServiceResponse(c, InternalError, domain.UnauthorizedError)
		return
	}

	var params domain.ProductQueryParam
	// bind query params
	if err := c.ShouldBindQuery(&params); err != nil {
		handleServiceResponse(c, nil, domain.InvalidQueryError)
		return
	}
	params.ProductId = c.Param("id")

	if params.ProductId == "" {
		handleServiceResponse(c, nil, domain.InvalidQueryError)
		return
	}

	if !helper.IsAdmin(user) {
		if user.StoreId != "" {
			params.StoreId = user.StoreId
		}
		params.CompanyId = user.CompanyId
	}

	// get limit, offset
	params.Limit, params.Offset = defaultLimitOffset(params.Limit, params.Offset)

	ctx, cancel := context.WithTimeout(context.Background(), constants.DefaultContextTimeout)
	defer cancel()

	res, totalCount, err := h.service.GetStoreProductsByProductId(ctx, &params, user)
	if err != nil {
		handleServiceResponse(c, nil, err)
		return
	}

	data := utils.ListResponse(res, totalCount, params.Limit, params.Offset)

	handleResponse(c, OK, data)
}

// UpdateBarcode godoc
// @Summary Update barcode
// @Description Update barcode
// @Tags products
// @Security     BearerAuth
// @Accept json
// @Produce json
// @Param id path string true "Product ID"
// @Param body body domain.UpdateBarcodeRequest true "Update barcode"
// @Success 200 {object} v1.Response
// @Failure 400 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /product/update-barcode/{id} [put]
func (h *ProductHandler) UpdateProductUnitValues(c *gin.Context) {
	user := h.service.GetSignedUser(c)
	if user.UserId == "" {
		handleServiceResponse(c, nil, domain.UnauthorizedError)
		return
	}

	if !helper.IsAdmin(user) {
		handleServiceResponse(c, UNAUTHORIZED, domain.ForbiddinError)
	}

	ctx, cancel := context.WithTimeout(context.Background(), constants.DefaultContextTimeout)
	defer cancel()

	var id = c.Param("id")
	// validate id
	if err := uuid.Validate(id); err != nil {
		handleServiceResponse(c, BadRequest, domain.InvalidQueryError)
		return
	}

	var body domain.UpdateBarcodeRequest
	// bind request body
	if err := c.ShouldBindJSON(&body); err != nil {
		handleServiceResponse(c, BadRequest, domain.InvalidRequestBodyError)
		return
	}
	body.Id = id
	err := h.service.UpdateProductUnitValues(ctx, &body, user)
	if err != nil {
		handleServiceResponse(c, nil, err)
		return
	}

	handleResponse(c, OK, "UPDATED")
}

// HardDelete godoc
// @Summary Hard delete a product
// @Description Hard delete a product
// @Tags products
// @Security     BearerAuth
// @Accept json
// @Produce json
// @Param   ids body []string true "Product IDs"
// @Success 200 {object} v1.Response
// @Failure 400 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /product/hard-delete [delete]
func (h *ProductHandler) HardDelete(c *gin.Context) {
	var ids []string
	err := c.ShouldBindJSON(&ids)
	if err != nil {
		h.log.Error(err)
		handleResponse(c, BadRequest, err.Error())
		return
	}
	err = h.db.WithContext(c.Request.Context()).Delete(&domain.CategoryProduct{}, "product_id IN (?)", ids).Error
	if err != nil {
		h.log.Error(err)
		handleResponse(c, InternalError, err.Error())
		return
	}
	err = h.db.WithContext(c.Request.Context()).Delete(&domain.StoreProduct{}, "product_id IN (?)", ids).Error
	if err != nil {
		h.log.Error(err)
		handleResponse(c, InternalError, err.Error())
		return
	}
	err = h.db.WithContext(c.Request.Context()).Delete(&domain.Product{}, "id IN (?)", ids).Error
	if err != nil {
		h.log.Error(err)
		handleResponse(c, InternalError, err.Error())
		return
	}
	handleResponse(c, OK, "DELETED")
}

// Get godoc
// @Summary Soft Delete a product
// @Description Soft Delete a product from the request body
// @Tags 	products
// @Security     BearerAuth
// @Accept 	json
// @Produce json
// @Param 	body 	body []string true "product IDs"
// @Success 200 {object} v1.Response
// @Failure 400 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /product/soft-delete [delete]
func (h *ProductHandler) SoftDelete(c *gin.Context) {
	var ids []string
	err := c.ShouldBindJSON(&ids)
	if err != nil {
		h.log.Error(err)
		handleResponse(c, BadRequest, err.Error())
		return
	}
	err = h.db.
		WithContext(c.Request.Context()).
		Table("products").
		Where("id IN (?)", ids).
		Updates(map[string]interface{}{
			"is_active": false,
			"status":    "deleted"}).Error
	if err != nil {
		h.log.Error(err)
		handleResponse(c, InternalError, err.Error())
		return
	}
	handleResponse(c, OK, "DELETED")
}

// GenerateBarcode godoc
// @Summary Generate a product barcode
// @Description Generate a product barcode
// @Tags products
// @Security     BearerAuth
// @Accept json
// @Produce json
// @Success 200 {object} v1.Response
// @Failure 400 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /product/generate-barcode [POST]
func (h *ProductHandler) GenerateBarcode(c *gin.Context) {
	const barcodeLength = 13
	var barcode string

	for {
		// Generate random 13-digit barcode
		barcode = generateRandomBarcode(barcodeLength)

		// Check if barcode already exists in the database
		var count int64
		err := h.db.Model(&domain.Product{}).Where("barcode = ?", barcode).Count(&count).Error
		if err != nil {
			handleResponse(c, InternalError, err.Error())
			return
		}
		// If barcode is unique, return it
		if count == 0 {
			break
		}
	}

	handleResponse(c, OK, gin.H{"barcode": barcode})
}

// UploadProduct godoc
// @Summary Upload a product
// @Description Upload a product file in .xlsx format. The file should include product details in specific columns.
// @Tags products
// @Security BearerAuth
// @Accept multipart/form-data
// @Produce json
// @Param file formData file true "Excel file (.xlsx) containing product data"
// @Success 200 {object} v1.Response "Products uploaded successfully"
// @Failure 400 {object} v1.Response "Invalid file format or processing error"
// @Failure 500 {object} v1.Response "Internal server error"
// @Router /product/excel-upload [post]
func (h *ProductHandler) UploadProduct(c *gin.Context) {
	var file domain.File
	err := c.ShouldBind(&file)
	if err != nil {
		h.log.Error("Failed to bind file: ", err.Error())
		handleResponse(c, BadRequest, err.Error())
		return
	}

	// Check file extension
	ext := filepath.Ext(file.File.Filename)
	if ext != ".xlsx" && ext != ".xls" {
		h.log.Error("Unsupported file format: ", ext)
		handleResponse(c, BadRequest, "Unsupported file format")
		return
	}

	// Save the uploaded file
	newFilename := uuid.New().String() + ext
	savePath := filepath.Join("uploads", newFilename)
	err = c.SaveUploadedFile(file.File, savePath)
	if err != nil {
		h.log.Error("Failed to save file: ", err.Error())
		handleResponse(c, InternalError, "Failed to save file")
		return
	}
	//
	defer os.Remove(savePath)
	// Open the Excel file
	xlsx, err := excelize.OpenFile(savePath)
	if err != nil {
		h.log.Error("Failed to open .xlsx file: ", err.Error())
		handleResponse(c, BadRequest, "Failed to process file")
		return
	}
	defer xlsx.Close()
	sheetName := xlsx.GetSheetName(0)
	rows, err := xlsx.GetRows(sheetName)
	if err != nil {
		h.log.Error("Failed to get rows: ", err.Error())
		handleResponse(c, InternalError, "Failed to get rows")
		return
	}

	existingProducers := make(map[string]string)

	// Load existing producers from DB
	var dbProducers []struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}

	h.db.Table("producers").Select("id, name").Find(&dbProducers)
	for _, c := range dbProducers {
		existingProducers[c.Name] = c.ID
	}

	// Process rows
	var products []map[string]any
	var producers []map[string]any
	for _, row := range rows[1:] {
		if len(row) < 8 {
			producerID, exists := existingProducers[row[5]]
			if !exists {
				producerID = uuid.New().String()
				existingProducers[row[5]] = producerID
				producers = append(producers, map[string]any{
					"id":   producerID,
					"name": row[5],
				})
			}
			products = append(products, map[string]any{
				"material_code": parseIntComma(row[1]),
				"barcode":       h.GenBarcode(),
				"producer_id":   producerID,
				"name":          row[2],
			})
			continue
		}
		producerID, exists := existingProducers[row[6]]
		if !exists {
			producerID = uuid.New().String()
			existingProducers[row[6]] = producerID
			producers = append(producers, map[string]any{
				"id":   producerID,
				"name": row[6],
			})
		}
		products = append(products, map[string]any{
			"material_code": parseIntComma(row[1]),
			"producer_id":   producerID,
			"name":          row[2],
			"barcode":       row[3],
		})
	}
	tx := h.db.Begin()
	// Ensure the transaction is rolled back if any error occurs
	defer func() {
		if p := recover(); p != nil {
			_ = tx.Rollback()
			panic(p)
		}
	}()
	err = tx.Table("producers").Create(&producers).Error
	if err != nil {
		_ = tx.Rollback()
		h.log.Error(err)
		handleResponse(c, InternalError, err.Error())
		return
	}
	err = tx.Table("products").Create(&products).Error
	if err != nil {
		_ = tx.Rollback()
		h.log.Error(err)
		handleResponse(c, InternalError, err.Error())
		return
	}

	if err = tx.Commit().Error; err != nil {
		handleResponse(c, InternalError, err.Error())
		return
	}
	handleResponse(c, OK, "Products uploaded successfully")
}

// UploadProduct godoc
// @Summary Upload a product
// @Description Upload a product file in .xlsx format. The file should include product details in specific columns.
// @Tags products
// @Security BearerAuth
// @Accept multipart/form-data
// @Produce json
// @Param 	file formData file true "Excel file (.xlsx) containing product data"
// @Success 200 {object} v1.Response "Products uploaded successfully"
// @Failure 400 {object} v1.Response "Invalid file format or processing error"
// @Failure 500 {object} v1.Response "Internal server error"
// @Router /product/attach-barcode [post]
func (h *ProductHandler) AttachBarcode(c *gin.Context) {
	var file domain.File
	// bind file
	err := c.ShouldBind(&file)
	if err != nil {
		h.log.Error("Failed to bind file: ", err.Error())
		handleResponse(c, BadRequest, err.Error())
		return
	}
	// Check file extension
	ext := filepath.Ext(file.File.Filename)
	if ext != ".xlsx" && ext != ".xls" {
		h.log.Error("Unsupported file format: ", ext)
		handleResponse(c, BadRequest, "Unsupported file format")
		return
	}
	// Save the uploaded file
	newFilename := uuid.New().String() + ext
	savePath := filepath.Join("uploads", newFilename)
	err = c.SaveUploadedFile(file.File, savePath)
	if err != nil {
		h.log.Error("Failed to save file: ", err.Error())
		handleResponse(c, InternalError, "Failed to save file")
		return
	}
	//
	defer os.Remove(savePath)
	// Open the Excel file
	xlsx, err := excelize.OpenFile(savePath)
	if err != nil {
		h.log.Error("Failed to open .xlsx file: ", err.Error())
		handleResponse(c, BadRequest, "Failed to process file")
		return
	}
	defer xlsx.Close()
	sheetName := xlsx.GetSheetName(1)
	rows, err := xlsx.GetRows(sheetName)
	if err != nil {
		h.log.Error("Failed to get rows: ", err.Error())
		handleResponse(c, InternalError, "Failed to get rows")
		return
	}

	// start transaction
	tx := h.db.Begin()
	// Ensure the transaction is rolled back if any error occurs
	defer func() {
		if p := recover(); p != nil {
			_ = tx.Rollback()
			panic(p)
		}
	}()
	// Process rows
	for _, row := range rows[1:] {
		if len(row) > 2 {
			err = tx.Exec("UPDATE products SET barcode = ? WHERE material_code = ?", row[2], row[0]).Error
			if err != nil {
				_ = tx.Rollback()
				h.log.Warn("ERROR on updating product barcode: %v", err)
				handleResponse(c, InternalError, "Can't update product barcode")
				return
			}
		}
	}
	// commit transaction
	if err = tx.Commit().Error; err != nil {
		handleResponse(c, InternalError, "Can't commit transaction")
		return
	}
	handleResponse(c, OK, "Products uploaded successfully")
}

// Get product movements godoc
// @Summary Get product movements
// @Description Get product movements
// @Tags products
// @Security     BearerAuth
// @Accept json
// @Produce json
// @Param 		id path string true "Product Id"
// @Param 		limit query int false "Limit"
// @Param 		offset query int false "Offset"
// @Param 		store_id query string false "Store Id"
// @Param 		entry_type query int false "Entry type filter: 1=import, 2=inventory, 4=sale, 5=return, 6=transfer, 7=return_sale"
// @Success 200 {object} v1.Response
// @Failure 400 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /product/{id}/product-movement [get]
func (h *ProductHandler) ProductMovements(c *gin.Context) {
	user := h.service.GetSignedUser(c)
	if user.UserId == "" {
		handleServiceResponse(c, nil, domain.UnauthorizedError)
		return
	}

	// get product id from the path param
	var productId = c.Param("id")
	// validate product id
	if err := uuid.Validate(productId); err != nil {
		handleResponse(c, BadRequest, domain.InvalidQueryError)
		return
	}

	var params domain.ProductQueryParam
	if err := c.ShouldBindQuery(&params); err != nil {
		handleServiceResponse(c, nil, domain.InvalidQueryError)
		return
	}

	// validate store id
	if params.StoreId != "" {
		if err := uuid.Validate(params.StoreId); err != nil {
			handleServiceResponse(c, BadRequest, domain.InvalidQueryError)
			return
		}
	}

	if user.StoreId != "" {
		limitDate := time.Now().
			AddDate(0, 0, -10).
			Truncate(24 * time.Hour)

		// time.Time -> domain.CustomTime
		customLimitDate := domain.CustomTime(limitDate)

		// start_date yuborilmagan bo'lsa default 10 kun
		if params.StartDate == nil || params.StartDate.GetTime().IsZero() {
			params.StartDate = &customLimitDate
		} else if params.StartDate.GetTime().Before(limitDate) {
			// agar start_date 10 kundan eski bo'lsa 10 kunga kesiladi
			params.StartDate = &customLimitDate
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), constants.DefaultContextTimeout)
	defer cancel()

	if !helper.IsAdmin(user) {
		if user.StoreId != "" {
			params.StoreId = user.StoreId
		}
		params.CompanyId = user.CompanyId
	}

	// get pagination with default
	params.Limit, params.Offset = defaultLimitOffset(params.Limit, params.Offset)

	params.ProductId = productId

	// get product-movements data from the product service
	res, totalCount, err := h.service.GetProductMovements(ctx, &params, user)
	if err != nil {
		handleServiceResponse(c, InternalError, err)
		return
	}

	// get pagintion data with _meta object
	data := utils.ListResponse(res, totalCount, params.Limit, params.Offset)

	handleResponse(c, OK, data)
}

// ExportProductMovementsExcel godoc
// @Summary Export product movements to Excel
// @Description Export product movements to Excel
// @Tags products
// @Security BearerAuth
// @Produce  application/vnd.openxmlformats-officedocument.spreadsheetml.sheet
// @Param id path string true "Product ID"
// @Param store_id query string false "Store ID"
// @Param limit query int false "Limit"
// @Param offset query int false "Offset"
// @Success 200 {object} v1.Response
// @Failure 400 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /product/{id}/product-movement/export-excel [get]
func (h *ProductHandler) ExportProductMovementsExcel(c *gin.Context) {
	user := h.service.GetSignedUser(c)
	if user.UserId == "" {
		handleServiceResponse(c, nil, domain.UnauthorizedError)
		return
	}

	// get product id from the path param
	var productId = c.Param("id")
	// validate product id
	if err := uuid.Validate(productId); err != nil {
		handleResponse(c, BadRequest, domain.InvalidQueryError)
		return
	}

	var params domain.ProductQueryParam
	if err := c.ShouldBindQuery(&params); err != nil {
		handleServiceResponse(c, nil, domain.InvalidQueryError)
		return
	}

	// validate store id
	if params.StoreId != "" {
		if err := uuid.Validate(params.StoreId); err != nil {
			handleServiceResponse(c, BadRequest, domain.InvalidQueryError)
			return
		}
	}

	if user.StoreId != "" {
		limitDate := time.Now().
			AddDate(0, 0, -60).
			Truncate(24 * time.Hour)

		// time.Time -> domain.CustomTime
		customLimitDate := domain.CustomTime(limitDate)

		// start_date yuborilmagan bo'lsa default 60 kun
		if params.StartDate == nil || params.StartDate.GetTime().IsZero() {
			params.StartDate = &customLimitDate
		} else if params.StartDate.GetTime().Before(limitDate) {
			// agar start_date 60 kundan eski bo'lsa 60 kunga kesiladi
			params.StartDate = &customLimitDate
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), constants.DefaultContextTimeout)
	defer cancel()

	if !utils.In(user.Role, constants.AllAdminRoles...) {
		if user.StoreId != "" {
			params.StoreId = user.StoreId
		}
		params.CompanyId = user.CompanyId
	}

	// get pagination with default
	params.Limit, params.Offset = defaultLimitOffset(params.Limit, params.Offset)

	params.ProductId = productId
	// get product-movements data from the product service
	res, _, err := h.service.GetProductMovements(ctx, &params, user)
	if err != nil {
		handleServiceResponse(c, InternalError, err)
		return
	}

	// create excel
	f := excelize.NewFile()
	sheetName := "Movements"
	f.SetSheetName("Sheet1", sheetName)

	// headers
	headers := []string{"ID", "Номер", "Тип", "Колличество", "Сумма", "Название", "Аптека", "Дата создания"}
	if err := setExcelHeaders(f, sheetName, headers); err != nil {
		h.log.Error("Excel style error:", err)
		handleResponse(c, InternalError, "Error on creating excel")
		return
	}

	// fill rows
	for i, item := range res {
		row := strconv.Itoa(i + 2)
		f.SetCellValue(sheetName, "A"+row, item.Id)
		f.SetCellValue(sheetName, "B"+row, item.PublicId)
		f.SetCellValue(sheetName, "C"+row, entryTypeToString(item.EntryType)) // helper func
		f.SetCellValue(sheetName, "D"+row, item.Quantity)
		f.SetCellValue(sheetName, "E"+row, item.Sum)
		f.SetCellValue(sheetName, "F"+row, item.Name)
		f.SetCellValue(sheetName, "G"+row, item.StoreName)
		if item.CreatedAt != nil {
			f.SetCellValue(sheetName, "H"+row, item.CreatedAt.Add(time.Hour*5).Format("2006-01-02 15:04:05"))
		}
	}

	// save
	saveExcelToUploads(c, f, *h.log, "product_movements")
}

// Update ismarking godoc
// @Summary Update product ismarking
// @Description Update product ismarking
// @Tags products
// @Security BearerAuth
// @Accept  json
// @Produce json
// @Param 	body body domain.UpdateIsMarking true "Update product is marking"
// @Success 200 {object} v1.Response "Updated is marking"
// @Failure 400 {object} v1.Response "Invalid product id or is marking"
// @Failure 500 {object} v1.Response "Internal server error"
// @Router /product/is-marking [patch]
func (h *ProductHandler) UpdateIsMarking(c *gin.Context) {
	var (
		body domain.UpdateIsMarking
		err  error
	)
	// bind request body
	if err = c.ShouldBindJSON(&body); err != nil {
		handleResponse(c, BadRequest, "Invalid received info, Please try again")
		return
	}
	// update is_marking service
	err = h.service.UpdateProductIsMarking(&body)
	if err != nil {
		h.log.Error(err)
		handleResponse(c, InternalError, "Can't update is_marking status")
		return
	}
	handleResponse(c, OK, "UPDATED")
}

// Get product arzon apteka
// @Summary Get product arzon apteka
// @Description Get product arzon apteka
// @Tags products
// @Security BearerAuth
// @Accept  json
// @Produce json
// @Param 	store_id query string true "Store ID"
// @Success 200 {object} v1.Response "Product list"
// @Failure 400 {object} v1.Response "Invalid store_id"
// @Failure 500 {object} v1.Response "Internal server error"
// @Router /product/list-arzon [GET]
func (h *ProductHandler) ArzonProductList(c *gin.Context) {
	storeId := c.Query("store_id")

	if err := uuid.Validate(storeId); err != nil {
		handleServiceResponse(c, nil, domain.InvalidQueryError)
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), constants.DefaultContextTimeout)
	defer cancel()

	res, err := h.service.ProductListForArzon(ctx, storeId)
	if err != nil {
		handleServiceResponse(c, nil, err)
		return
	}
	handleResponse(c, OK, res)
}

// Get product arzon apteka
// @Summary Get product arzon apteka
// @Description Get product arzon apteka
// @Tags products
// @Security BearerAuth
// @Accept  json
// @Produce json
// @Param 	store_id query string true "Store ID"
// @Success 200 {object} v1.Response "Product list"
// @Failure 400 {object} v1.Response "Invalid store_id"
// @Failure 500 {object} v1.Response "Internal server error"
// @Router /product/export-arzon [GET]
func (h *ProductHandler) ArzonProductExport(c *gin.Context) {
	storeId := c.Query("store_id")

	if err := uuid.Validate(storeId); err != nil {
		handleServiceResponse(c, nil, domain.InvalidQueryError)
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), constants.DefaultContextTimeout)
	defer cancel()

	res, err := h.service.ProductListForArzon(ctx, storeId)
	if err != nil {
		handleServiceResponse(c, nil, err)
		return
	}

	// Excel fayl yaratish
	f := excelize.NewFile()
	sheetName := "List1"
	f.SetSheetName("Sheet1", sheetName)

	// Headerlar
	headers := []string{"Наименование", "Производитель", "Цена", "Кол-во"}

	err = setExcelHeaders(f, sheetName, headers)
	if err != nil {
		h.log.Errorf("could not create excel style: %v", err)
		handleServiceResponse(c, nil, domain.InternalServerError)
		return
	}

	// Ma'lumotlarni qo'shish
	for i, imp := range res {
		row := strconv.Itoa(i + 2)
		f.SetCellValue(sheetName, "A"+row, imp.Name)
		f.SetCellValue(sheetName, "B"+row, imp.ProducerName)
		f.SetCellValue(sheetName, "C"+row, imp.RetailPrice)
		f.SetCellValue(sheetName, "D"+row, imp.Count)
	}

	saveExcelToUploads(c, f, *h.log, "product_list")
}

// Get product list by import
// @Summary Get product list by import
// @Description Get product list by import
// @Tags products
// @Security BearerAuth
// @Accept  json
// @Produce json
// @Param limit 	query int false "limit"
// @Param offset 	query int false "offset"
// @Param search 	query string false "search"
// @Param status 	query string false "status (active || inactive || low-stock || zero-stock || expired || imminent)"
// @Param store_id  query string false "store_id"
// @Param producer_id query string false "producer_id"
// @Param no_barcode query bool false "no_barcode"
// @Param start_date query string false "StartDate"
// @Param end_date query string false "EndDate"
// @Success 200 {object} v1.Response "products"
// @Failure 400 {object} v1.Response "invalid request query"
// @Failure 500 {object} v1.Response "Internal server error"
// @Router /product/list-by-import [GET]
func (h *ProductHandler) GetProductsByImport(c *gin.Context) {
	user := h.service.GetSignedUser(c)
	if user.UserId == "" {
		handleServiceResponse(c, nil, domain.UnauthorizedError)
		return
	}

	var params domain.ProductByImportParam
	if err := c.ShouldBindQuery(&params); err != nil {
		handleServiceResponse(c, nil, domain.InvalidQueryError)
		return
	}

	// check if employee is not admin or superadmin
	if !helper.IsAdmin(user) {
		if user.StoreId != "" {
			params.StoreId = user.StoreId
		}
		params.CompanyId = user.CompanyId
	}

	params.Limit, params.Offset = defaultLimitOffset(params.Limit, params.Offset)

	ctx, cancel := context.WithTimeout(context.Background(), constants.DefaultContextTimeout)
	defer cancel()

	res, totalCount, err := h.service.GetProductsByImport(ctx, &params)
	if err != nil {
		handleServiceResponse(c, nil, err)
		return
	}

	data := utils.ListResponse(res, totalCount, params.Limit, params.Offset)

	handleResponse(c, OK, data)
}

// Get product list by import
// @Summary Get product list by import
// @Description Get product list by import
// @Tags products
// @Security BearerAuth
// @Accept  json
// @Produce json
// @Param limit query int false "Limit"
// @Param offset query int false "Offset"
// @Param search query string false "Search"
// @Param status query string false "Status (active || inactive || low-stock || zero-stock || expired || imminent)"
// @Param store_id query string false "Store ID"
// @Param category_id query string false "Category ID"
// @Param producer_id query string false "Producer ID"
// @Param no_barcode query bool false "No Barcode"
// @Param start_date query string false "StartDate"
// @Param end_date query string false "EndDate"
// @Success 200 {object} v1.Response "Product list"
// @Failure 400 {object} v1.Response "Invalid store_id"
// @Failure 500 {object} v1.Response "Internal server error"
// @Router /product/export-by-import [GET]
func (h *ProductHandler) GetProductsByImportExport(c *gin.Context) {
	user := h.service.GetSignedUser(c)
	if user.UserId == "" {
		handleServiceResponse(c, nil, domain.UnauthorizedError)
		return
	}

	var params domain.ProductByImportParam
	if err := c.ShouldBindQuery(&params); err != nil {
		handleServiceResponse(c, nil, domain.InvalidQueryError)
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), constants.DefaultContextTimeout)
	defer cancel()

	params.Limit, params.Offset = defaultLimitOffset(params.Limit, params.Offset)

	// check if employee is not admin or superadmin
	if !helper.IsAdmin(user) {
		if user.StoreId != "" {
			params.StoreId = user.StoreId
		}
		params.CompanyId = user.CompanyId
	}

	res, _, err := h.service.GetProductsByImport(ctx, &params)
	if err != nil {
		handleServiceResponse(c, nil, err)
		return
	}
	// Create excel file
	f := excelize.NewFile()

	sheetName := "List1"
	f.SetSheetName("Sheet1", sheetName)

	// Headerlar
	headers := []string{"Код", "Наименование", "Aптека", "Кол-во", "Штрихкод", "Производитель", "Срок", "ИКПУ", "Код.Уп", "Наз.Уп", "Маркировка", "Цена поставки", "Цена продажи"}

	err = setExcelHeaders(f, sheetName, headers)
	if err != nil {
		h.log.Errorf("could not create excel style: %v", err)
		handleServiceResponse(c, nil, domain.InternalServerError)
		return
	}

	// // Add product infos to excel column
	for i, product := range res {
		row := strconv.Itoa(i + 2)
		f.SetCellValue(sheetName, "A"+row, product.MaterialCode)
		f.SetCellValue(sheetName, "B"+row, product.Name)
		f.SetCellValue(sheetName, "C"+row, product.StoreName)
		f.SetCellValue(sheetName, "D"+row, product.Quantity)
		f.SetCellValue(sheetName, "E"+row, product.Barcode)
		f.SetCellValue(sheetName, "F"+row, product.ProducerName)
		f.SetCellValue(sheetName, "G"+row, product.ExpireDate)
		f.SetCellValue(sheetName, "H"+row, product.Mxik)
		f.SetCellValue(sheetName, "I"+row, product.UnitCode)
		f.SetCellValue(sheetName, "J"+row, product.UnitLabel)
		f.SetCellValue(sheetName, "K"+row, product.IsMarking)
		f.SetCellValue(sheetName, "L"+row, product.SupplyPrice)
		f.SetCellValue(sheetName, "M"+row, product.RetailPrice)

	}

	saveExcelToUploads(c, f, *h.log, "products_by_import")
}

// Update Mxik by product import
// @Summary Update Mxik by product import
// @Description Update Mxik by product import
// @Tags products
// @Security     BearerAuth
// @Accept json
// @Produce json
// @Param 	id path string true "Product ID"
// @Param 	body body domain.UpdateBarcodeRequest true "Update barcode"
// @Success 200 {object} v1.Response
// @Failure 400 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /product/update-mxik-import/{id} [put]
func (h *ProductHandler) UpdateProductIkpuForStoreProduct(c *gin.Context) {
	var (
		body   domain.UpdateBarcodeRequest
		id     = c.Param("id")
		userID string
	)
	userId, ok := c.Get("user_id")
	if !ok {
		handleResponse(c, UNAUTHORIZED, "User ID not found")
		return
	}
	userID = userId.(string)

	// validate id
	err := uuid.Validate(id)
	if err != nil {
		handleResponse(c, BadRequest, "invalid.store_product_id")
		return
	}
	// bind request body
	err = c.ShouldBindJSON(&body)
	if err != nil {
		h.log.Error(err)
		handleResponse(c, BadRequest, err.Error())
		return
	}
	if body.Mxik != "" {
		// update mxik
		err = h.db.Exec("UPDATE store_products SET mxik = ? WHERE id = ?", body.Mxik, id).Error
		if err != nil {
			h.log.Error(err)
			handleResponse(c, InternalError, err.Error())
			return
		}
	}
	if body.UnitCode != "" {
		err = h.db.Exec("UPDATE store_products SET unit_code = ? WHERE id = ?", body.UnitCode, id).Error
		if err != nil {
			h.log.Error(err)
			handleResponse(c, InternalError, err.Error())
			return
		}
	}
	if body.UnitLabel != "" {
		err = h.db.Exec("UPDATE store_products SET unit_label = ? WHERE id = ?", body.UnitLabel, id).Error
		if err != nil {
			h.log.Error(err)
			handleResponse(c, InternalError, err.Error())
			return
		}
	}

	if body.Barcode != "" {
		err = h.db.Exec("UPDATE store_products SET barcode = ? WHERE id = ?", body.Barcode, id).Error
		if err != nil {
			h.log.Error(err)
			handleResponse(c, InternalError, err.Error())
			return
		}
		// insert into product_barcodes
		err = h.db.Exec(`
		INSERT INTO product_barcodes (product_id, barcode, old_barcode, store_id, status, created_by)
		SELECT p.id, ?, sp.barcode, sp.store_id, 'completed', ? 
		FROM store_products sp
		JOIN products p ON p.id = sp.product_id
		WHERE sp.id = ?`,
			body.Barcode, userID, id,
		).Error

		if err != nil {
			h.log.Error(err)
			handleResponse(c, InternalError, err.Error())
			return
		}
	}

	if body.ExpireDate != "" {
		err = h.db.Exec("UPDATE store_products SET expire_date = ? WHERE id = ?", body.ExpireDate, id).Error
		if err != nil {
			h.log.Error(err)
			handleResponse(c, InternalError, err.Error())
			return
		}
	}

	handleResponse(c, OK, "UPDATED")
}

// Update store_product is_marking
// @Summary Update store_product is_marking
// @Description Update store_product is_marking
// @Tags products
// @Security BearerAuth
// @Accept  json
// @Produce json
// @Param 	body body domain.UpdateIsMarking true "Update product is marking"
// @Success 200 {object} v1.Response "Updated is marking"
// @Failure 400 {object} v1.Response "Invalid product id or is marking"
// @Failure 500 {object} v1.Response "Internal server error"
// @Router /product/store-is-marking [patch]
func (h *ProductHandler) UpdateStoreProductIsMarking(c *gin.Context) {
	var (
		body domain.UpdateIsMarking
		err  error
	)
	// bind request body
	err = c.ShouldBindJSON(&body)
	if err != nil {
		handleResponse(c, BadRequest, "Invalid received info, Please try again")
		return
	}

	// update is_marking service
	if body.IsMarking != nil {
		err = h.db.Exec(`UPDATE store_products SET is_marking = ? WHERE id = ?`, body.IsMarking, body.ID).Error
		if err != nil {
			h.log.Warn("ERROR on updating store_product is_marking: %v", err)
			handleResponse(c, InternalError, "failed.update.store_product.is_marking")
			return
		}
	}

	if body.IsChecking != nil {
		err = h.db.Exec(`UPDATE store_products SET is_checking = ? WHERE id = ?`, body.IsChecking, body.ID).Error
		if err != nil {
			h.log.Warn("ERROR on updating store_product is_checking: %v", err)
			handleResponse(c, InternalError, "failed.update.store_product.is_checking")
			return
		}
	}

	handleResponse(c, OK, "UPDATED")
}

// Create min max product
// @Summary Create min max product
// @Description Create min max product
// @Tags products
// @Security     BearerAuth
// @Accept json
// @Produce json
// @Param 	body body domain.MinMaxProductRequest true "Min Max request body"
// @Success 200 {object} v1.Response
// @Failure 400 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /product/min-max [POST]
func (h *ProductHandler) CreateMinMaxProduct(c *gin.Context) {
	var body domain.MinMaxProductRequest
	// bind request body
	err := c.ShouldBindJSON(&body)
	if err != nil {
		handleResponse(c, BadRequest, "invalid.request.body")
		return
	}
	// create store_product_thresholds
	err = h.db.Table("store_product_thresholds").Create(&body).Error
	if err != nil {
		if errors.Is(err, gorm.ErrDuplicatedKey) {
			handleResponse(c, BadRequest, "min.max.product.already.exists.with.store")
			return
		}
		// log error
		h.log.Warn("ERROR on creating store_product_thresholds: %v", err)
		handleResponse(c, InternalError, "failed.to.create.store_product_thresholds")
		return
	}

	handleResponse(c, CREATED, "CREATED")
}

// Update min max product
// @Summary Update min max product
// @Description Update min max product
// @Tags products
// @Security     BearerAuth
// @Accept json
// @Produce json
// @Param id path string true "Min Max Product ID"
// @Param 	body body domain.MinMaxProductUpdate true "Min Max update"
// @Success 200 {object} v1.Response
// @Failure 400 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /product/min-max/{id} [PUT]
func (h *ProductHandler) UpdateMinMaxProduct(c *gin.Context) {
	var (
		id   = c.Param("id")
		body domain.MinMaxProductUpdate
	)

	// bind request body
	err := c.ShouldBindJSON(&body)
	if err != nil {
		h.log.Error(err)
		handleResponse(c, BadRequest, "invalid.request.body")
		return
	}
	// update store_product_thresholds
	err = h.db.Exec(`
	UPDATE 
		store_product_thresholds 
	SET
		product_id = ?,
		kvant = ?,
		min_quantity = ?,
		max_quantity = ?
	WHERE id = ?`,
		body.ProductID,
		body.Kvant,
		body.MinQuantity,
		body.MaxQuantity, id).Error
	if err != nil {
		if errors.Is(err, gorm.ErrDuplicatedKey) {
			handleResponse(c, BadRequest, "min.max.product.already.exists.with.store")
			return
		}
		handleResponse(c, InternalError, "failed.to.update.min.max.product")
		return
	}

	handleResponse(c, OK, "UPDATED")
}

// Get min max product
// @Summary Get min max product
// @Description Get min max product
// @Tags products
// @Security     BearerAuth
// @Accept json
// @Produce json
// @Param 	id path string true "id"
// @Success 200 {object} v1.Response
// @Failure 400 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /product/min-max/{id} [GET]
func (h *ProductHandler) GetMinMaxProductById(c *gin.Context) {
	var (
		id  = c.Param("id")
		res domain.StoreProductThreshold
	)

	// update store_product_thresholds
	err := h.db.
		Model(&domain.StoreProductThreshold{}).
		Preload("Store").
		Preload("Product").
		First(&res, "id = ?", id).Error
	if err != nil {
		if err == gorm.ErrRecordNotFound {
			handleResponse(c, NotFound, "min.max.product.not.found")
			return
		}
		handleResponse(c, InternalError, "failed.to.get.min.max.product")
		return
	}

	handleResponse(c, OK, res)
}

// Get min, max products
// @Summary min, max products
// @Description min, max products
// @Tags products
// @Security BearerAuth
// @Accept  json
// @Produce json
// @Param limit query int false "Limit"
// @Param offset query int false "Offset"
// @Param search query string false "Search"
// @Param status query string false "Status (active || inactive"
// @Param store_id query string false "Store ID"
// @Success 200 {object} v1.Response "Product list"
// @Failure 400 {object} v1.Response "Invalid store_id"
// @Failure 500 {object} v1.Response "Internal server error"
// @Router /product/list-min-max [GET]
func (h *ProductHandler) GetMinMaxProducts(c *gin.Context) {
	user := h.service.GetSignedUser(c)
	if user.UserId == "" {
		handleServiceResponse(c, nil, domain.UnauthorizedError)
		return
	}

	var params domain.ProductQueryParam
	err := c.ShouldBindQuery(&params)
	if err != nil {
		handleServiceResponse(c, BadRequest, domain.InvalidQueryError)
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), constants.DefaultContextTimeout)
	defer cancel()

	// check if employee is not admin or superadmin
	if !helper.IsAdmin(user) {
		if user.StoreId != "" {
			params.StoreId = user.StoreId
		}
		params.CompanyId = user.CompanyId
	}

	params.Limit, params.Offset = defaultLimitOffset(params.Limit, params.Offset)

	res, totalCount, err := h.service.GetMinMaxProducts(ctx, &params)
	if err != nil {
		handleServiceResponse(c, InternalError, err)
		return
	}

	data := utils.ListResponse(res, totalCount, params.Limit, params.Offset)

	handleResponse(c, OK, data)
}

// Get min, max products
// @Summary Get min, max products
// @Description Get min, max products
// @Tags products
// @Security BearerAuth
// @Accept  json
// @Produce json
// @Param limit query int false "Limit"
// @Param offset query int false "Offset"
// @Param search query string false "Search"
// @Param status query string false "Status (active || inactive)"
// @Param store_id query string false "Store ID"
// @Success 200 {object} v1.Response "Product list"
// @Failure 400 {object} v1.Response "Invalid store_id"
// @Failure 500 {object} v1.Response "Internal server error"
// @Router /product/export-min-max [GET]
func (h *ProductHandler) ExportMinMaxProducts(c *gin.Context) {
	user := h.service.GetSignedUser(c)
	if user.UserId == "" {
		handleServiceResponse(c, nil, domain.UnauthorizedError)
		return
	}

	var params domain.ProductQueryParam
	err := c.ShouldBindQuery(&params)
	if err != nil {
		handleServiceResponse(c, BadRequest, domain.InvalidQueryError)
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), constants.DefaultContextTimeout)
	defer cancel()

	// check if employee is not admin or superadmin
	if !helper.IsAdmin(user) {
		if user.StoreId != "" {
			params.StoreId = user.StoreId
		}
		params.CompanyId = user.CompanyId
	}

	params.Limit, params.Offset = defaultLimitOffset(params.Limit, params.Offset)

	res, _, err := h.service.GetMinMaxProducts(ctx, &params)
	if err != nil {
		handleServiceResponse(c, InternalError, err)
		return
	}

	// Create excel file
	f := excelize.NewFile()

	sheetName := constants.DefaultSheetName
	f.SetSheetName("Sheet1", sheetName)

	// Headerlar
	headers := []string{"Филиал", "Код", "Наименование", "Квант", "Мин.зап", "Макс.зап", "Актив"}

	err = setExcelHeaders(f, sheetName, headers)
	if err != nil {
		h.log.Errorf("could not excel create style: %v", err)
		handleServiceResponse(c, InternalError, domain.InternalServerError)
		return
	}

	// // Add product infos to excel column
	for i, product := range res {
		row := strconv.Itoa(i + 2)
		f.SetCellValue(sheetName, "A"+row, product.StoreName)
		f.SetCellValue(sheetName, "B"+row, product.MaterialCode)
		f.SetCellValue(sheetName, "C"+row, product.Name)
		f.SetCellValue(sheetName, "D"+row, product.Kvant)
		f.SetCellValue(sheetName, "E"+row, product.MinQuantity)
		f.SetCellValue(sheetName, "F"+row, product.MaxQuantity)
		f.SetCellValue(sheetName, "G"+row, product.IsActive)
	}
	saveExcelToUploads(c, f, *h.log, "min_max_products")
}

// CreateExcludedProduct godoc
// @Summary Exclude a product from a store or globally
// @Description Exclude a specific product from a store or globally if store_id is omitted
// @Tags products
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param exclude body domain.ProductExcludeRequest true "Exclude Product Request"
// @Success 201 {object} v1.Response
// @Failure 400 {object} v1.Response
// @Failure 401 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /product/exclude [post]
func (h *ProductHandler) CreateExcludedProduct(c *gin.Context) {
	var body domain.ProductExcludeRequest
	err := c.ShouldBindJSON(&body)
	if err != nil {
		h.log.Error(err)
		handleResponse(c, BadRequest, err.Error())
		return
	}

	userId, ok := c.Get("user_id")
	if !ok {
		handleResponse(c, UNAUTHORIZED, "User ID not found")
		return
	}
	companyId, ok := c.Get("company_id")
	if !ok {
		handleResponse(c, UNAUTHORIZED, "User ID not found")
		return
	}

	// Validation: at least one of producer_id or product_id is required
	if body.ProducerID == nil && len(body.ProductID) == 0 {
		handleResponse(c, BadRequest, "Either producer_id or product_id(s) must be provided")
		return
	}
	tx := h.db.Begin()
	// Ensure the transaction is rolled back if any error occurs
	defer func() {
		if p := recover(); p != nil {
			_ = tx.Rollback()
			panic(p)
		}
	}()

	var productIDs []string

	// Case 1 or 2: producer_id bor
	if body.ProducerID != nil && *body.ProducerID != "" {
		if err := tx.Raw(`SELECT id FROM products WHERE producer_id = ?`, *body.ProducerID).Scan(&productIDs).Error; err != nil {
			_ = tx.Rollback()
			h.log.Error(err)
			handleResponse(c, InternalError, "Failed to fetch products for producer")
			return
		}

		if len(productIDs) == 0 {
			_ = tx.Rollback()
			handleResponse(c, BadRequest, "No products found for given producer")
			return
		}
	} else {
		// Case 3: product_id list berilgan
		productIDs = body.ProductID
	}

	// Insert logic
	now := time.Now()
	for _, productID := range productIDs {
		if len(body.StoreID) == 0 {
			// Global exclude (store_id = NULL)
			excludeID := uuid.New().String()
			err = tx.Exec(`
				INSERT INTO excluded_products (id, store_id, product_id, company_id, created_by, created_at)
				VALUES (?, NULL, ?, ?, ?, ?)
				ON CONFLICT (store_id, product_id, company_id) DO NOTHING
			`, excludeID, productID, companyId, userId, now).Error
			if err != nil {
				_ = tx.Rollback()
				h.log.Error(err)
				handleResponse(c, InternalError, "Failed to exclude product globally")
				return
			}
		} else {
			// Store-specific exclude
			for _, store := range body.StoreID {
				if store == nil || *store == "" {
					continue
				}
				excludeID := uuid.New().String()
				err = tx.Exec(`
					INSERT INTO excluded_products (id, store_id, product_id, company_id, created_by, created_at)
					VALUES (?, ?, ?, ?, ?, ?)
					ON CONFLICT (store_id, product_id, company_id) DO NOTHING
				`, excludeID, *store, productID, companyId, userId, now).Error
				if err != nil {
					_ = tx.Rollback()
					h.log.Error(err)
					handleResponse(c, InternalError, "Failed to exclude product for store")
					return
				}
			}
		}
	}

	if err = tx.Commit().Error; err != nil {
		handleResponse(c, InternalError, err.Error())
		return
	}

	handleResponse(c, CREATED, "Product(s) successfully excluded")
}

// ListExcludedProducts godoc
// @Summary List excluded products
// @Description Get a paginated list of excluded products by store
// @Tags products
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param search query string false "Search"
// @Param store_id query string false "Store ID"
// @Param limit query int false "Limit"
// @Param offset query int false "Offset"
// @Success 200 {object} v1.Response
// @Failure 400 {object} v1.Response
// @Failure 401 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /product/excluded-list [get]
func (h *ProductHandler) ListExcludedProducts(c *gin.Context) {
	user := h.service.GetSignedUser(c)
	if user.UserId == "" {
		handleServiceResponse(c, nil, domain.UnauthorizedError)
		return
	}

	var params domain.ProductQueryParam
	err := c.ShouldBindQuery(&params)
	if err != nil {
		handleServiceResponse(c, BadRequest, domain.InvalidQueryError)
		return
	}

	// check if employee is not admin or superadmin
	if !helper.IsAdmin(user) {
		if user.StoreId != "" {
			params.StoreId = user.StoreId
		}
		params.CompanyId = user.CompanyId
	}
	// defaults
	params.Limit, params.Offset = defaultLimitOffset(params.Limit, params.Offset)

	// service call
	data, total, err := h.service.ListExcludedProducts(&params)
	if err != nil {
		handleResponse(c, InternalError, err.Error())
		return
	}
	result := utils.ListResponse(data, total, params.Limit, params.Offset)

	handleResponse(c, OK, result)
}

// ExportExcludedProductsExcel godoc
// @Summary Export excluded products to Excel
// @Description Export excluded products list to Excel by store or globally
// @Tags products
// @Security BearerAuth
// @Accept json
// @Produce octet-stream
// @Param search query string false "Search"
// @Param store_id query string false "Store ID"
// @Param limit query int false "Limit"
// @Param offset query int false "Offset"
// @Success 200 {file} file
// @Failure 400 {object} v1.Response
// @Failure 401 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /product/excluded-export [get]
func (h *ProductHandler) ExportExcludedProductsExcel(c *gin.Context) {
	var param domain.ProductQueryParam

	if err := c.ShouldBindQuery(&param); err != nil {
		handleResponse(c, BadRequest, "Invalid query parameters: "+err.Error())
		return
	}

	param.Limit, param.Offset = defaultLimitOffset(param.Limit, param.Offset)

	// get data
	data, _, err := h.service.ListExcludedProducts(&param)
	if err != nil {
		handleResponse(c, InternalError, "Failed to get excluded products: "+err.Error())
		return
	}

	// Create Excel file
	f := excelize.NewFile()
	sheet := "ExcludedProducts"
	index, err := f.NewSheet(sheet)
	if err != nil {
		handleResponse(c, InternalError, "Failed to create sheet: "+err.Error())
		return
	}
	f.SetActiveSheet(index)

	// Set header
	headers := []string{"ID", "Наименование", "Магазин", "Создал", "Дата создания"}
	for i, h := range headers {
		cell := fmt.Sprintf("%s1", string(rune('A'+i)))
		f.SetCellValue(sheet, cell, h)
	}

	// Fill rows
	for i, item := range data {
		row := i + 2 // start from row 2
		f.SetCellValue(sheet, fmt.Sprintf("A%d", row), i+1)
		f.SetCellValue(sheet, fmt.Sprintf("B%d", row), item.ProductName)
		if *item.StoreName == "Global" {
			f.SetCellValue(sheet, fmt.Sprintf("C%d", row), "Все магазины")
		} else {
			f.SetCellValue(sheet, fmt.Sprintf("C%d", row), *item.StoreName)
		}
		f.SetCellValue(sheet, fmt.Sprintf("D%d", row), item.CreatedBy)
		f.SetCellValue(sheet, fmt.Sprintf("E%d", row), item.CreatedAt.Format("2006-01-02 15:04"))
	}

	// Save to uploads directory
	saveExcelToUploads(c, f, *h.log, "Qora-ro'yhat-maxsulotlar")
}

// DeleteExcludedProduct godoc
// @Summary Delete an excluded product
// @Description Delete a product from the excluded_products list by its ID
// @Tags products
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param id path string true "Excluded Product ID"
// @Success 200 {object} v1.Response
// @Failure 400 {object} v1.Response
// @Failure 401 {object} v1.Response
// @Failure 404 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /product/exclude/{id} [delete]
func (h *ProductHandler) DeleteExcludedProduct(c *gin.Context) {
	var (
		id  = c.Param("id")
		err error
	)
	if id == "" {
		handleResponse(c, BadRequest, "ID is required")
		return
	}

	tx := h.db.Begin()
	// Ensure the transaction is rolled back if any error occurs
	defer func() {
		if p := recover(); p != nil {
			_ = tx.Rollback()
			panic(p)
		}
	}()

	query := `DELETE FROM excluded_products WHERE id = ?`

	result := tx.Exec(query, id)
	if result.Error != nil {
		_ = tx.Rollback()
		h.log.Error("Failed to delete excluded product: ", result.Error)
		handleResponse(c, InternalError, result.Error.Error())
		return
	}

	if result.RowsAffected == 0 {
		_ = tx.Rollback()
		handleResponse(c, NotFound, "Excluded product not found")
		return
	}

	if err = tx.Commit().Error; err != nil {
		handleResponse(c, InternalError, err.Error())
		return
	}

	handleResponse(c, OK, "Excluded product deleted successfully")
}

// packagingAudit — packaging o'zgarishini kim, qaysi endpoint va IP orqali qilganini yig'adi
func (h *ProductHandler) packagingAudit(c *gin.Context) domain.PackagingAudit {
	return domain.PackagingAudit{
		Method:    c.Request.Method + " " + c.FullPath(),
		UserId:    h.service.GetSignedUser(c).UserId,
		IpAddress: c.ClientIP(),
	}
}

// UpdatePackaging godoc
// @Summary Update product packaging
// @Description Update product unit_per_pack and recalculate store_products.unit_quantity
// @Tags products
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param data body domain.UpdatePackagingRequest true "Update Packaging"
// @Success 200 {object} v1.Response
// @Failure 400 {object} v1.Response
// @Failure 401 {object} v1.Response
// @Failure 404 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /product/update-packaging [put]
func (h *ProductHandler) UpdatePackaging(c *gin.Context) {
	var req domain.UpdatePackagingRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		handleServiceResponse(c, BadRequest, domain.InvalidRequestBodyError)
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), constants.DefaultContextTimeout)
	defer cancel()

	req.PackagingAudit = h.packagingAudit(c)

	// lock parallel request
	mu := h.getProductLock(req.ProductId)
	mu.Lock()
	defer mu.Unlock()

	// service call
	if err := h.service.UpdatePackaging(ctx, &req); err != nil {
		handleServiceResponse(c, InternalError, err)
		return
	}

	handleResponse(c, OK, "Packaging updated successfully")
}

// UpdatePackagingV2 godoc
// @Summary Re-edit product packaging
// @Description Update unit_per_pack using ratio formula, works even after first packaging
// @Tags products
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param data body domain.UpdatePackagingRequest true "Update Packaging V2"
// @Success 200 {object} v1.Response
// @Failure 400 {object} v1.Response
// @Failure 401 {object} v1.Response
// @Failure 404 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /product/update-packaging-v2 [put]
func (h *ProductHandler) UpdatePackagingV2(c *gin.Context) {
	var req domain.UpdatePackagingRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		handleServiceResponse(c, BadRequest, domain.InvalidRequestBodyError)
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), constants.DefaultContextTimeout)
	defer cancel()

	req.PackagingAudit = h.packagingAudit(c)

	mu := h.getProductLock(req.ProductId)
	mu.Lock()
	defer mu.Unlock()

	if err := h.service.UpdatePackagingV2(ctx, &req); err != nil {
		handleServiceResponse(c, InternalError, err)
		return
	}

	handleResponse(c, OK, "Packaging updated successfully")
}

// UpdatePackagingV3 godoc
// @Summary Revert product packaging
// @Description Revert unit_per_pack back to 1 and recalculate quantities
// @Tags products
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param data body domain.RevertPackagingRequest true "Revert Packaging"
// @Success 200 {object} v1.Response
// @Failure 400 {object} v1.Response
// @Failure 401 {object} v1.Response
// @Failure 404 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /product/revert-packaging [put]
func (h *ProductHandler) UpdatePackagingV3(c *gin.Context) {
	var req domain.RevertPackagingRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		handleServiceResponse(c, BadRequest, domain.InvalidRequestBodyError)
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), constants.DefaultContextTimeout)
	defer cancel()

	req.PackagingAudit = h.packagingAudit(c)

	mu := h.getProductLock(req.ProductId)
	mu.Lock()
	defer mu.Unlock()

	if err := h.service.UpdatePackagingV3(ctx, &req); err != nil {
		handleServiceResponse(c, InternalError, err)
		return
	}

	handleResponse(c, OK, "Packaging reverted successfully")
}

// ListStoreProducts godoc
// @Summary Get list of store products
// @Description Get store products with product info and optional search
// @Tags products
// @Security     BearerAuth
// @Accept json
// @Produce json
// @Param limit query int false "Limit"
// @Param offset query int false "Offset"
// @Param store_id query string false "Store ID"
// @Param search query string false "Search by product name"
// @Success 200 {object} v1.Response
// @Failure 400 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /product/list-store-products [post]
func (h *ProductHandler) ListStoreProducts(c *gin.Context) {
	user := h.service.GetSignedUser(c)
	if user.UserId == "" {
		handleServiceResponse(c, nil, domain.UnauthorizedError)
		return
	}

	var (
		res []struct {
			domain.StoreProduct
			ProductName string `json:"product_name"`
			UnitPerPack int    `json:"unit_per_pack"`
		}
		totalCount int64
		companyID  string
		storeID    string
		search     = c.Query("search")
	)

	// get store_id from query
	storeID = c.Query("store_id")

	// apply employee restrictions if not admin
	if !helper.IsAdmin(user) {
		if user.StoreId != "" {
			storeID = user.StoreId
		}
		companyID = user.CompanyId
	}

	// pagination
	limit, offset, err := getPaginationParams(c)
	if err != nil {
		handleServiceResponse(c, BadRequest, domain.InvalidQueryError)
		return
	}

	// build query
	query := h.db.
		Table("store_products sp").
		Select(`sp.*, p.name as product_name, p.unit_per_pack`).
		Joins("JOIN products p ON p.id = sp.product_id").
		Where("sp.pack_quantity > 0 OR sp.unit_quantity > 0")

	if storeID != "" {
		query = query.Where("sp.store_id = ?", storeID)
	}
	if companyID != "" {
		query = query.Joins("JOIN stores st ON st.id = sp.store_id").
			Where("st.company_id = ?", companyID)
	}
	if search != "" {
		query = query.Where("p.name ILIKE ?", "%"+search+"%")
	}

	// execute query
	err = query.Count(&totalCount).
		Limit(limit).Offset(offset).
		Order("sp.created_at desc").
		Scan(&res).Error
	if err != nil {
		h.log.Errorf("could not get store_products list: %v", err)
		handleServiceResponse(c, InternalError, domain.InternalServerError)
		return
	}

	result := utils.ListResponse(res, totalCount, limit, offset)

	handleResponse(c, OK, result)
}

// CreateProductPhotoAlert godoc
// @Summary Create a product photo alert
// @Description Create a new product photo alert (ml/doza noto'g'ri, ishlab chiqaruvchi noto'g'ri, rasm xato)
// @Tags products
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param body body domain.ProductPhotoAlertCreate true "Product Photo Alert Create Body"
// @Success 200 {object} v1.Response
// @Failure 400 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /product/photo-alert [post]
func (h *ProductHandler) CreateProductPhotoAlert(c *gin.Context) {
	var req domain.ProductPhotoAlertCreate
	if err := c.ShouldBindJSON(&req); err != nil {
		handleResponse(c, BadRequest, err.Error())
		return
	}

	// user_id from context
	userId, ok := c.Get("user_id")
	if !ok {
		handleResponse(c, UNAUTHORIZED, "User ID not found")
		return
	}
	req.CreatedBy = userId.(string)

	err := h.service.CreateProductPhotoAlert(&req)
	if err != nil {
		handleResponse(c, InternalError, err.Error())
		return
	}

	handleResponse(c, OK, "Product photo alert created successfully")
}

// ListProductPhotoAlert godoc
// @Summary List product photo alerts
// @Description Get a paginated list of product photo alerts
// @Tags products
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param limit query int false "Limit"
// @Param offset query int false "Offset"
// @Param status query string false "Status (pending || completed)"
// @Param category query int false "Category (1=ml/doza noto'g'ri, 2=ishlab chiqaruvchi noto'g'ri, 3=butunlay rasm xato)"
// @Param search query string false "Search"
// @Success 200 {object} v1.Response
// @Failure 400 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /product/photo-alert/list [post]
func (h *ProductHandler) ListProductPhotoAlert(c *gin.Context) {
	user := h.service.GetSignedUser(c)
	if user.UserId == "" {
		handleServiceResponse(c, nil, domain.UnauthorizedError)
		return
	}

	var params domain.ProductQueryParam
	if err := c.ShouldBindQuery(&params); err != nil {
		handleServiceResponse(c, BadRequest, domain.InvalidQueryError)
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), constants.DefaultContextTimeout)
	defer cancel()

	if !helper.IsAdmin(user) {
		params.CompanyId = user.CompanyId
		if user.StoreId != "" {
			params.StoreId = user.StoreId
		}
	}

	// pagination
	params.Limit, params.Offset = defaultLimitOffset(params.Limit, params.Offset)

	// service call
	alerts, totalCount, err := h.service.ListProductPhotoAlert(ctx, &params)
	if err != nil {
		handleServiceResponse(c, InternalError, err)
		return
	}

	result := utils.ListResponse(alerts, totalCount, params.Limit, params.Offset)

	handleResponse(c, OK, result)
}

// DeleteProductPhotoAlert godoc
// @Summary Delete product photo alert
// @Description Delete a product photo alert by ID
// @Tags products
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param id path string true "Photo Alert ID"
// @Success 200 {object} v1.Response
// @Failure 400 {object} v1.Response
// @Failure 404 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /product/photo-alert/{id} [delete]
func (h *ProductHandler) DeleteProductPhotoAlert(c *gin.Context) {
	id := c.Param("id")
	if id == "" {
		handleResponse(c, BadRequest, "id is required")
		return
	}

	err := h.service.DeleteProductPhotoAlert(id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			handleResponse(c, NotFound, "photo alert not found")
			return
		}
		handleResponse(c, InternalError, err.Error())
		return
	}

	handleResponse(c, OK, "Product photo alert deleted successfully")
}

const charset = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

func RandomString(length int) string {
	bytes := make([]byte, length)
	for i := range bytes {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(charset))))
		if err != nil {
			panic(err)
		}
		bytes[i] = charset[n.Int64()]
	}
	return string(bytes)
}

// barcode generator
// generateRandomBarcode creates a random 13-digit numeric barcode
func generateRandomBarcode(length int) string {
	// Create a new random source and generator
	source := gen.NewSource(time.Now().UnixNano())
	random := gen.New(source)

	digits := "0123456789"
	result := make([]byte, length)

	for i := 0; i < length; i++ {
		result[i] = digits[random.Intn(len(digits))]
	}
	return string(result)
}

// just product list export function
func (h *ProductHandler) productListExport(f *excelize.File, res []domain.ProductData) (*excelize.File, error) {
	sheetName := "List1"

	f.SetSheetName("Sheet1", sheetName)

	// Headerlar
	headers := []string{"Аптека", "Код", "Наименования", "Штрих-код", "Кол-во", "Срок годности", "Цена прихода", "Cумма прихода", "Цена продажа", "Сумма продажа", "Производитель", "Страна", "Макс. цена"}

	err := setExcelHeaders(f, sheetName, headers)
	if err != nil {
		h.log.Error("Failed to create style:", err)
		return nil, errors.New("failed to create style")
	}

	// Ma'lumotlarni qo'shish
	for i, product := range res {
		row := strconv.Itoa(i + 2)
		f.SetCellValue(sheetName, "A"+row, product.StoreName)
		f.SetCellValue(sheetName, "B"+row, product.MaterialCode)
		f.SetCellValue(sheetName, "C"+row, product.Name)
		f.SetCellValue(sheetName, "D"+row, product.Barcode)
		f.SetCellValue(sheetName, "E"+row, math.Round((float64(product.UnitQuantity)/float64(product.UnitPerPack))*100)/100)
		if product.ExpireDate != nil {
			f.SetCellValue(sheetName, "F"+row, product.ExpireDate.Format(time.DateOnly))
		} else {
			f.SetCellValue(sheetName, "F"+row, "N/A")
		}
		f.SetCellValue(sheetName, "G"+row, product.SupplyPrice)
		f.SetCellValue(sheetName, "H"+row, math.Round(((product.SupplyPrice/float64(product.UnitPerPack))*float64(product.UnitQuantity))*100)/100)
		f.SetCellValue(sheetName, "I"+row, product.RetailPrice)
		f.SetCellValue(sheetName, "J"+row, math.Round(((product.RetailPrice/float64(product.UnitPerPack))*float64(product.UnitQuantity))*100)/100)
		f.SetCellValue(sheetName, "K"+row, product.Manufacturer)
		f.SetCellValue(sheetName, "L"+row, product.Country)
		f.SetCellValue(sheetName, "M"+row, product.MaxPrice)
	}
	return f, nil
}

// product list export by store_id function
func (h *ProductHandler) productListExportByStoreId(f *excelize.File, res []domain.ProductData) (*excelize.File, error) {
	sheetName := "Products"
	f.SetSheetName("Sheet1", sheetName)

	// Headerlar
	headers := []string{"Код", "Наименование", "Штрих-код", "Производитель", "Кол-во", "Цена поставки", "Cумма поставки", "Цена продажи", "Cумма продажи", "Цена наценка", "Cумма наценка", "НДС", "Цена НДС", "Срок годности", "Макс. цена"}

	err := setExcelHeaders(f, sheetName, headers)
	if err != nil {
		h.log.Warn("Failed to create style: %v", err)
		return nil, errors.New("failed to create style")
	}

	// Add product infos to excel column
	for i, product := range res {
		row := strconv.Itoa(i + 2)
		f.SetCellValue(sheetName, "A"+row, product.MaterialCode)
		f.SetCellValue(sheetName, "B"+row, product.Name)
		f.SetCellValue(sheetName, "C"+row, product.Barcode)
		f.SetCellValue(sheetName, "D"+row, product.Manufacturer)
		f.SetCellValue(sheetName, "E"+row, math.Round((float64(product.UnitQuantity)/float64(product.UnitPerPack))*100)/100)
		f.SetCellValue(sheetName, "F"+row, product.SupplyPrice)
		f.SetCellValue(sheetName, "G"+row, math.Round(((product.SupplyPrice/float64(product.UnitPerPack))*float64(product.UnitQuantity))*100)/100)
		f.SetCellValue(sheetName, "H"+row, product.RetailPrice)
		f.SetCellValue(sheetName, "I"+row, math.Round(((product.RetailPrice/float64(product.UnitPerPack))*float64(product.UnitQuantity))*100)/100)
		f.SetCellValue(sheetName, "J"+row, product.RetailPrice-product.SupplyPrice)
		f.SetCellValue(sheetName, "K"+row, math.Round((((product.RetailPrice-product.SupplyPrice)/float64(product.UnitPerPack))*float64(product.UnitQuantity))*100)/100)
		f.SetCellValue(sheetName, "L"+row, 12)
		f.SetCellValue(sheetName, "M"+row, math.Round((product.RetailPrice*12)/112))
		if product.ExpireDate != nil {
			f.SetCellValue(sheetName, "N"+row, product.ExpireDate.Format("2006-01-02"))
		} else {
			f.SetCellValue(sheetName, "N"+row, "N/A")
		}
		f.SetCellValue(sheetName, "O"+row, product.MaxPrice)
	}

	return f, nil
}

// SingleProductDashboard godoc
// @Summary Get single product dashboard
// @Description Get single product dashboard
// @Tags 	products
// @Security BearerAuth
// @Accept 	json
// @Produce json
// @Param 	id path string true "product Id"
// @Param 	start_date query string false "Start date in format YYYY-MM-DD"
// @Param 	end_date query string false "End date in format YYYY-MM-DD"
// @Param 	store_id query string false "Store ID"
// @Success 200 {object} v1.Response
// @Failure 400 {object} v1.Response
// @Failure 404 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /product/{id}/dashboard [get]
func (h *ProductHandler) SingleProductDashboard(c *gin.Context) {
	id := c.Param("id")
	if id == "" {
		handleResponse(c, BadRequest, "id is required")
		return
	}

	user := h.service.GetSignedUser(c)
	if user.UserId == "" {
		handleServiceResponse(c, nil, domain.UnauthorizedError)
		return
	}

	var params domain.ProductQueryParam
	if err := c.ShouldBindQuery(&params); err != nil {
		handleServiceResponse(c, BadRequest, domain.InvalidQueryError)
		return
	}
	params.ProductId = id

	ctx, cancel := context.WithTimeout(context.Background(), constants.DefaultContextTimeout)
	defer cancel()

	// if user.StoreId != "" {
	// 	limitDate := time.Now().
	// 		AddDate(0, 0, -10).
	// 		Truncate(24 * time.Hour)

	// 	// time.Time -> domain.CustomTime
	// 	customLimitDate := domain.CustomTime(limitDate)

	// 	// start_date yuborilmagan bo'lsa default 10 kun
	// 	if params.StartDate == nil || params.StartDate.GetTime().IsZero() {
	// 		params.StartDate = &customLimitDate
	// 	} else if params.StartDate.GetTime().Before(limitDate) {
	// 		// agar start_date 10 kundan eski bo'lsa 10 kunga kesiladi
	// 		params.StartDate = &customLimitDate
	// 	}
	// }

	if !helper.IsAdmin(user) {
		params.CompanyId = user.CompanyId
		if user.StoreId != "" {
			params.StoreId = user.StoreId
		}
	}

	if user.StoreId != "" {
		limitDate := time.Now().
			AddDate(0, 0, -10).
			Truncate(24 * time.Hour)

		// time.Time -> domain.CustomTime
		customLimitDate := domain.CustomTime(limitDate)

		// start_date yuborilmagan bo'lsa default 10 kun
		if params.StartDate == nil || params.StartDate.GetTime().IsZero() {
			params.StartDate = &customLimitDate
		} else if params.StartDate.GetTime().Before(limitDate) {
			// agar start_date 10 kundan eski bo'lsa 10 kunga kesiladi
			params.StartDate = &customLimitDate
		}
	}

	// pagination
	params.Limit, params.Offset = defaultLimitOffset(params.Limit, params.Offset)

	// service call
	resp, err := h.service.GetSingleProductDashboard(ctx, &params)
	if err != nil {
		handleServiceResponse(c, InternalError, err)
		return
	}

	handleResponse(c, OK, resp)
}

// AllProductsDashboard godoc
// @Summary      Get all products dashboard
// @Description  Returns dashboard metrics (sales, imports, transfers, inventory) for every product, filtered by store/company/date
// @Tags         products
// @Security     BearerAuth
// @Accept       json
// @Produce      json
// @Param        store_id    query  string  false  "Store ID"
// @Param        company_id  query  string  false  "Company ID"
// @Param        start_date  query  string  false  "Start date (YYYY-MM-DD)"
// @Param        end_date    query  string  false  "End date (YYYY-MM-DD)"
// @Success      200  {object}  v1.Response
// @Failure      400  {object}  v1.Response
// @Failure      500  {object}  v1.Response
// @Router       /product/all-dashboard [get]
func (h *ProductHandler) AllProductsDashboard(c *gin.Context) {
	user := h.service.GetSignedUser(c)
	if user.UserId == "" {
		handleServiceResponse(c, nil, domain.UnauthorizedError)
		return
	}

	var params domain.ProductQueryParam
	if err := c.ShouldBindQuery(&params); err != nil {
		handleServiceResponse(c, BadRequest, domain.InvalidQueryError)
		return
	}

	if !helper.IsAdmin(user) {
		params.CompanyId = user.CompanyId
		if user.StoreId != "" {
			params.StoreId = user.StoreId
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute*3)
	defer cancel()

	resp, err := h.service.GetAllProductsDashboard(ctx, &params)
	if err != nil {
		handleServiceResponse(c, InternalError, err)
		return
	}

	handleResponse(c, OK, resp)
}

// ExportAllProductsDashboard godoc
// @Summary      Export all products dashboard to Excel
// @Description  Downloads an Excel file with dashboard metrics for every product
// @Tags         products
// @Security     BearerAuth
// @Produce      application/octet-stream
// @Param        store_id    query  string  false  "Store ID"
// @Param        company_id  query  string  false  "Company ID"
// @Param        start_date  query  string  false  "Start date (YYYY-MM-DD)"
// @Param        end_date    query  string  false  "End date (YYYY-MM-DD)"
// @Success      200  {file}    binary
// @Failure      400  {object}  v1.Response
// @Failure      500  {object}  v1.Response
// @Router       /product/all-dashboard-export [get]
func (h *ProductHandler) ExportAllProductsDashboard(c *gin.Context) {
	user := h.service.GetSignedUser(c)
	if user.UserId == "" {
		handleServiceResponse(c, nil, domain.UnauthorizedError)
		return
	}

	var params domain.ProductQueryParam
	if err := c.ShouldBindQuery(&params); err != nil {
		handleServiceResponse(c, BadRequest, domain.InvalidQueryError)
		return
	}

	if !helper.IsAdmin(user) {
		params.CompanyId = user.CompanyId
		if user.StoreId != "" {
			params.StoreId = user.StoreId
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute*3)
	defer cancel()

	data, err := h.service.GetAllProductsDashboard(ctx, &params)
	if err != nil {
		handleServiceResponse(c, InternalError, err)
		return
	}

	f := excelize.NewFile()
	sheet := "Dashboard"
	f.SetSheetName("Sheet1", sheet)

	headers := []string{
		"ID товара", "Наименование товара", "Количество в упаковке",
		"Остаток (шт)", "Продажи (шт)", "Продажи (сумма)",
		"Возврат продаж (шт)", "Возврат продаж (сумма)",
		"Поступление (шт)", "Поступление (сумма)",
		"Возврат на склад (шт)", "Возврат на склад (сумма)",
		"Трансфер (расход) (шт)", "Трансфер (расход) (сумма)",
		"Трансфер (приход) (шт)", "Трансфер (приход) (сумма)",
		"Инвентаризация + (шт)", "Инвентаризация + (сумма)",
		"Инвентаризация - (шт)", "Инвентаризация - (сумма)",
	}

	if err := setExcelHeaders(f, sheet, headers); err != nil {
		h.log.Errorf("excel header style error: %v", err)
		handleServiceResponse(c, nil, domain.InternalServerError)
		return
	}

	cols := []string{
		"A", "B", "C", "D", "E", "F", "G", "H", "I", "J",
		"K", "L", "M", "N", "O", "P", "Q", "R", "S", "T",
	}

	for i, item := range data {
		row := strconv.Itoa(i + 2)
		values := []any{
			item.ProductId, item.ProductName, item.UnitPerPack,
			item.UnitQuantity, item.SaleCount, item.SaleAmount,
			item.ReturnSaleCount, item.ReturnSaleAmount,
			item.ImportCount, item.ImportAmount,
			item.ReturnToSkladCount, item.ReturnToSkladAmount,
			item.TransferOutCount, item.TransferOutAmount,
			item.TransferInCount, item.TransferInAmount,
			item.InventoryPlusCount, item.InventoryPlusAmount,
			item.InventoryMinusCount, item.InventoryMinusAmount,
		}
		for j, val := range values {
			f.SetCellValue(sheet, cols[j]+row, val)
		}
	}

	saveExcelToUploads(c, f, *h.log, "all-products-dashboard")
}

// Get godoc
// @Summary Get a product
// @Description Get a product from the request body
// @Tags products
// @Security     BearerAuth
// @Accept json
// @Produce json
// @Param limit  query int false "Limit"
// @Param offset query int false "Offset"
// @Param search query string false "Search"
// @Param store_id query string false "store_id"
// @Success 200 {object} v1.Response
// @Failure 400 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /product/movement-units [GET]
func (h *ProductHandler) GetMovementUnits(c *gin.Context) {
	user := h.service.GetSignedUser(c)
	if user.UserId == "" {
		handleServiceResponse(c, nil, domain.UnauthorizedError)
		return
	}

	var params domain.ProductQueryParam
	if err := c.ShouldBindQuery(&params); err != nil {
		handleServiceResponse(c, BadRequest, domain.InvalidQueryError)
		return
	}

	if !helper.IsAdmin(user) {
		if user.StoreId != "" {
			params.StoreId = user.StoreId
		}
		params.CompanyId = user.CompanyId
	}

	// Pagination parameters
	params.Limit, params.Offset = defaultLimitOffset(params.Limit, params.Offset)

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute*2)
	defer cancel()

	res, err := h.service.GetProductMovementUnits(ctx, &params)
	if err != nil {
		handleServiceResponse(c, nil, err)
		return
	}

	handleResponse(c, OK, res)
}

// Get godoc
// @Summary Get a product
// @Description Get a product from the request body
// @Tags products
// @Security     BearerAuth
// @Accept json
// @Produce json
// @Param limit  query int false "Limit"
// @Param offset query int false "Offset"
// @Param search query string false "Search"
// @Param store_id query string false "store_id"
// @Success 200 {object} v1.Response
// @Failure 400 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /product/movement-units-export [GET]
func (h *ProductHandler) ExportMovementUnits(c *gin.Context) {
	user := h.service.GetSignedUser(c)
	if user.UserId == "" {
		handleServiceResponse(c, nil, domain.UnauthorizedError)
		return
	}

	var params domain.ProductQueryParam
	if err := c.ShouldBindQuery(&params); err != nil {
		handleServiceResponse(c, BadRequest, domain.InvalidQueryError)
		return
	}

	if !helper.IsAdmin(user) {
		if user.StoreId != "" {
			params.StoreId = user.StoreId
		}
		params.CompanyId = user.CompanyId
	}

	// Pagination parameters
	params.Limit, params.Offset = defaultLimitOffset(params.Limit, params.Offset)

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute*2)
	defer cancel()

	res, err := h.service.GetProductMovementUnits(ctx, &params)
	if err != nil {
		handleServiceResponse(c, nil, err)
		return
	}

	// Create excel file
	f := excelize.NewFile()

	sheetName := "List1"

	f.SetSheetName("Sheet1", sheetName)

	// Headerlar
	headers := []string{
		"Товары ID", "По-Импорт-ID", "Наименования", "№",
		"Остаток", "Импорт Кол-во", "Продано Кол-во",
		"Возврат От клиент Кол-во", "Возврат склад Кол-во",
		"Трансфер-In", "Трансфер-Out",
		"Инвентаризация +", "Инвентаризация -",
		"Посл. инв. Тек. кол-во (упак)", "Посл. инв. Факт. кол-во (упак)",
		"Фиксированное Кол-во", "Разница",
		"Разница нет", "Инвер Спросил", "В аптеке есть", "В аптеке нет проблем",
		"Разница прогр. и потерян.", "Кол-во из-за программы",
		"Сумма", "Розн. Сумма", "Инв. разница сумма"}

	err = setExcelHeaders(f, sheetName, headers)
	if err != nil {
		h.log.Errorf("Failed to create style: %v", err)
		handleServiceResponse(c, nil, domain.InternalServerError)
		return
	}

	// Ma'lumotlarni qo'shish
	for i, product := range res {
		row := strconv.Itoa(i + 2)
		f.SetCellValue(sheetName, "A"+row, product.ProductId)
		f.SetCellValue(sheetName, "B"+row, product.StoreProductId)
		f.SetCellValue(sheetName, "C"+row, product.Name)
		f.SetCellValue(sheetName, "D"+row, product.UnitPerPack)
		f.SetCellValue(sheetName, "E"+row, product.UnitQuantity)
		f.SetCellValue(sheetName, "F"+row, product.ImportQuantity)
		f.SetCellValue(sheetName, "G"+row, product.SoldQuantity)
		f.SetCellValue(sheetName, "H"+row, product.ReturnedQuantity)
		f.SetCellValue(sheetName, "I"+row, product.VozvratQuantity)
		f.SetCellValue(sheetName, "J"+row, product.TransferInQuantity)
		f.SetCellValue(sheetName, "K"+row, product.TransferOutQuantity)
		f.SetCellValue(sheetName, "L"+row, product.InventoryPlusCount)
		f.SetCellValue(sheetName, "M"+row, product.InventoryMinusCount)
		f.SetCellValue(sheetName, "N"+row, product.LastInvCurrentQuantity)
		f.SetCellValue(sheetName, "O"+row, product.LastInvFactQuantity)
		f.SetCellValue(sheetName, "P"+row, product.CorrectQuantity)
		f.SetCellValue(sheetName, "Q"+row, product.Diff)
		f.SetCellFormula(sheetName, "R"+row, "OR(P"+row+"=Q"+row+",Q"+row+"=0)")
		f.SetCellFormula(sheetName, "S"+row, "N"+row+"*D"+row)
		f.SetCellFormula(sheetName, "T"+row, "O"+row+"*D"+row)
		f.SetCellFormula(sheetName, "U"+row, "OR(T"+row+"=S"+row+",T"+row+">S"+row+")")
		f.SetCellFormula(sheetName, "V"+row, "S"+row+"-T"+row+"+Q"+row)
		f.SetCellFormula(sheetName, "W"+row, "S"+row+"-T"+row+"-V"+row)
		f.SetCellValue(sheetName, "X"+row, product.LastInvRetailPrice)
		f.SetCellFormula(sheetName, "Y"+row, "W"+row+"*X"+row)
		f.SetCellValue(sheetName, "Z"+row, product.LastInvDifferenceSum)
	}

	saveExcelToUploads(c, f, *h.log, "product-full-movements")
}

// GetMovementUnitsByDate godoc
// @Summary Get product movement units filtered by date range
// @Tags products
// @Security BearerAuth
// @Produce json
// @Param store_id  query string false "store_id"
// @Param from_date query string false "from_date (RFC3339 e.g. 2026-01-01T00:00:00+05:00)"
// @Param to_date   query string false "to_date   (RFC3339 e.g. 2026-01-31T23:59:59+05:00)"
// @Param limit     query int    false "Limit"
// @Param offset    query int    false "Offset"
// @Success 200 {object} v1.Response
// @Failure 400 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /product/movement-units-by-date [GET]
func (h *ProductHandler) GetMovementUnitsByDate(c *gin.Context) {
	user := h.service.GetSignedUser(c)
	if user.UserId == "" {
		handleServiceResponse(c, nil, domain.UnauthorizedError)
		return
	}

	var params domain.MovementUnitsByDateParam
	if err := c.ShouldBindQuery(&params); err != nil {
		handleServiceResponse(c, BadRequest, domain.InvalidQueryError)
		return
	}

	if !helper.IsAdmin(user) {
		if user.StoreId != "" {
			params.StoreId = user.StoreId
		}
		params.CompanyId = user.CompanyId
	}

	params.Limit, params.Offset = defaultLimitOffset(params.Limit, params.Offset)

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute*2)
	defer cancel()

	res, err := h.service.GetProductMovementUnitsByDate(ctx, &params)
	if err != nil {
		handleServiceResponse(c, nil, err)
		return
	}

	handleResponse(c, OK, res)
}



// ExportMovementUnitsByProductId godoc
// @Summary Export product movement units across all stores by product_id to Excel
// @Tags products
// @Security BearerAuth
// @Produce octet-stream
// @Param product_id query string true "product_id"
// @Success 200
// @Failure 400 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /product/movement-units-by-product-export [GET]
func (h *ProductHandler) ExportMovementUnitsByProductId(c *gin.Context) {
  user := h.service.GetSignedUser(c)
  if user.UserId == "" {
    handleServiceResponse(c, nil, domain.UnauthorizedError)
    return
  }

  productId := c.Query("product_id")
  if productId == "" {
    handleServiceResponse(c, BadRequest, domain.InvalidQueryError)
    return
  }

  ctx, cancel := context.WithTimeout(context.Background(), time.Minute*2)
  defer cancel()

  res, err := h.service.GetMovementUnitsByProductId(ctx, productId)
  if err != nil {
    handleServiceResponse(c, nil, err)
    return
  }

  f := excelize.NewFile()
  sheetName := "List1"
  f.SetSheetName("Sheet1", sheetName)

  headers := []string{
    "Apteka", "Товары ID", "Наименования", "№",
    "Остаток", "Импорт Кол-во", "Продано Кол-во",
    "Возврат От клиент Кол-во", "Возврат склад Кол-во",
    "Трансфер-In", "Трансфер-Out",
    "Инвентаризация +", "Инвентаризация -",
    "Посл. инв. Тек. кол-во (упак)", "Посл. инв. Факт. кол-во (упак)",
    "Фиксированное Кол-во", "Разница",
    "Разница нет", "Инвер Спросил", "В аптеке есть", "В аптеке нет проблем",
    "Разница прогр. и потерян.", "Кол-во из-за программы",
    "Сумма", "Розн. Сумма", "Инв. разница сумма",
  }

  err = setExcelHeaders(f, sheetName, headers)
  if err != nil {
    h.log.Errorf("Failed to create style: %v", err)
    handleServiceResponse(c, nil, domain.InternalServerError)
    return
  }

  for i, product := range res {
    row := strconv.Itoa(i + 2)
    f.SetCellValue(sheetName, "A"+row, product.StoreName)
    f.SetCellValue(sheetName, "B"+row, product.ProductId)
    f.SetCellValue(sheetName, "C"+row, product.Name)
    f.SetCellValue(sheetName, "D"+row, product.UnitPerPack)
    f.SetCellValue(sheetName, "E"+row, product.UnitQuantity)
    f.SetCellValue(sheetName, "F"+row, product.ImportQuantity)
    f.SetCellValue(sheetName, "G"+row, product.SoldQuantity)
    f.SetCellValue(sheetName, "H"+row, product.ReturnedQuantity)
    f.SetCellValue(sheetName, "I"+row, product.VozvratQuantity)
    f.SetCellValue(sheetName, "J"+row, product.TransferInQuantity)
    f.SetCellValue(sheetName, "K"+row, product.TransferOutQuantity)
    f.SetCellValue(sheetName, "L"+row, product.InventoryPlusCount)
    f.SetCellValue(sheetName, "M"+row, product.InventoryMinusCount)
    f.SetCellValue(sheetName, "N"+row, product.LastInvCurrentQuantity)
    f.SetCellValue(sheetName, "O"+row, product.LastInvFactQuantity)
    f.SetCellValue(sheetName, "P"+row, product.CorrectQuantity)
    f.SetCellValue(sheetName, "Q"+row, product.Diff)
    f.SetCellFormula(sheetName, "R"+row, "OR(P"+row+"=Q"+row+",Q"+row+"=0)")
    f.SetCellFormula(sheetName, "S"+row, "N"+row+"*D"+row)
    f.SetCellFormula(sheetName, "T"+row, "O"+row+"*D"+row)
    f.SetCellFormula(sheetName, "U"+row, "OR(T"+row+"=S"+row+",T"+row+">S"+row+")")
    f.SetCellFormula(sheetName, "V"+row, "S"+row+"-T"+row+"+Q"+row)
    f.SetCellFormula(sheetName, "W"+row, "S"+row+"-T"+row+"-V"+row)
    f.SetCellValue(sheetName, "X"+row, product.LastInvRetailPrice)
    f.SetCellFormula(sheetName, "Y"+row, "W"+row+"*X"+row)
    f.SetCellValue(sheetName, "Z"+row, product.LastInvDifferenceSum)
  }

  saveExcelToUploads(c, f, *h.log, "product-movement-by-store")
}


// ExportMovementUnitsByDate godoc
// @Summary Export product movement units by date range to Excel
// @Tags products
// @Security BearerAuth
// @Produce json
// @Param store_id  query string false "store_id"
// @Param from_date query string false "from_date (RFC3339 e.g. 2026-01-01T00:00:00+05:00)"
// @Param to_date   query string false "to_date   (RFC3339 e.g. 2026-01-31T23:59:59+05:00)"
// @Param limit     query int    false "Limit"
// @Param offset    query int    false "Offset"
// @Success 200 {object} v1.Response
// @Failure 400 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /product/movement-units-by-date-export [GET]
func (h *ProductHandler) ExportMovementUnitsByDate(c *gin.Context) {
	user := h.service.GetSignedUser(c)
	if user.UserId == "" {
		handleServiceResponse(c, nil, domain.UnauthorizedError)
		return
	}

	var params domain.MovementUnitsByDateParam
	if err := c.ShouldBindQuery(&params); err != nil {
		handleServiceResponse(c, BadRequest, domain.InvalidQueryError)
		return
	}

	if !helper.IsAdmin(user) {
		if user.StoreId != "" {
			params.StoreId = user.StoreId
		}
		params.CompanyId = user.CompanyId
	}

	params.Limit, params.Offset = defaultLimitOffset(params.Limit, params.Offset)

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute*2)
	defer cancel()

	res, err := h.service.GetProductMovementUnitsByDate(ctx, &params)
	if err != nil {
		handleServiceResponse(c, nil, err)
		return
	}

	f := excelize.NewFile()
	sheetName := "List1"
	f.SetSheetName("Sheet1", sheetName)

	headers := []string{
		"Товары ID", "По-Импорт-ID", "Наименования", "№",
		"Остаток", "Импорт Кол-во", "Продано Кол-во",
		"Возврат От клиент Кол-во", "Возврат склад Кол-во",
		"Трансфер-In", "Трансфер-Out", "Фиксированное Кол-во", "Разница"}

	err = setExcelHeaders(f, sheetName, headers)
	if err != nil {
		h.log.Errorf("Failed to create style: %v", err)
		handleServiceResponse(c, nil, domain.InternalServerError)
		return
	}

	for i, product := range res {
		row := strconv.Itoa(i + 2)
		f.SetCellValue(sheetName, "A"+row, product.ProductId)
		f.SetCellValue(sheetName, "B"+row, product.StoreProductId)
		f.SetCellValue(sheetName, "C"+row, product.Name)
		f.SetCellValue(sheetName, "D"+row, product.UnitPerPack)
		f.SetCellValue(sheetName, "E"+row, product.UnitQuantity)
		f.SetCellValue(sheetName, "F"+row, product.ImportQuantity)
		f.SetCellValue(sheetName, "G"+row, product.SoldQuantity)
		f.SetCellValue(sheetName, "H"+row, product.ReturnedQuantity)
		f.SetCellValue(sheetName, "I"+row, product.VozvratQuantity)
		f.SetCellValue(sheetName, "J"+row, product.TransferInQuantity)
		f.SetCellValue(sheetName, "K"+row, product.TransferOutQuantity)
		f.SetCellValue(sheetName, "L"+row, product.CorrectQuantity)
		f.SetCellValue(sheetName, "M"+row, product.Diff)
	}

	saveExcelToUploads(c, f, *h.log, "product-full-movements-by-date")
}

// GetMovementUnitsBeforeFirstInventory godoc
// @Summary Get product movement units before the first inventory for a store
// @Tags products
// @Security BearerAuth
// @Produce json
// @Param store_id query string true "store_id"
// @Param limit    query int    false "Limit"
// @Param offset   query int    false "Offset"
// @Success 200 {object} v1.Response
// @Failure 400 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /product/movement-units-before-first-inventory [GET]
func (h *ProductHandler) GetMovementUnitsBeforeFirstInventory(c *gin.Context) {
	user := h.service.GetSignedUser(c)
	if user.UserId == "" {
		handleServiceResponse(c, nil, domain.UnauthorizedError)
		return
	}

	var params domain.ProductQueryParam
	if err := c.ShouldBindQuery(&params); err != nil {
		handleServiceResponse(c, BadRequest, domain.InvalidQueryError)
		return
	}

	if !helper.IsAdmin(user) {
		if user.StoreId != "" {
			params.StoreId = user.StoreId
		}
		params.CompanyId = user.CompanyId
	}

	params.Limit, params.Offset = defaultLimitOffset(params.Limit, params.Offset)

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute*2)
	defer cancel()

	res, err := h.service.GetMovementUnitsBeforeFirstInventory(ctx, &params)
	if err != nil {
		handleServiceResponse(c, nil, err)
		return
	}

	handleResponse(c, OK, res)
}

// ExportMovementUnitsBeforeFirstInventory godoc
// @Summary Export product movement units before the first inventory for a store
// @Tags products
// @Security BearerAuth
// @Produce json
// @Param store_id query string true "store_id"
// @Param limit    query int    false "Limit"
// @Param offset   query int    false "Offset"
// @Success 200 {object} v1.Response
// @Failure 400 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /product/movement-units-before-first-inventory-export [GET]
func (h *ProductHandler) ExportMovementUnitsBeforeFirstInventory(c *gin.Context) {
	user := h.service.GetSignedUser(c)
	if user.UserId == "" {
		handleServiceResponse(c, nil, domain.UnauthorizedError)
		return
	}

	var params domain.ProductQueryParam
	if err := c.ShouldBindQuery(&params); err != nil {
		handleServiceResponse(c, BadRequest, domain.InvalidQueryError)
		return
	}

	if !helper.IsAdmin(user) {
		if user.StoreId != "" {
			params.StoreId = user.StoreId
		}
		params.CompanyId = user.CompanyId
	}

	params.Limit, params.Offset = defaultLimitOffset(params.Limit, params.Offset)

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute*2)
	defer cancel()

	res, err := h.service.GetMovementUnitsBeforeFirstInventory(ctx, &params)
	if err != nil {
		handleServiceResponse(c, nil, err)
		return
	}

	f := excelize.NewFile()
	sheetName := "List1"
	f.SetSheetName("Sheet1", sheetName)

	headers := []string{
		"Товары ID", "По-Импорт-ID", "Наименования", "№",
		"Остаток", "Импорт Кол-во", "Продано Кол-во",
		"Возврат От клиент Кол-во", "Возврат склад Кол-во",
		"Трансфер-In", "Трансфер-Out",
		"Инвентаризация +", "Инвентаризация -",
		"Посл. инв. Тек. кол-во (упак)", "Посл. инв. Факт. кол-во (упак)",
		"Фиксированное Кол-во", "Разница",
		"Разница нет", "Инвер Спросил", "В аптеке есть", "В аптеке нет проблем",
		"Разница прогр. и потерян.", "Кол-во из-за программы",
		"Сумма", "Розн. Сумма", "Инв. разница сумма"}

	err = setExcelHeaders(f, sheetName, headers)
	if err != nil {
		h.log.Errorf("Failed to create style: %v", err)
		handleServiceResponse(c, nil, domain.InternalServerError)
		return
	}

	for i, product := range res {
		row := strconv.Itoa(i + 2)
		f.SetCellValue(sheetName, "A"+row, product.ProductId)
		f.SetCellValue(sheetName, "B"+row, product.StoreProductId)
		f.SetCellValue(sheetName, "C"+row, product.Name)
		f.SetCellValue(sheetName, "D"+row, product.UnitPerPack)
		f.SetCellValue(sheetName, "E"+row, product.UnitQuantity)
		f.SetCellValue(sheetName, "F"+row, product.ImportQuantity)
		f.SetCellValue(sheetName, "G"+row, product.SoldQuantity)
		f.SetCellValue(sheetName, "H"+row, product.ReturnedQuantity)
		f.SetCellValue(sheetName, "I"+row, product.VozvratQuantity)
		f.SetCellValue(sheetName, "J"+row, product.TransferInQuantity)
		f.SetCellValue(sheetName, "K"+row, product.TransferOutQuantity)
		f.SetCellValue(sheetName, "L"+row, product.InventoryPlusCount)
		f.SetCellValue(sheetName, "M"+row, product.InventoryMinusCount)
		f.SetCellValue(sheetName, "N"+row, product.LastInvCurrentQuantity)
		f.SetCellValue(sheetName, "O"+row, product.LastInvFactQuantity)
		f.SetCellValue(sheetName, "P"+row, product.CorrectQuantity)
		f.SetCellValue(sheetName, "Q"+row, product.Diff)
		f.SetCellFormula(sheetName, "R"+row, "OR(P"+row+"=Q"+row+",Q"+row+"=0)")
		f.SetCellFormula(sheetName, "S"+row, "N"+row+"*D"+row)
		f.SetCellFormula(sheetName, "T"+row, "O"+row+"*D"+row)
		f.SetCellFormula(sheetName, "U"+row, "OR(T"+row+"=S"+row+",T"+row+">S"+row+")")
		f.SetCellFormula(sheetName, "V"+row, "S"+row+"-T"+row+"+Q"+row)
		f.SetCellFormula(sheetName, "W"+row, "S"+row+"-T"+row+"-V"+row)
		f.SetCellValue(sheetName, "X"+row, product.LastInvRetailPrice)
		f.SetCellFormula(sheetName, "Y"+row, "W"+row+"*X"+row)
		f.SetCellValue(sheetName, "Z"+row, product.LastInvDifferenceSum)
	}

	saveExcelToUploads(c, f, *h.log, "movement-units-before-first-inventory")
}

// GetMovementUnitsAfterLastInventory godoc
// @Summary Get movement units after the last inventory
// @Description Do'konning oxirgi inventarizatsiyasidan keyingi harakatlar bo'yicha hisob-kitob.
// @Description Oxirgi inventarizatsiyada har bir product_id uchun kiritilgan scanned_count
// @Description boshlang'ich import sifatida olinadi, undan oldingi harakatlar hisobga olinmaydi.
// @Tags products
// @Security     BearerAuth
// @Accept json
// @Produce json
// @Param limit  query int false "Limit"
// @Param offset query int false "Offset"
// @Param store_id query string false "store_id"
// @Success 200 {object} v1.Response
// @Failure 400 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /product/movement-units-after-last-inventory [GET]
func (h *ProductHandler) GetMovementUnitsAfterLastInventory(c *gin.Context) {
	user := h.service.GetSignedUser(c)
	if user.UserId == "" {
		handleServiceResponse(c, nil, domain.UnauthorizedError)
		return
	}

	var params domain.ProductQueryParam
	if err := c.ShouldBindQuery(&params); err != nil {
		handleServiceResponse(c, BadRequest, domain.InvalidQueryError)
		return
	}

	if !helper.IsAdmin(user) {
		if user.StoreId != "" {
			params.StoreId = user.StoreId
		}
		params.CompanyId = user.CompanyId
	}

	// Pagination parameters
	params.Limit, params.Offset = defaultLimitOffset(params.Limit, params.Offset)

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute*2)
	defer cancel()

	res, err := h.service.GetMovementUnitsAfterLastInventory(ctx, &params)
	if err != nil {
		handleServiceResponse(c, nil, err)
		return
	}

	handleResponse(c, OK, res)
}

// ExportMovementUnitsAfterLastInventory godoc
// @Summary Export movement units after the last inventory
// @Description Do'konning oxirgi inventarizatsiyasidan keyingi hisob-kitobni excelga yuklab beradi
// @Tags products
// @Security     BearerAuth
// @Accept json
// @Produce json
// @Param limit  query int false "Limit"
// @Param offset query int false "Offset"
// @Param store_id query string false "store_id"
// @Success 200 {object} v1.Response
// @Failure 400 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /product/movement-units-after-last-inventory-export [GET]
func (h *ProductHandler) ExportMovementUnitsAfterLastInventory(c *gin.Context) {
	user := h.service.GetSignedUser(c)
	if user.UserId == "" {
		handleServiceResponse(c, nil, domain.UnauthorizedError)
		return
	}

	var params domain.ProductQueryParam
	if err := c.ShouldBindQuery(&params); err != nil {
		handleServiceResponse(c, BadRequest, domain.InvalidQueryError)
		return
	}

	if !helper.IsAdmin(user) {
		if user.StoreId != "" {
			params.StoreId = user.StoreId
		}
		params.CompanyId = user.CompanyId
	}

	// Pagination parameters
	params.Limit, params.Offset = defaultLimitOffset(params.Limit, params.Offset)

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute*2)
	defer cancel()

	res, err := h.service.GetMovementUnitsAfterLastInventory(ctx, &params)
	if err != nil {
		handleServiceResponse(c, nil, err)
		return
	}

	// Create excel file
	f := excelize.NewFile()

	sheetName := "List1"

	f.SetSheetName("Sheet1", sheetName)

	// Headerlar
	headers := []string{
		"Товары ID", "По-Импорт-ID", "Наименования", "№",
		"Остаток", "Импорт Кол-во", "Продано Кол-во",
		"Возврат От клиент Кол-во", "Возврат склад Кол-во",
		"Трансфер-In", "Трансфер-Out",
		"Инвентаризация +", "Инвентаризация -",
		"Посл. инв. Тек. кол-во (упак)", "Посл. инв. Факт. кол-во (упак)",
		"Фиксированное Кол-во", "Разница",
		"Разница нет", "Инвер Спросил", "В аптеке есть", "В аптеке нет проблем",
		"Разница прогр. и потерян.", "Кол-во из-за программы",
		"Сумма", "Розн. Сумма", "Инв. разница сумма"}

	err = setExcelHeaders(f, sheetName, headers)
	if err != nil {
		h.log.Errorf("Failed to create style: %v", err)
		handleServiceResponse(c, nil, domain.InternalServerError)
		return
	}

	// Ma'lumotlarni qo'shish
	for i, product := range res {
		row := strconv.Itoa(i + 2)
		f.SetCellValue(sheetName, "A"+row, product.ProductId)
		f.SetCellValue(sheetName, "B"+row, product.StoreProductId)
		f.SetCellValue(sheetName, "C"+row, product.Name)
		f.SetCellValue(sheetName, "D"+row, product.UnitPerPack)
		f.SetCellValue(sheetName, "E"+row, product.UnitQuantity)
		f.SetCellValue(sheetName, "F"+row, product.ImportQuantity)
		f.SetCellValue(sheetName, "G"+row, product.SoldQuantity)
		f.SetCellValue(sheetName, "H"+row, product.ReturnedQuantity)
		f.SetCellValue(sheetName, "I"+row, product.VozvratQuantity)
		f.SetCellValue(sheetName, "J"+row, product.TransferInQuantity)
		f.SetCellValue(sheetName, "K"+row, product.TransferOutQuantity)
		f.SetCellValue(sheetName, "L"+row, product.InventoryPlusCount)
		f.SetCellValue(sheetName, "M"+row, product.InventoryMinusCount)
		f.SetCellValue(sheetName, "N"+row, product.LastInvCurrentQuantity)
		f.SetCellValue(sheetName, "O"+row, product.LastInvFactQuantity)
		f.SetCellValue(sheetName, "P"+row, product.CorrectQuantity)
		f.SetCellValue(sheetName, "Q"+row, product.Diff)
		f.SetCellFormula(sheetName, "R"+row, "OR(P"+row+"=Q"+row+",Q"+row+"=0)")
		f.SetCellFormula(sheetName, "S"+row, "N"+row+"*D"+row)
		f.SetCellFormula(sheetName, "T"+row, "O"+row+"*D"+row)
		f.SetCellFormula(sheetName, "U"+row, "OR(T"+row+"=S"+row+",T"+row+">S"+row+")")
		f.SetCellFormula(sheetName, "V"+row, "S"+row+"-T"+row+"+Q"+row)
		f.SetCellFormula(sheetName, "W"+row, "S"+row+"-T"+row+"-V"+row)
		f.SetCellValue(sheetName, "X"+row, product.LastInvRetailPrice)
		f.SetCellFormula(sheetName, "Y"+row, "W"+row+"*X"+row)
		f.SetCellValue(sheetName, "Z"+row, product.LastInvDifferenceSum)
	}

	saveExcelToUploads(c, f, *h.log, "movement-units-after-last-inventory")
}

// bindInventoryMovementParams inventory-movements endpointlari uchun umumiy query params va huquq tekshiruvi
func (h *ProductHandler) bindInventoryMovementParams(c *gin.Context, user *domain.EmployeeClaims) (*domain.InventoryMovementParam, bool) {
	var params domain.InventoryMovementParam
	if err := c.ShouldBindQuery(&params); err != nil {
		handleServiceResponse(c, nil, domain.InvalidQueryError)
		return nil, false
	}

	if err := uuid.Validate(params.InventoryId); err != nil {
		handleServiceResponse(c, nil, domain.InvalidQueryError)
		return nil, false
	}

	if params.Limit < 0 || params.Offset < 0 {
		handleServiceResponse(c, nil, domain.InvalidQueryError)
		return nil, false
	}

	if !helper.IsAdmin(user) {
		if user.StoreId != "" {
			params.StoreId = user.StoreId
		}
		params.CompanyId = user.CompanyId
	}

	return &params, true
}

// GetInventoryMovements godoc
// @Summary Get product movements before an inventory
// @Description Inventory'dagi har bir product uchun inventory yaratilgan vaqtgacha (imports.created_at) bo'lgan
// @Description harakatlar yig'indisi (import, sotuv, mijoz qaytarishi, transfer kirim/chiqim, vozvrat, oldingi inventory'lar),
// @Description hisoblangan qoldiq va inventory natijasi bilan farq. Barcha miqdorlar dona (unit).
// @Description difference = scanned_count - calculated_quantity; untracked_quantity = received_count - calculated_quantity.
// @Description inventory.received_sum / scanned_sum / shortage_sum / surplus_sum - partiyalarning retail_price_vat narxi bilan summalar.
// @Tags products
// @Security BearerAuth
// @Produce json
// @Param inventory_id query string true "Inventory ID"
// @Param search query string false "Search by product name, barcode or material code"
// @Param only_diff query bool false "Only counted products where scanned_count != calculated_quantity"
// @Param limit query int false "Limit"
// @Param offset query int false "Offset"
// @Success 200 {object} v1.Response
// @Failure 400 {object} v1.Response
// @Failure 403 {object} v1.Response
// @Failure 404 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /product/inventory-movements [GET]
func (h *ProductHandler) GetInventoryMovements(c *gin.Context) {
	user := h.service.GetSignedUser(c)
	if user.UserId == "" {
		handleServiceResponse(c, nil, domain.UnauthorizedError)
		return
	}

	params, ok := h.bindInventoryMovementParams(c, user)
	if !ok {
		return
	}

	params.Limit, params.Offset = defaultLimitOffset(params.Limit, params.Offset)

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute*2)
	defer cancel()

	header, items, totalCount, err := h.service.GetInventoryMovements(ctx, params)
	if err != nil {
		handleServiceResponse(c, nil, err)
		return
	}

	result := utils.ListResponse(items, totalCount, params.Limit, params.Offset)
	result["inventory"] = header

	handleResponse(c, OK, result)
}

// GetInventoryMovementHistory godoc
// @Summary Get product movement history before an inventory
// @Description Bitta product bo'yicha inventory yaratilgan vaqtgacha bo'lgan harakatlar hujjatma-hujjat.
// @Description quantity ishorali (kirim +, chiqim -), balance - shu hujjatdan keyingi hisoblangan qoldiq (dona).
// @Description balance har doim butun tarix bo'yicha hisoblanadi, type filtri faqat ko'rsatiladigan qatorlarni kamaytiradi.
// @Tags products
// @Security BearerAuth
// @Produce json
// @Param inventory_id query string true "Inventory ID"
// @Param product_id query string true "Product ID"
// @Param type query string false "import || sale || client_return || transfer_in || transfer_out || vozvrat || inventory"
// @Param order query string false "asc (default) || desc"
// @Param limit query int false "Limit"
// @Param offset query int false "Offset"
// @Success 200 {object} v1.Response
// @Failure 400 {object} v1.Response
// @Failure 403 {object} v1.Response
// @Failure 404 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /product/inventory-movements/history [GET]
func (h *ProductHandler) GetInventoryMovementHistory(c *gin.Context) {
	user := h.service.GetSignedUser(c)
	if user.UserId == "" {
		handleServiceResponse(c, nil, domain.UnauthorizedError)
		return
	}

	params, ok := h.bindInventoryMovementParams(c, user)
	if !ok {
		return
	}

	if err := uuid.Validate(params.ProductId); err != nil {
		handleServiceResponse(c, nil, domain.InvalidQueryError)
		return
	}

	params.Limit, params.Offset = defaultLimitOffset(params.Limit, params.Offset)

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute*2)
	defer cancel()

	header, product, history, totalCount, err := h.service.GetInventoryMovementHistory(ctx, params)
	if err != nil {
		handleServiceResponse(c, nil, err)
		return
	}

	result := utils.ListResponse(history, totalCount, params.Limit, params.Offset)
	result["inventory"] = header
	result["product"] = product

	handleResponse(c, OK, result)
}

// ExportInventoryMovements godoc
// @Summary Export product movements before an inventory to Excel
// @Description GetInventoryMovements natijasini barcha productlar bilan excelga yuklaydi
// @Tags products
// @Security BearerAuth
// @Produce json
// @Param inventory_id query string true "Inventory ID"
// @Param search query string false "Search by product name, barcode or material code"
// @Param only_diff query bool false "Only counted products where scanned_count != calculated_quantity"
// @Success 200 {object} v1.Response
// @Failure 400 {object} v1.Response
// @Failure 403 {object} v1.Response
// @Failure 404 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /product/inventory-movements-export [GET]
func (h *ProductHandler) ExportInventoryMovements(c *gin.Context) {
	user := h.service.GetSignedUser(c)
	if user.UserId == "" {
		handleServiceResponse(c, nil, domain.UnauthorizedError)
		return
	}

	params, ok := h.bindInventoryMovementParams(c, user)
	if !ok {
		return
	}

	// export hamma productlarni oladi
	params.Limit, params.Offset = 0, 0

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute*3)
	defer cancel()

	_, items, _, err := h.service.GetInventoryMovements(ctx, params)
	if err != nil {
		handleServiceResponse(c, nil, err)
		return
	}

	f := excelize.NewFile()
	sheetName := "List1"
	f.SetSheetName("Sheet1", sheetName)

	headers := []string{
		"Товары ID", "Код", "Наименования", "Штрихкод", "№",
		"Тек. кол-во (шт)", "Факт. кол-во (шт)", "Разница инв. (шт)",
		"Розн. цена (упак)", "Тек. сумма", "Факт. сумма", "Разница инв. сумма",
		"Недостача (шт)", "Недостача сумма", "Излишек (шт)", "Излишек сумма",
		"Импорт Кол-во", "Продано Кол-во", "Возврат От клиент Кол-во",
		"Трансфер-In", "Трансфер-Out", "Возврат склад Кол-во",
		"Инвентаризация +", "Инвентаризация -",
		"Расчетный остаток", "Разница (факт - расчет)", "Неучтенное (тек - расчет)",
		"Остаток после инв.", "Первое движение", "Последнее движение",
	}

	if err = setExcelHeaders(f, sheetName, headers); err != nil {
		h.log.Errorf("Failed to create style: %v", err)
		handleServiceResponse(c, nil, domain.InternalServerError)
		return
	}

	// nil qiymatlar (sanalmagan product, confirm bo'lmagan inventory, harakati yo'q product) bo'sh katak bo'ladi
	optionalFloat := func(v *float64) any {
		if v == nil {
			return nil
		}
		return *v
	}
	tashkent := time.FixedZone("Asia/Tashkent", 5*60*60)
	optionalTime := func(v *time.Time) any {
		if v == nil {
			return nil
		}
		return v.In(tashkent).Format("2006-01-02 15:04:05")
	}

	for i, item := range items {
		values := []any{
			item.ProductId, item.MaterialCode, item.Name, item.Barcode, item.UnitPerPack,
			item.Inventory.ReceivedCount, item.Inventory.ScannedCount, optionalFloat(item.Inventory.Difference),
			item.Inventory.RetailPrice, item.Inventory.ReceivedSum, item.Inventory.ScannedSum, optionalFloat(item.Inventory.DifferenceSum),
			item.Inventory.ShortageCount, item.Inventory.ShortageSum, item.Inventory.SurplusCount, item.Inventory.SurplusSum,
			item.Movements.ImportQuantity, item.Movements.SoldQuantity, item.Movements.ReturnedQuantity,
			item.Movements.TransferInQuantity, item.Movements.TransferOutQuantity, item.Movements.VozvratQuantity,
			item.Movements.InventoryPlusCount, item.Movements.InventoryMinusCount,
			item.CalculatedQuantity, optionalFloat(item.Difference), item.UntrackedQuantity,
			optionalFloat(item.StockAfterInventory), optionalTime(item.FirstMovementAt), optionalTime(item.LastMovementAt),
		}
		for j, value := range values {
			if value == nil {
				continue
			}
			cell, err := excelize.CoordinatesToCellName(j+1, i+2)
			if err != nil {
				h.log.Errorf("could not build excel cell name: %v", err)
				handleServiceResponse(c, nil, domain.InternalServerError)
				return
			}
			f.SetCellValue(sheetName, cell, value)
		}
	}

	saveExcelToUploads(c, f, *h.log, "inventory-movements")
}

// UpdateOstatok godoc
// @Summary Update store_product unit
// @Description Get a product from the request body
// @Tags products
// @Security     BearerAuth
// @Accept  json
// @Produce json
// @Param   store_product_id path string true "store_product_id"
// @Param   quantity query int true "Correct quantity"
// @Success 200 {object} v1.Response
// @Failure 400 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /product/update-ostatok/{store_product_id} [PUT]
func (h *ProductHandler) UpdateOstatok(c *gin.Context) {
	user := h.service.GetSignedUser(c)
	if user.UserId == "" {
		handleServiceResponse(c, nil, domain.UnauthorizedError)
		return
	}

	storeProductId := c.Param("store_product_id")
	if storeProductId == "" {
		handleServiceResponse(c, nil, domain.InvalidQueryError)
		return
	}

	qtyStr := c.Query("quantity")
	quantity, err := strconv.ParseInt(qtyStr, 10, 64)
	if err != nil {
		h.log.Errorf("could not parse quantity in update ostatok: %v", err)
		handleServiceResponse(c, nil, domain.InvalidRequestBodyError)
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), constants.DefaultContextTimeout)
	defer cancel()

	err = h.service.UpdateStoreProductOstatok(ctx, storeProductId, quantity)
	if err != nil {
		handleServiceResponse(c, nil, err)
		return
	}

	handleResponse(c, OK, "UPDATED")
}

// FixPackagingQuantity godoc
// @Summary Fix over-multiplied packaging quantity
// @Description Divide store_products and cart_items unit_quantity by the given unit_per_pack, without changing products.unit_per_pack. Use to correct quantities left over-multiplied by a duplicate update-packaging call.
// @Tags products
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param data body domain.UpdatePackagingRequest true "Fix Packaging Quantity"
// @Success 200 {object} v1.Response
// @Failure 400 {object} v1.Response
// @Failure 401 {object} v1.Response
// @Failure 404 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /product/fix-packaging-quantity [put]
func (h *ProductHandler) FixPackagingQuantity(c *gin.Context) {
	var req domain.UpdatePackagingRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		handleServiceResponse(c, BadRequest, domain.InvalidRequestBodyError)
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), constants.DefaultContextTimeout)
	defer cancel()

	req.PackagingAudit = h.packagingAudit(c)

	mu := h.getProductLock(req.ProductId)
	mu.Lock()
	defer mu.Unlock()

	if err := h.service.FixPackagingQuantity(ctx, &req); err != nil {
		handleServiceResponse(c, InternalError, err)
		return
	}

	handleResponse(c, OK, "Packaging quantity fixed successfully")
}

// lock order for parallel request
func (h *ProductHandler) getProductLock(productId string) *sync.Mutex {
	lock, _ := h.ordersToMutexes.LoadOrStore(productId, &sync.Mutex{})
	return lock.(*sync.Mutex)
}

// CreateOrUpdateBarcodes godoc
// @Summary Upsert product barcodes and material codes
// @Description Save product barcode and material code data from product barcodes
// @Tags        products
// @Security    BearerAuth
// @Accept      json
// @Produce     json
// @Param       request body domain.CreateOrUpdateBarcodesRequest true "upsert barcode"
// @Success     200 {object} v1.Response
// @Failure     400 {object} v1.Response
// @Failure     500 {object} v1.Response
// @Router      /product/barcode/upsert [POST]
func (h *ProductHandler) CreateOrUpdateBarcodes(c *gin.Context) {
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

// GetProductBarcodes godoc
// @Summary      Get product barcodes
// @Description  Get all barcodes for a product by product_id
// @Tags         products
// @Security     BearerAuth
// @Accept       json
// @Produce      json
// @Param        limit  query int false "Limit"
// @Param        offset query int false "Offset"
// @Param        id path string true "id"
// @Success      200 {object} v1.Response
// @Failure      400 {object} v1.Response
// @Failure      500 {object} v1.Response
// @Router       /product/{id}/barcodes [GET]
func (h *ProductHandler) GetProductBarcodes(c *gin.Context) {
	productId := c.Param("id")
	if productId == "" {
		handleServiceResponse(c, nil, domain.InvalidQueryError)
		return
	}

	var params domain.ProductQueryParam

	if err := c.ShouldBindQuery(&params); err != nil {
		handleServiceResponse(c, nil, domain.InvalidQueryError)
		return
	}

	params.Limit, params.Offset = defaultLimitOffset(params.Limit, params.Offset)

	ctx, cancel := context.WithTimeout(context.Background(), constants.DefaultContextTimeout)
	defer cancel()

	items, totalCount, err := h.service.GetProductBarcodes(ctx, productId, &params)
	if err != nil {
		handleServiceResponse(c, nil, err)
		return
	}

	data := utils.ListResponse(items, totalCount, params.Limit, params.Offset)

	handleResponse(c, OK, data)
}

// ExportProductBarcodes godoc
// @Summary      Export product barcodes to excel
// @Description  Export full product_barcodes data (joined with product name and material_code) to an excel file
// @Tags         products
// @Security     BearerAuth
// @Accept       json
// @Produce      json
// @Success      200 {object} v1.Response
// @Failure      400 {object} v1.Response
// @Failure      500 {object} v1.Response
// @Router       /product/export-product-barcodes [GET]
func (h *ProductHandler) ExportProductBarcodes(c *gin.Context) {
	user := h.service.GetSignedUser(c)
	if user.UserId == "" {
		handleServiceResponse(c, nil, domain.UnauthorizedError)
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), constants.DefaultContextTimeout)
	defer cancel()

	items, err := h.service.GetAllProductBarcodesForExport(ctx)
	if err != nil {
		handleServiceResponse(c, nil, err)
		return
	}

	f := excelize.NewFile()
	f, err = h.productBarcodesExport(f, items)
	if err != nil {
		handleServiceResponse(c, nil, domain.InternalServerError)
		return
	}

	saveExcelToUploads(c, f, *h.log, "product_barcodes")
}

// productBarcodesExport builds the product_barcodes export sheet
func (h *ProductHandler) productBarcodesExport(f *excelize.File, res []domain.ProductBarcodeExportItem) (*excelize.File, error) {
	sheetName := "ProductBarcodes"
	f.SetSheetName("Sheet1", sheetName)

	headers := []string{"Код", "Наименование", "Штрих-код", "Старый штрих-код", "MXIK", "Код упаковки", "Маркировка", "Статус", "Дата создания", "Дата обновления"}
	if err := setExcelHeaders(f, sheetName, headers); err != nil {
		h.log.Error("Failed to create style:", err)
		return nil, errors.New("failed to create style")
	}

	for i, item := range res {
		row := strconv.Itoa(i + 2)
		f.SetCellValue(sheetName, "A"+row, item.MaterialCode)
		f.SetCellValue(sheetName, "B"+row, item.ProductName)
		f.SetCellValue(sheetName, "C"+row, item.Barcode)
		f.SetCellValue(sheetName, "D"+row, item.OldBarcode)
		f.SetCellValue(sheetName, "E"+row, item.Mxik)
		f.SetCellValue(sheetName, "F"+row, item.UnitCode)
		f.SetCellValue(sheetName, "G"+row, item.IsMarking)
		f.SetCellValue(sheetName, "H"+row, item.Status)
		if item.CreatedAt != nil {
			f.SetCellValue(sheetName, "I"+row, item.CreatedAt.Format(time.DateOnly))
		}
		if item.UpdatedAt != nil {
			f.SetCellValue(sheetName, "J"+row, item.UpdatedAt.Format(time.DateOnly))
		}
	}

	return f, nil
}

// CreateProductBarcode godoc
// @Summary      Create a product barcode
// @Description  Create a new barcode for a product by product_id
// @Tags         products
// @Security     BearerAuth
// @Accept       json
// @Produce      json
// @Param        id path  string    true "product id"
// @Param        request body  domain.CreateProductBarcode true "create barcode"
// @Success      200 {object} v1.Response
// @Failure      400 {object} v1.Response
// @Failure      404 {object} v1.Response
// @Failure      500 {object} v1.Response
// @Router       /product/{id}/barcodes [POST]
func (h *ProductHandler) CreateProductBarcode(c *gin.Context) {
	productId := c.Param("id")
	if productId == "" {
		handleServiceResponse(c, nil, domain.InvalidQueryError)
		return
	}

	var body domain.CreateProductBarcode
	if err := c.ShouldBindJSON(&body); err != nil {
		h.log.Errorf("could not bind create barcode request: %v", err)
		handleServiceResponse(c, BadRequest, domain.InvalidRequestBodyError)
		return
	}

	user := h.service.GetSignedUser(c)
	if user.UserId == "" {
		handleServiceResponse(c, nil, domain.UnauthorizedError)
		return
	}
	body.CreatedBy = user.UserId

	ctx, cancel := context.WithTimeout(context.Background(), constants.DefaultContextTimeout)
	defer cancel()

	if err := h.service.CreateProductBarcodes(ctx, productId, &body); err != nil {
		handleServiceResponse(c, nil, err)
		return
	}

	handleResponse(c, OK, "CREATED")
}

// UpdateProductBarcodes godoc
// @Summary      Update product barcode
// @Description  Update barcode for a product by product_id and id
// @Tags         products
// @Security     BearerAuth
// @Accept       json
// @Produce      json
// @Param        id path  string    true "id"
// @Param        request    body  domain.UpdateProductBarcodeRequest true "update barcode"
// @Success      200 {object} v1.Response
// @Failure      400 {object} v1.Response
// @Failure      404 {object} v1.Response
// @Failure      500 {object} v1.Response
// @Router       /product/{id}/barcodes [PUT]
func (h *ProductHandler) UpdateProductBarcode(c *gin.Context) {
	productId := c.Param("id")
	if productId == "" {
		handleServiceResponse(c, nil, domain.InvalidQueryError)
		return
	}

	var body domain.UpdateProductBarcodeRequest
	if err := c.ShouldBindJSON(&body); err != nil {
		h.log.Errorf("could not bind update barcode request: %v", err)
		handleServiceResponse(c, BadRequest, domain.InvalidRequestBodyError)
		return
	}

	user := h.service.GetSignedUser(c)
	if user.UserId == "" {
		handleServiceResponse(c, nil, domain.UnauthorizedError)
		return
	}
	body.UpdatedBy = user.UserId

	ctx, cancel := context.WithTimeout(context.Background(), constants.DefaultContextTimeout)
	defer cancel()

	err := h.service.UpdateProductBarcode(ctx, productId, &body)
	if err != nil {
		handleServiceResponse(c, nil, err)
		return
	}

	handleResponse(c, OK, "UPDATED")
}

// DeleteProductBarcodes godoc
// @Summary      Delete product barcodes
// @Description  Delete barcodes for a product by product_id and item ids
// @Tags         products
// @Security     BearerAuth
// @Accept       json
// @Produce      json
// @Param        id path  string   true "id"
// @Param        request    body  domain.DeleteProductBarcodeRequest true "delete barcodes"
// @Success      200 {object} v1.Response
// @Failure      400 {object} v1.Response
// @Failure      404 {object} v1.Response
// @Failure      500 {object} v1.Response
// @Router       /product/{id}/barcodes [DELETE]
func (h *ProductHandler) DeleteProductBarcode(c *gin.Context) {
	productId := c.Param("id")
	if productId == "" {
		handleServiceResponse(c, nil, domain.InvalidQueryError)
		return
	}

	var body domain.DeleteProductBarcodeRequest
	if err := c.ShouldBindJSON(&body); err != nil {
		h.log.Errorf("could not bind delete barcode request: %v", err)
		handleServiceResponse(c, BadRequest, domain.InvalidRequestBodyError)
		return
	}

	if body.ID == "" {
		handleServiceResponse(c, BadRequest, domain.InvalidRequestBodyError)
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), constants.DefaultContextTimeout)
	defer cancel()

	err := h.service.DeleteProductBarcode(ctx, productId, &body)
	if err != nil {
		handleServiceResponse(c, nil, err)
		return
	}

	handleResponse(c, OK, "DELETED")
}

// Export products by import
// @Summary Export products by import as Excel
// @Description Export products by import as Excel file
// @Tags products
// @Security BearerAuth
// @Accept json
// @Produce application/octet-stream
// @Param search query string false "Search"
// @Param status query string false "Status"
// @Param store_id query string false "Store ID"
// @Param producer_id query string false "Producer ID"
// @Param no_barcode query bool false "No Barcode"
// @Param start_date query string false "StartDate"
// @Param end_date query string false "EndDate"
// @Param limit           query int    false "Limit"
// @Param offset          query int    false "Offset"
// @Success 200 {file} file "Excel file"
// @Failure 400 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /product/export-products-by-import [GET]
func (h *ProductHandler) ExportProductsByImport(c *gin.Context) {
	user := h.service.GetSignedUser(c)
	if user.UserId == "" {
		handleServiceResponse(c, nil, domain.UnauthorizedError)
		return
	}

	var params domain.ProductByImportParam
	if err := c.ShouldBindQuery(&params); err != nil {
		handleServiceResponse(c, nil, domain.InvalidQueryError)
		return
	}

	if !helper.IsAdmin(user) {
		if user.StoreId != "" {
			params.StoreId = user.StoreId
		}
		params.CompanyId = user.CompanyId
	}

	params.Limit, params.Offset = defaultLimitOffset(params.Limit, params.Offset)

	ctx, cancel := context.WithTimeout(context.Background(), constants.DefaultContextTimeout)
	defer cancel()

	res, _, err := h.service.GetProductsByImport(ctx, &params)
	if err != nil {
		handleServiceResponse(c, nil, err)
		return
	}

	f := excelize.NewFile()
	sheetName := "List1"
	f.SetSheetName("Sheet1", sheetName)

	headers := []string{
		"Код", "Наименование", "Аптека", "Производитель",
		"Кол-во", "Штрихкод", "Серийный номер", "Срок годности",
		"ИКПУ", "Код.Уп", "Наз.Уп", "Маркировка",
		"Цена поставки", "Цена продажи",
	}
	err = setExcelHeaders(f, sheetName, headers)
	if err != nil {
		h.log.Errorf("could not create excel style: %v", err)
		handleServiceResponse(c, nil, domain.InternalServerError)
		return
	}

	for i, product := range res {
		row := strconv.Itoa(i + 2)
		expireDate := ""
		if product.ExpireDate != nil {
			expireDate = product.ExpireDate.Format("02.01.2006")
		}
		f.SetCellValue(sheetName, "A"+row, product.MaterialCode)
		f.SetCellValue(sheetName, "B"+row, product.Name)
		f.SetCellValue(sheetName, "C"+row, product.StoreName)
		f.SetCellValue(sheetName, "D"+row, product.ProducerName)
		f.SetCellValue(sheetName, "E"+row, math.Round(float64(product.UQuantity)/float64(product.UnitPerPack)))
		f.SetCellValue(sheetName, "F"+row, product.Barcode)
		f.SetCellValue(sheetName, "G"+row, product.SerialNumber)
		f.SetCellValue(sheetName, "H"+row, expireDate)
		f.SetCellValue(sheetName, "I"+row, product.Mxik)
		f.SetCellValue(sheetName, "J"+row, product.UnitCode)
		f.SetCellValue(sheetName, "K"+row, product.UnitLabel)
		f.SetCellValue(sheetName, "L"+row, product.IsMarking)
		f.SetCellValue(sheetName, "M"+row, product.SupplyPrice)
		f.SetCellValue(sheetName, "N"+row, product.RetailPrice)
	}

	saveExcelToUploads(c, f, *h.log, "products_by_import")
}

// ListStoreProductsWithImportDetail godoc
// @Summary List store products with import detail
// @Description Get store_products by product_id and store_id with left join from import_details, paginated
// @Tags products
// @Security     BearerAuth
// @Accept json
// @Produce json
// @Param product_id query string true  "Product ID"
// @Param store_id   query string false "Store ID"
// @Param limit      query int    false "Limit"
// @Param offset     query int    false "Offset"
// @Success 200 {object} v1.Response
// @Failure 400 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /product/store-product-import-detail [get]
func (h *ProductHandler) ListStoreProductsWithImportDetail(c *gin.Context) {
	user := h.service.GetSignedUser(c)
	if user.UserId == "" {
		handleServiceResponse(c, nil, domain.UnauthorizedError)
		return
	}

	productId := c.Query("product_id")
	if productId == "" {
		handleServiceResponse(c, BadRequest, domain.InvalidQueryError)
		return
	}

	storeId := c.Query("store_id")
	if !helper.IsAdmin(user) {
		if user.StoreId != "" {
			storeId = user.StoreId
		}
	}

	limit, offset, err := getPaginationParams(c)
	if err != nil {
		handleServiceResponse(c, BadRequest, domain.InvalidQueryError)
		return
	}

	type StoreProductWithImport struct {
		domain.StoreProduct
		ImportId       string     `gorm:"import_id" json:"import_id"`
		DocumentNumber string     `gorm:"document_number" json:"document_number"`
		ImportDate     *time.Time `gorm:"import_date" json:"import_date"`
		ReceivedCount  float64    `gorm:"received_count" json:"received_count"`
		ScannedCount   float64    `gorm:"scanned_count" json:"scanned_count"`
		AcceptedCount  float64    `gorm:"accepted_count" json:"accepted_count"`
	}

	var (
		res        []StoreProductWithImport
		totalCount int64
	)

	query := h.db.
		Table("store_products sp").
		Select(`sp.*,
			id.import_id,
			im.document_number,
			im.import_date,
			id.received_count,
			id.scanned_count,
			id.accepted_count`).
		Joins("LEFT JOIN import_details id ON id.id = sp.import_detail_id").
		Joins("LEFT JOIN imports im ON im.id = id.import_id").
		Where("sp.product_id = ?", productId)

	if storeId != "" {
		query = query.Where("sp.store_id = ?", storeId)
	}

	if err = query.Count(&totalCount).Error; err != nil {
		h.log.Errorf("could not count store_products with import_detail: %v", err)
		handleServiceResponse(c, InternalError, domain.InternalServerError)
		return
	}

	if err = query.Limit(limit).Offset(offset).Order("sp.created_at DESC").Scan(&res).Error; err != nil {
		h.log.Errorf("could not get store_products with import_detail: %v", err)
		handleServiceResponse(c, InternalError, domain.InternalServerError)
		return
	}

	handleResponse(c, OK, utils.ListResponse(res, totalCount, limit, offset))
}

// UpdateStoreProductUnitQuantity godoc
// @Summary Update unit_quantity of a store product
// @Description Update unit_quantity field in store_products by store_product_id
// @Tags products
// @Security     BearerAuth
// @Accept json
// @Produce json
// @Param id   path string                             true "Store Product ID"
// @Param body body domain.UpdateUnitQuantityRequest  true "unit_quantity body"
// @Success 200 {object} v1.Response
// @Failure 400 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /product/store-product/{id}/unit-quantity [patch]
func (h *ProductHandler) UpdateStoreProductUnitQuantity(c *gin.Context) {
	user := h.service.GetSignedUser(c)
	if user.UserId == "" {
		handleServiceResponse(c, nil, domain.UnauthorizedError)
		return
	}

	storeProductId := c.Param("id")
	if err := uuid.Validate(storeProductId); err != nil {
		handleServiceResponse(c, BadRequest, domain.InvalidQueryError)
		return
	}

	var body domain.UpdateUnitQuantityRequest
	if err := c.ShouldBindJSON(&body); err != nil {
		handleServiceResponse(c, BadRequest, domain.InvalidQueryError)
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), constants.DefaultContextTimeout)
	defer cancel()

	if err := h.db.WithContext(ctx).
		Exec("UPDATE store_products SET unit_quantity = ?, updated_at = NOW() WHERE id = ?",
			body.UnitQuantity, storeProductId).Error; err != nil {
		h.log.Errorf("could not update store_product unit_quantity: %v", err)
		handleServiceResponse(c, InternalError, domain.InternalServerError)
		return
	}

	handleResponse(c, OK, "UPDATED")
}

// PublicList godoc
// @Summary Get public product list with store info
// @Description Get product list from all stores including store name and phone. No auth required.
// @Tags products
// @Accept json
// @Produce json
// @Param limit query int false "Limit"
// @Param offset query int false "Offset"
// @Param search query string false "Search by name or barcode"
// @Param store_id query string false "Filter by store ID"
// @Param category_id query string false "Filter by category ID"
// @Param producer_id query string false "Filter by producer ID"
// @Success 200 {object} v1.Response
// @Failure 400 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /product/public-list [get]
func (h *ProductHandler) PublicList(c *gin.Context) {
	var params domain.ProductQueryParam
	if err := c.ShouldBindQuery(&params); err != nil {
		handleServiceResponse(c, nil, domain.InvalidQueryError)
		return
	}

	params.Limit, params.Offset = defaultLimitOffset(params.Limit, params.Offset)

	ctx, cancel := context.WithTimeout(context.Background(), constants.DefaultContextTimeout)
	defer cancel()

	products, totalCount, err := h.service.GetPublicProducts(ctx, &params)
	if err != nil {
		handleServiceResponse(c, InternalError, err)
		return
	}

	result := utils.ListResponse(products, totalCount, params.Limit, params.Offset)
	handleResponse(c, OK, result)
}

// ListReservedProducts godoc
// @Summary Get reserved products list
// @Description 1C yuborgan rezerv mahsulotlar ro'yxati, default ORDER BY sort_index ASC (1C tartibi);
// @Description top_selling=true bo'lsa sold_amount_15d DESC (eng ko'p pul keltirgan birinchi:
// @Description sotilgan pachka × oxirgi importdagi retail_price_vat), teng bo'lsa sort_index ASC.
// @Description is_active berilmasa faqat aktiv (is_active = true) qatorlar qaytadi.
// @Description Ro'yxatga do'konning ochiq rezerv hujjatiga kiritilgan, lekin 1C ro'yxatida yo'q
// @Description mahsulotlar ham qo'shiladi — ular source="manual" va sort_index=0 bilan boshida turadi (top_selling=true da sold_amount_15d=0 bo'lgani uchun oxirida).
// @Description Har qatorda product_id, unit_per_pack, do'kondagi qoldiq (available_quantity),
// @Description ochiq hujjatga kiritilgan miqdor (reserved_quantity) va o'sha qator id'si
// @Description (reserve_detail_id) qaytadi; hujjat done bo'lsa yoki bo'lmasa — 0.
// @Description has_history — mahsulotning harakat tarixi: false bo'lsa hech qanday kirim,
// @Description transfer yoki sotuv bo'lmagan, ya'ni frontend uni yangi mahsulot deb belgilaydi.
// @Description store_id berilsa o'sha do'kon bo'yicha, berilmasa barcha do'konlar bo'yicha.
// @Description Savdo dinamikasi (sold_quantity_15d, sold_quantity_prev_15d, sold_change_percent) —
// @Description store_id (berilmasa token'dagi do'kon) bo'yicha: o'sha aptekaning oxirgi 15 va
// @Description undan oldingi 15 kunlik savdosi, so'rov paytida hisoblanadi. Do'kon aniqlanmasa
// @Description (admin, store_id siz) — barcha aptekalar bo'yicha, 1C importida hisoblangan raqamlar.
// @Description Oldingi 15 kunda savdo bo'lmasa foiz null (0 emas).
// @Description sold_packs_15d va sold_packs_prev_15d — o'sha raqamlarning pachka hisobi
// @Description (dona / unit_per_pack): masalan 10 200 donali dorining 948 600 donasi = 93 pachka.
// @Description retail_price_vat — mahsulotning eng oxirgi importdagi pachka narxi (NDS bilan),
// @Description sold_amount_15d — 15 kunlik savdo summasi (sold_packs_15d × retail_price_vat).
// @Description top_selling saralashi aynan sold_amount_15d bo'yicha ketadi; foiz o'zgarmaydi.
// @Tags products
// @Security     BearerAuth
// @Accept 	json
// @Produce json
// @Param 	search 		query string 	false "Nom yoki material_code bo'yicha qidiruv"
// @Param 	is_active 	query bool 		false "true — hozirgi 1C ro'yxatidagilar, false — chiqib ketganlar"
// @Param 	top_selling query bool 		false "true — eng ko'p pul keltirgan (sold_amount_15d DESC = pachka × oxirgi import narxi) bo'yicha tartiblash, false/berilmasa — sort_index (1C tartibi)"
// @Param 	has_history query bool 		false "false — faqat tarixi yo'q (yangi) mahsulotlar, true — faqat tarixi borlar; store_id bo'lsa o'sha do'kon bo'yicha, bo'lmasa barcha do'konlar"
// @Param 	store_id 	query string 	false "available_quantity shu do'kon bo'yicha; bo'sh bo'lsa token'dagi do'kon"
// @Param 	limit 		query int 		false "Limit"
// @Param 	offset 		query int 		false "Offset"
// @Success 200 {object} v1.Response{data=[]domain.ReservedProduct}
// @Failure 400 {object} v1.Response
// @Failure 401 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /product/reserved-products/list [GET]
func (h *ProductHandler) ListReservedProducts(c *gin.Context) {
	user := h.service.GetSignedUser(c)
	if user.UserId == "" {
		handleServiceResponse(c, nil, domain.UnauthorizedError)
		return
	}

	var params domain.ReservedProductQueryParams
	if err := c.ShouldBindQuery(&params); err != nil {
		handleServiceResponse(c, nil, domain.InvalidQueryError)
		return
	}
	params.Limit, params.Offset = defaultLimitOffset(params.Limit, params.Offset)

	ctx, cancel := context.WithTimeout(context.Background(), constants.DefaultContextTimeout)
	defer cancel()

	// Qoldiq so'ralgan do'kon bo'yicha; berilmasa token'dagi do'kon (adminda u bo'sh bo'lishi mumkin).
	storeId := params.StoreId
	if storeId == "" {
		storeId = user.StoreId
	}

	res, totalCount, err := h.service.GetReservedProducts(ctx, &params, storeId)
	if err != nil {
		handleServiceResponse(c, nil, err)
		return
	}

	handleResponse(c, OK, utils.ListResponse(res, totalCount, params.Limit, params.Offset))
}

// GetProductExpireStock godoc
// @Summary Get product stock grouped by expire_date
// @Description Mahsulotning store_products dagi qoldig'i (unit_quantity > 0) har bir srok (expire_date) bo'yicha.
// @Description store_id berilmasa barcha aptekalar bo'yicha yig'indi, berilsa faqat shu apteka bo'yicha.
// @Description pack_quantity = unit_quantity / unit_per_pack, unit_remainder — qolgan donalar,
// @Description store_count — shu srokda qoldig'i bor aptekalar soni. expire_date null bo'lsa srok kiritilmagan.
// @Tags products
// @Security     BearerAuth
// @Accept json
// @Produce json
// @Param 	product_id 	query string 	true  "ProductId"
// @Param 	store_id 	query string 	false "StoreId"
// @Success 200 {object} v1.Response{data=[]domain.ProductExpireStock}
// @Failure 400 {object} v1.Response
// @Failure 401 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /product/expire-stock [get]
func (h *ProductHandler) GetProductExpireStock(c *gin.Context) {
	user := h.service.GetSignedUser(c)
	if user.UserId == "" {
		handleServiceResponse(c, nil, domain.UnauthorizedError)
		return
	}

	var params domain.ProductExpireStockQueryParam
	if err := c.ShouldBindQuery(&params); err != nil {
		handleServiceResponse(c, nil, domain.InvalidQueryError)
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), constants.DefaultContextTimeout)
	defer cancel()

	res, err := h.service.GetProductExpireStock(ctx, &params)
	if err != nil {
		handleServiceResponse(c, nil, err)
		return
	}

	handleResponse(c, OK, res)
}

// AttachProductPhotosFromUploads godoc
// @Summary Attach photos that are already in the uploads folder
// @Description Rasmlar serverdagi ./app/uploads da 12345.JPG nomi bilan turadi; fayl yuklanmaydi va ko'chirilmaydi.
// @Description Nomdagi raqam (12345) bo'yicha products.material_code topiladi va photos ga "12345.JPG" qo'shiladi.
// @Description file_names berilsa (frontend tanlangan papkadagi fayl nomlarini yuboradi) faqat shular olinadi,
// @Description berilmasa uploads'dagi 12345.JPG ko'rinishidagi hamma fayl olinadi.
// @Description photos'da bor nom qayta qo'shilmaydi, shuning uchun qayta chaqirish xavfsiz.
// @Tags products
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param body body domain.ProductPhotoAttachFromUploadsRequest false "Fayl nomlari"
// @Param overwrite query bool false "true — eski rasmlar o'rniga yoziladi, false — qo'shiladi"
// @Success 200 {object} domain.ProductPhotoUploadResult
// @Failure 400 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /product/photos/attach-from-uploads [post]
func (h *ProductHandler) AttachProductPhotosFromUploads(c *gin.Context) {
	var req domain.ProductPhotoAttachFromUploadsRequest
	if c.Request.ContentLength != 0 {
		if err := c.ShouldBindJSON(&req); err != nil {
			handleResponse(c, BadRequest, err.Error())
			return
		}
	}

	overwrite, _ := strconv.ParseBool(c.Query("overwrite"))

	const uploadsDir = "./app/uploads"

	res := domain.ProductPhotoUploadResult{
		Uploaded: []domain.ProductPhotoUploadItem{},
		Failed:   []domain.ProductPhotoUploadFailed{},
	}
	fail := func(name string, code int, reason string) {
		res.Failed = append(res.Failed, domain.ProductPhotoUploadFailed{FileName: name, MaterialCode: code, Reason: reason})
	}

	// 1. file names: from the request, or every 12345.JPG file in uploads
	names := req.FileNames
	if len(names) == 0 {
		entries, err := os.ReadDir(uploadsDir)
		if err != nil {
			h.log.Errorf("Failed to read uploads folder: %v", err)
			handleResponse(c, InternalError, "Failed to read uploads folder")
			return
		}
		for _, entry := range entries {
			if !entry.IsDir() && materialCodePhotoName.MatchString(entry.Name()) {
				names = append(names, entry.Name())
			}
		}
	}

	type photoFile struct {
		name         string
		materialCode int
	}

	// 2. validate names: only "12345.JPG" (uuid fayllar raqam bilan boshlansa ham olinmaydi)
	var valid []photoFile
	var codes []int
	seenCodes := map[int]bool{}
	seenNames := map[string]bool{}
	for _, raw := range names {
		// frontend papka tanlaganda "100CANON/12345.JPG" yuborishi mumkin
		name := path.Base(strings.ReplaceAll(strings.TrimSpace(raw), `\`, "/"))
		if seenNames[name] {
			continue
		}
		seenNames[name] = true

		code := productPhotoMaterialCode(name)
		if !materialCodePhotoName.MatchString(name) {
			fail(name, code, "invalid.format")
			continue
		}
		if _, err := os.Stat(filepath.Join(uploadsDir, name)); err != nil {
			fail(name, code, "file.not.found")
			continue
		}

		valid = append(valid, photoFile{name: name, materialCode: code})
		if !seenCodes[code] {
			seenCodes[code] = true
			codes = append(codes, code)
		}
	}

	ctx, cancel := context.WithTimeout(c.Request.Context(), constants.DefaultContextTimeout)
	defer cancel()

	// 3. find products by material_code
	existing, err := h.service.GetExistingProductMaterialCodes(ctx, codes)
	if err != nil {
		handleServiceResponse(c, InternalError, err)
		return
	}

	photos := map[int][]string{}
	for _, f := range valid {
		if !existing[f.materialCode] {
			fail(f.name, f.materialCode, "product.not.found")
			continue
		}
		photos[f.materialCode] = append(photos[f.materialCode], f.name)
		res.Uploaded = append(res.Uploaded, domain.ProductPhotoUploadItem{
			FileName:     f.name,
			MaterialCode: f.materialCode,
			Photo:        f.name,
		})
	}

	// 4. update products.photos with "12345.JPG"
	if err := h.service.AttachProductPhotos(ctx, photos, overwrite); err != nil {
		handleServiceResponse(c, InternalError, err)
		return
	}

	uploadedCodes := map[int]bool{}
	for _, u := range res.Uploaded {
		uploadedCodes[u.MaterialCode] = true
	}
	notUploaded := map[int]bool{}
	res.NotUploadedMaterialCodes = []int{}
	for _, f := range res.Failed {
		if f.MaterialCode != 0 && !uploadedCodes[f.MaterialCode] && !notUploaded[f.MaterialCode] {
			notUploaded[f.MaterialCode] = true
			res.NotUploadedMaterialCodes = append(res.NotUploadedMaterialCodes, f.MaterialCode)
		}
	}

	res.UploadedCount = len(res.Uploaded)
	res.FailedCount = len(res.Failed)

	handleResponse(c, OK, res)
}

// materialCodePhotoName — faqat raqamdan iborat nom: 12345.JPG, 12345.png.
var materialCodePhotoName = regexp.MustCompile(`(?i)^[0-9]+\.(jpg|jpeg|png)$`)

// productPhotoMaterialCode — fayl nomining boshidagi raqamlar (10422, 10422_2, 10422 (1)).
func productPhotoMaterialCode(name string) int {
	name = strings.TrimSpace(name)
	end := 0
	for end < len(name) && name[end] >= '0' && name[end] <= '9' {
		end++
	}
	code, err := strconv.Atoi(name[:end])
	if err != nil {
		return 0
	}
	return code
}

// GetXtraceInfo godoc
// @Summary      Get marking info from xTrace
// @Description  Markirovkaning xTrace (Asl Belgisi) dagi holati: topildimi (found), bizning firmanikimi (is_ours), sotish mumkinmi (can_sell), seriyasi va muddati.
// @Tags         products
// @Security     BearerAuth
// @Produce      json
// @Param        marking  query  string  true  "Markirovka (URL-encoded)"
// @Param        store_id query  string  false "Do'kon (xTrace kalitini tanlash uchun); yuborilmasa tokendagi do'kon"
// @Success      200  {object}  v1.Response{data=domain.XtraceInfo}
// @Failure      400  {object}  v1.Response
// @Failure      424  {object}  v1.Response
// @Failure      500  {object}  v1.Response
// @Router       /product/xtrace-info [get]
func (h *ProductHandler) GetXtraceInfo(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), constants.DefaultContextTimeout)
	defer cancel()

	res, err := h.service.GetXtraceInfo(ctx, c.Query("marking"), h.xtraceStoreId(c))
	if err != nil {
		handleServiceResponse(c, nil, err)
		return
	}

	handleResponse(c, OK, res)
}

// xtraceStoreId: xTrace kaliti qaysi do'konniki bo'lishi — ?store_id, bo'lmasa tokendagi do'kon.
func (h *ProductHandler) xtraceStoreId(c *gin.Context) string {
	if storeId := c.Query("store_id"); storeId != "" {
		return storeId
	}
	return h.service.GetSignedUser(c).StoreId
}

// Asl Belgisi javobini shundan ortiq kutmaydi (GetMarkingInfo, UpdateMarkings)
const xtraceLookupTimeout = 5 * time.Second

// GetMarkingInfo godoc
// @Summary      Get marking info
// @Description  Markirovka bo'yicha to'liq ma'lumot: qaysi dori, nechta sotilgan (sold_quantity), nechta qolgan (stock_quantity), savdolar tarixi (apteka, xodim, sale_number, vaqt) va Asl Belgisi dagi holati (xtrace). xTrace javob bermasa xtrace null bo'ladi. Tarixda vozvratlar ham bor (sale_type RETURN, unit_quantity — qaytarilgan dona, musbat): sold_quantity = SALE donalari - RETURN donalari.
// @Tags         products
// @Security     BearerAuth
// @Produce      json
// @Param        marking  query  string  true  "Markirovka (URL-encoded): to'liq kod yoki faqat 31 belgili identifikatsiya qismi (01+GTIN+21+seriya)"
// @Param        store_id query  string  false "Do'kon (xTrace kalitini tanlash uchun); yuborilmasa tokendagi do'kon"
// @Success      200  {object}  v1.Response{data=domain.MarkingInfo}
// @Failure      400  {object}  v1.Response
// @Failure      404  {object}  v1.Response
// @Failure      500  {object}  v1.Response
// @Router       /product/marking-info [get]
func (h *ProductHandler) GetMarkingInfo(c *gin.Context) {
	marking := c.Query("marking")
	if marking == "" {
		handleServiceResponse(c, nil, domain.InvalidQueryError)
		return
	}

	ctx, cancel := context.WithTimeout(c.Request.Context(), constants.DefaultContextTimeout)
	defer cancel()

	res, err := h.service.GetMarkingInfo(ctx, marking)
	if err != nil {
		handleServiceResponse(c, nil, err)
		return
	}

	// Asl Belgisi xatosi so'rovni yiqitmaydi: xtrace null qaytadi
	xtraceCtx, xtraceCancel := context.WithTimeout(c.Request.Context(), xtraceLookupTimeout)
	defer xtraceCancel()

	res.Xtrace, err = h.service.GetXtraceInfo(xtraceCtx, marking, h.xtraceStoreId(c))
	if err != nil {
		h.log.Warnf("could not get xtrace info for marking(%s): %v", marking, err)
	}

	// withdrawal_date ga mos savdo; xatosi so'rovni yiqitmaydi
	if err = h.service.FillMarkingWithdrawalSales(ctx, res); err != nil {
		h.log.Warnf("could not get withdrawal sales for marking(%s): %v", marking, err)
	}

	handleResponse(c, OK, res)
}
