package v1

import (
	"context"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/pharma-crm-backend/domain"
	"github.com/pharma-crm-backend/domain/constants"
)

type CartItemHandler struct {
	*Handler
}

func (h *Handler) NewCartItemHandler(r *gin.RouterGroup) {
	cartItem := &CartItemHandler{h}
	cartItem.CartItemRoutes(r)
}

func (h *CartItemHandler) CartItemRoutes(r *gin.RouterGroup) {
	cartItem := r.Group("/cart_item")
	{
		cartItem.POST("", h.Create)
		cartItem.GET("/:id", h.Get)
		cartItem.GET("/list", h.List)
		cartItem.PUT("/:id", h.Update)
		cartItem.PUT("/sale/:sale_id", h.UpdateCartItemDiscount)
		cartItem.PUT("/:id/markings", h.UpdateMarkings)
		cartItem.DELETE("/:id", h.Delete)
		cartItem.POST("/multiple", h.MultipleDelete)
		cartItem.DELETE("/:id/markings", h.DeleteMarking)
		cartItem.PATCH("/:id/skip-auto-order", h.SkipAutoOrder)
		cartItem.PATCH("/:id/is-auto-order", h.UpdateAutoOrder)
		cartItem.POST("/check-marking", h.CheckMarking)

		// temporary update
		cartItem.PUT("/temporary/:id", h.TemporaryUpdate)
	}
}

// Create godoc
// @Summary Create a cart item
// @Description Create a cart item from the request body
// @Tags cart_items
// @Security     BearerAuth
// @Accept json
// @Produce json
// @Param 	input body domain.CartItemRequest true "Cart item information"
// @Success 200 {object} v1.Response
// @Failure 400 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /cart_item [post]
func (h *CartItemHandler) Create(c *gin.Context) {
	// get user id in context
	user := h.service.GetSignedUser(c)
	if user.UserId == "" {
		handleServiceResponse(c, UNAUTHORIZED, domain.UnauthorizedError)
		return
	}

	var body domain.CartItemRequest
	// bind request body
	err := c.ShouldBindJSON(&body)
	if err != nil {
		handleServiceResponse(c, BadRequest, domain.InvalidRequestBodyError)
		return
	}

	ctx, cancel := context.WithTimeout(c.Request.Context(), constants.DefaultContextTimeout)
	defer cancel()

	var sale domain.Sale
	if err := h.db.WithContext(ctx).Select("type").Where("id = ?", body.SaleId).First(&sale).Error; err != nil {
		handleServiceResponse(c, InternalError, err)
		return
	}
	if sale.Type == "online" {
		handleServiceResponse(c, BadRequest, domain.BadRequestError)
		return
	}

	body.EmployeeId = user.UserId

	// create cart item
	res, err := h.service.CreateCartItem(ctx, &body)
	if err != nil {
		handleServiceResponse(c, InternalError, err)
		return
	}

	handleResponse(c, OK, res)
}

// Get godoc
// @Summary Get a cart item
// @Description Get a cart item from the request body
// @Tags cart_items
// @Security     BearerAuth
// @Accept json
// @Produce json
// @Param id path string true "cart item ID"
// @Success 200 {object} v1.Response
// @Failure 400 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /cart_item/{id} [get]
func (h *CartItemHandler) Get(c *gin.Context) {
	var (
		res domain.CartItem
		id  = c.Param("id")
	)
	ctx, cancel := context.WithTimeout(context.Background(), constants.ContextTimeoutForReports)
	defer cancel()

	err := h.db.
		WithContext(ctx).
		Where("id = ?", id).
		First(&res).Error
	if err != nil {
		h.log.Errorf("could not get cart_item by id: %v", err)
		handleResponse(c, InternalError, domain.InternalServerError)
		return
	}
	handleResponse(c, OK, res)
}

// List godoc
// @Summary 	Get a cart item
// @Description Get a cart item from the request body
// @Tags 		cart_items
// @Security    BearerAuth
// @Accept 		json
// @Produce 	json
// @Param 		limit query int false "Limit"
// @Param 		offset query int false "Offset"
// @Param 		sale_id query string true "saleId"
// @Success 200 {object} v1.Response
// @Failure 400 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /cart_item/list [get]
func (h *CartItemHandler) List(c *gin.Context) {
	var saleID = c.Query("sale_id")

	ctx, cancel := context.WithTimeout(context.Background(), constants.ContextTimeoutForReports)
	defer cancel()

	limit, offset, err := getPaginationParams(c)
	if err != nil {
		handleResponse(c, BadRequest, err.Error())
		return
	}

	res, err := h.service.FetchCartItems(ctx, saleID, limit, offset)
	if err != nil {
		handleServiceResponse(c, InternalError, err)
		return
	}

	handleResponse(c, OK, res)
}

// UpdateBySaleID godoc
// @Summary Update a cart item
// @Description Update a cart item from the request body
// @Tags cart_items
// @Security     BearerAuth
// @Accept json
// @Produce json
// @Param sale_id path string true "Sale ID"
// @Param input body domain.CartItemDiscountRequest true "cartItemDiscount"
// @Success 200 {object} v1.Response
// @Failure 400 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /cart_item/sale/{sale_id} [put]
func (h *CartItemHandler) UpdateCartItemDiscount(c *gin.Context) {
	var (
		body   domain.CartItemDiscountRequest
		saleId = c.Param("sale_id")
	)
	if err := c.ShouldBindJSON(&body); err != nil {
		handleServiceResponse(c, BadRequest, domain.InvalidRequestBodyError)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), constants.DefaultContextTimeout)
	defer cancel()

	err := h.service.UpdateCartItemDiscount(ctx, saleId, &body)
	if err != nil {
		handleServiceResponse(c, InternalError, err)
		return
	}

	handleResponse(c, OK, body)
}

// Update cart item godoc
// @Summary Update a cart item
// @Description Update a cart item from the request body
// @Tags    cart_items
// @Security     BearerAuth
// @Accept  json
// @Produce json
// @Param   id path string true "cartItemId"
// @Param   input body domain.CartItemUpdateUnit true "Update unit"
// @Success 200 {object} v1.Response
// @Failure 400 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /cart_item/{id} [put]
func (h *CartItemHandler) Update(c *gin.Context) {
	var (
		body domain.CartItemUpdateUnit
		id   = c.Param("id")
	)

	// bind request body
	if err := c.ShouldBindJSON(&body); err != nil {
		handleServiceResponse(c, nil, domain.InvalidRequestBodyError)
		return
	}

	body.Id = id

	ctx, cancel := context.WithTimeout(context.Background(), constants.DefaultContextTimeout)
	defer cancel()

	res, err := h.service.UpdateCartItemQuantity(ctx, &body)
	if err != nil {
		handleServiceResponse(c, nil, err)
		return
	}

	handleResponse(c, OK, res)
}

// Update cart item godoc
// @Summary Update a cart item
// @Description Update a cart item from the request body
// @Tags    cart_items
// @Security     BearerAuth
// @Accept  json
// @Produce json
// @Param   id path string true "cartItemId"
// @Param   input body domain.CartItemUpdateUnit true "Update unit"
// @Success 200 {object} v1.Response
// @Failure 400 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /cart_item/temporary/{id} [put]
func (h *CartItemHandler) TemporaryUpdate(c *gin.Context) {
	var (
		body domain.CartItemUpdateUnit
		id   = c.Param("id")
	)

	// bind request body
	if err := c.ShouldBindJSON(&body); err != nil {
		handleServiceResponse(c, nil, domain.InvalidRequestBodyError)
		return
	}

	body.Id = id

	ctx, cancel := context.WithTimeout(context.Background(), constants.DefaultContextTimeout)
	defer cancel()

	res, err := h.service.UpdateCartItemQuantityTemporary(ctx, &body)
	if err != nil {
		handleServiceResponse(c, nil, err)
		return
	}

	handleResponse(c, OK, res)
}

// UpdateMarkings godoc
// @Summary Update cart item markings
// @Description Markirovkani cart_item'ga qo'shadi va uning Asl Belgisi dagi (xtrace) hamda o'z bazamizdagi holatini (marking_unit_sale) qaytaradi. xTrace javob bermasa markirovka baribir qo'shiladi, xtrace null bo'ladi.
// @Tags cart_items
// @Security     BearerAuth
// @Accept json
// @Produce json
// @Param id path string true "cart item ID"
// @Param body body domain.AppendMarkingRequest true "Markings payload"
// @Success 200 {object} v1.Response{data=domain.CartItemMarkingResponse}
// @Failure 400 {object} v1.Response
// @Failure 404 {object} v1.Response
// @Failure 409 {object} v1.Response{data=domain.CartItemMarkingResponse} "Bloklangan markirovka"
// @Failure 500 {object} v1.Response
// @Router /cart_item/{id}/markings [put]
func (h *CartItemHandler) UpdateMarkings(c *gin.Context) {
	var (
		id  = c.Param("id")
		req domain.AppendMarkingRequest
	)

	// bind request body
	if err := c.ShouldBindJSON(&req); err != nil {
		handleServiceResponse(c, nil, domain.InvalidRequestBodyError)
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), constants.DefaultContextTimeout)
	defer cancel()

	err := h.service.UpdateCartItemMarkings(ctx, id, &req)
	if err != nil {
		// bloklangan markirovka rad etilganda 409 bilan birga uning holati ham qaytadi
		if domainErr, ok := err.(*domain.Error); ok && strings.HasPrefix(domainErr.Message, "marking.") {
			stock, stockErr := h.service.GetCartItemMarkingStock(ctx, id, req.Marking)
			if stockErr == nil && stock.IsBlocked {
				handleResponse(c, CONFLICT, domain.CartItemMarkingResponse{Error: domainErr.Message, MarkingUnitSale: stock})
				return
			}
		}
		handleServiceResponse(c, nil, err)
		return
	}

	// markirovka allaqachon saqlangan: quyidagi xatolar so'rovni yiqitmaydi, o'sha qism null qaytadi
	var res domain.CartItemMarkingResponse

	res.MarkingUnitSale, err = h.service.GetCartItemMarkingStock(ctx, id, req.Marking)
	if err != nil {
		h.log.Warnf("could not get marking stock for cart_item(%s): %v", id, err)
	}

	xtraceCtx, xtraceCancel := context.WithTimeout(c.Request.Context(), xtraceLookupTimeout)
	defer xtraceCancel()

	// xTrace kaliti do'konga qarab tanlanadi (alohida kalitli do'konlar bor)
	xtraceStoreId := req.StoreId
	if xtraceStoreId == "" {
		if xtraceStoreId, err = h.service.GetCartItemStoreId(ctx, id); err != nil {
			h.log.Warnf("could not get store of cart_item(%s): %v", id, err)
		}
	}

	res.Xtrace, err = h.service.GetXtraceInfo(xtraceCtx, req.Marking, xtraceStoreId)
	if err != nil {
		h.log.Warnf("could not get xtrace info for cart_item(%s): %v", id, err)
	}

	handleResponse(c, OK, res)
}

// SkipAutoOrder godoc
// @Summary Skip auto order
// @Description Skip auto order for a specific cart item
// @Tags 	cart_items
// @Security     BearerAuth
// @Accept 	json
// @Produce json
// @Param 	id path string true "cart item ID"
// @Success 200 {object} v1.Response
// @Failure 400 {object} v1.Response
// @Failure 404 {object} v1.Response
// @Failure 409 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /cart_item/{id}/skip-auto-order [patch]
func (h *CartItemHandler) SkipAutoOrder(c *gin.Context) {
	var id = c.Param("id")

	ctx, cancel := context.WithTimeout(context.Background(), constants.DefaultContextTimeout)
	defer cancel()

	err := h.db.WithContext(ctx).Exec("UPDATE cart_items SET skip_auto_order = true WHERE id = ?", id).Error
	if err != nil {
		h.log.Errorf("could not update cart_item skip_auto_order: %v", err)
		handleServiceResponse(c, nil, err)
		return
	}

	handleResponse(c, OK, "UPDATED")
}

// UpdateAutoOrder godoc
// @Summary Update auto order
// @Description Update is_auto_order (skip_auto_order) for a specific cart item
// @Tags 	cart_items
// @Security     BearerAuth
// @Accept 	json
// @Produce json
// @Param 	id path string true "cart item ID"
// @Param 	body body domain.UpdateAutoOrderRequest true "Auto order flag"
// @Success 200 {object} v1.Response
// @Failure 400 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /cart_item/{id}/is-auto-order [patch]
func (h *CartItemHandler) UpdateAutoOrder(c *gin.Context) {
	var (
		id  = c.Param("id")
		req domain.UpdateAutoOrderRequest
	)

	if err := c.ShouldBindJSON(&req); err != nil {
		handleServiceResponse(c, BadRequest, domain.InvalidRequestBodyError)
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), constants.DefaultContextTimeout)
	defer cancel()

	err := h.db.WithContext(ctx).Exec("UPDATE cart_items SET skip_auto_order = ? WHERE id = ?", req.IsAutoOrder, id).Error
	if err != nil {
		h.log.Errorf("could not update cart_item skip_auto_order: %v", err)
		handleServiceResponse(c, nil, err)
		return
	}

	handleResponse(c, OK, "UPDATED")
}

// Delete godoc
// @Summary Delete a cart item
// @Description Delete a cart item from the request body
// @Tags cart_items
// @Security     BearerAuth
// @Accept json
// @Produce json
// @Param id path string true "cart item ID"
// @Success 200 {object} v1.Response
// @Failure 400 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /cart_item/{id} [delete]
func (h *CartItemHandler) Delete(c *gin.Context) {
	var id = c.Param("id")

	ctx, cancel := context.WithTimeout(context.Background(), constants.DefaultContextTimeout)
	defer cancel()

	var cartItem domain.CartItem
	if err := h.db.WithContext(ctx).Select("sale_id").Where("id = ?", id).First(&cartItem).Error; err != nil {
		handleServiceResponse(c, InternalError, err)
		return
	}

	var sale domain.Sale
	if err := h.db.WithContext(ctx).Select("type").Where("id = ?", cartItem.SaleId).First(&sale).Error; err != nil {
		handleServiceResponse(c, InternalError, err)
		return
	}
	if sale.Type == "online" {
		handleServiceResponse(c, BadRequest, domain.BadRequestError)
		return
	}

	err := h.service.DeleteCartItem(ctx, id)
	if err != nil {
		handleServiceResponse(c, nil, err)
		return
	}

	handleResponse(c, OK, "DELETED")
}

// MultipleDelete godoc
// @Summary Delete all cart items
// @Description Delete all cart items from the request body
// @Tags 	cart_items
// @Security     BearerAuth
// @Accept 	json
// @Produce json
// @Param 	body body domain.Ids true "cart item IDs"
// @Success 200 {object} v1.Response
// @Failure 400 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /cart_item/multiple [post]
func (h *CartItemHandler) MultipleDelete(c *gin.Context) {
	var body domain.Ids

	// bind cart item ids
	if err := c.ShouldBindJSON(&body); err != nil {
		handleServiceResponse(c, nil, domain.InvalidRequestBodyError)
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), constants.DefaultContextTimeout)
	defer cancel()

	if len(body.Ids) == 0 {
		handleServiceResponse(c, nil, domain.InvalidRequestBodyError)
		return
	}

	var cartItem domain.CartItem
	if err := h.db.WithContext(ctx).Select("sale_id").Where("id IN ?", body.Ids).First(&cartItem).Error; err != nil {
		handleServiceResponse(c, InternalError, err)
		return
	}

	var sale domain.Sale
	if err := h.db.WithContext(ctx).Select("type").Where("id = ?", cartItem.SaleId).First(&sale).Error; err != nil {
		handleServiceResponse(c, InternalError, err)
		return
	}
	if sale.Type == "online" {
		handleServiceResponse(c, BadRequest, domain.BadRequestError)
		return
	}

	err := h.service.DeleteCartItems(ctx, body.Ids)
	if err != nil {
		handleServiceResponse(c, nil, err)
		return
	}

	handleResponse(c, OK, "DELETED")
}

// DeleteMarking godoc
// @Summary Delete marking from cart item
// @Description Remove a single marking string from the markings array of a specific cart item
// @Tags cart_items
// @Security     BearerAuth
// @Accept json
// @Produce json
// @Param id path string true "cart item ID"
// @Param body body domain.AppendMarkingRequest true "Marking payload"
// @Success 200 {object} v1.Response
// @Failure 400 {object} v1.Response
// @Failure 404 {object} v1.Response
// @Failure 409 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /cart_item/{id}/markings [delete]
func (h *CartItemHandler) DeleteMarking(c *gin.Context) {
	var (
		id  = c.Param("id")
		req domain.AppendMarkingRequest
	)

	if err := c.ShouldBindJSON(&req); err != nil {
		handleResponse(c, BadRequest, "Invalid request body")
		return
	}

	// drop marking from cart_item markings list
	err := h.service.DeleteCartItemMarkings(context.TODO(), id, &req)
	if err != nil {
		handleServiceResponse(c, nil, err)
		return
	}

	handleResponse(c, OK, "DELETED")
}

// CheckMarking godoc
// @Summary      Check barcode for cart item
// @Description  Barcode dan qidiradi. Topilsa cart_item.barcode ni yangilaydi va true qaytaradi.
// @Tags         cart_items
// @Security     BearerAuth
// @Accept       json
// @Produce      json
// @Param        body body domain.CartItemCheckMarkingRequest true "Cart item ID, product ID va barcode"
// @Success      200 {object} v1.Response
// @Failure      400 {object} v1.Response
// @Failure      500 {object} v1.Response
// @Router       /cart_item/check-marking [post]
func (h *CartItemHandler) CheckMarking(c *gin.Context) {
	var body domain.CartItemCheckMarkingRequest
	if err := c.ShouldBindJSON(&body); err != nil {
		handleServiceResponse(c, BadRequest, domain.InvalidRequestBodyError)
		return
	}

	ctx, cancel := context.WithTimeout(c.Request.Context(), constants.DefaultContextTimeout)
	defer cancel()

	found, err := h.service.CheckCartItemMarking(ctx, &body)
	if err != nil {
		handleServiceResponse(c, InternalError, err)
		return
	}

	handleResponse(c, OK, gin.H{"found": found})
}
