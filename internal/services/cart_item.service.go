package services

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/pharma-crm-backend/domain"
	"github.com/pharma-crm-backend/domain/constants"
	"github.com/pharma-crm-backend/pkg/utils"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// region Create

func (s *Services) CreateCartItem(ctx context.Context, req *domain.CartItemRequest) (*domain.CartItem, error) {

	if err := s.checkEmployeeIsInStore(ctx, req.EmployeeId); err != nil {
		return nil, err
	}

	// start transaction for add cart_item
	tx := s.db.Begin()
	defer func() {
		if r := recover(); r != nil {
			_ = tx.Rollback()
		}
	}()
	// get sale info by id with row-level lock
	sale, err := s.GetSaleByIdWithLocking(ctx, tx, req.SaleId)
	if err != nil {
		_ = tx.Rollback()
		return nil, err
	}

	// check sale status
	if !utils.In(sale.Stage, constants.PendingSaleStages...) {
		_ = tx.Rollback()
		return nil, domain.SaleIsClosedError
	}

	// block selling while the store's latest inventory is not completed
	if err = s.checkLastInventoryCompleted(ctx, tx, sale.StoreId); err != nil {
		_ = tx.Rollback()
		return nil, err
	}

	// check if marking was already sold in a finished sale
	if err = s.checkMarkingNotSold(ctx, tx, req.Marking, sale.StoreId); err != nil {
		_ = tx.Rollback()
		return nil, err
	}

	storeProduct, err := s.GetStoreProductByIdAndStoreId(ctx, tx, req.StoreProductId, sale.StoreId, req.Barcode)
	if err != nil {
		_ = tx.Rollback()
		return nil, err
	}
	req.ProductId = storeProduct.ProductId

	
	if storeProduct.MaxPrice > 0 && storeProduct.RetailPrice > storeProduct.MaxPrice {
		_ = tx.Rollback()
		return nil, domain.RetailPriceAboveMaxPriceError
	}

	// Try to get existing cart item with lock
	cart, err := s.GetCartItemBySaleIdAndSpIdWithLocking(ctx, tx, req.SaleId, req.StoreProductId)
	if err != nil {
		// Cart item doesn't exist, create new one
		res, err := s.createNewCartItem(ctx, tx, req, storeProduct)
		if err != nil {
			_ = tx.Rollback()
			return nil, err
		}
		// commit transaction
		if err = tx.Commit().Error; err != nil {
			s.log.Errorf("could not commit add cart_item transaction: %v", err)
			return nil, domain.InternalServerError
		}
		return res, nil
	}

	// Cart item exists, update quantity
	cart, err = s.updateExistsCartItemQuantity(ctx, tx, cart, storeProduct)
	if err != nil {
		_ = tx.Rollback()
		return nil, err
	}

	// commit transaction
	if err = tx.Commit().Error; err != nil {
		s.log.Errorf("could not commit add cart_item transaction: %v", err)
		return nil, domain.InternalServerError
	}

	return cart, nil
}

func (s *Services) createNewCartItem(ctx context.Context, tx *gorm.DB, req *domain.CartItemRequest, storeProduct *domain.StoreProduct) (*domain.CartItem, error) {
	// check remaining quantity for add cart item
	totalPrice := storeProduct.RetailPrice
	if req.Quantity < 0 || req.UnitQuantity < 0 {
		return nil, domain.InvalidRequestBodyError
	}
	if req.Quantity > 0 || req.UnitQuantity > 0 {
		// body'da miqdor berilgan: quantity pachka + unit_quantity dona, qoldiqdan oshmasligi kerak
		unitPerPack := max(storeProduct.UnitPerPack, 1)
		units := req.Quantity*unitPerPack + req.UnitQuantity
		if units > storeProduct.UnitQuantity {
			return nil, domain.NotEnoughProductError
		}
		req.UnitQuantity = units
		totalPrice = storeProduct.RetailPrice * float64(units) / float64(unitPerPack)
	} else if storeProduct.UnitQuantity >= storeProduct.UnitPerPack {
		req.UnitQuantity = storeProduct.UnitPerPack
	} else if storeProduct.UnitQuantity > 0 {
		req.UnitQuantity = 1
		totalPrice = storeProduct.RetailPrice / float64(storeProduct.UnitPerPack)
	} else {
		return nil, domain.NotEnoughProductError
	}

	var res domain.CartItem
	err := tx.WithContext(ctx).
		Raw(`
		INSERT INTO cart_items(
			store_product_id,
			product_id,
			sale_id,
			employee_id,
			unit_quantity,
			unit_price,
			total_price,
			status,
			barcode,
			is_marking,
			discount_type,
			discount_value
			)
			VALUES (
			?,?,?,?,?,?,?,?,?,?,? ,COALESCE((SELECT COALESCE(discount_percent, 0)
		FROM sale_customer_discounts
			WHERE sale_id = ?
			LIMIT 1),0)
		)
		RETURNING *`,
			req.StoreProductId,
			req.ProductId,
			req.SaleId,
			req.EmployeeId,
			req.UnitQuantity,
			storeProduct.RetailPrice,
			totalPrice,
			constants.GeneralStatusPending,
			req.Barcode,
			storeProduct.IsMarking,
			req.DiscountType,
			req.SaleId,
		).Scan(&res).Error
	if err != nil {
		s.log.Error("could not create cart_item: %v", err)
		return nil, domain.InternalServerError
	}

	return &res, nil
}

// region Get

func (s *Services) FetchCartItems(ctx context.Context, saleId string, limit, offset int) (*domain.CartItemData, error) {
	var res []domain.CartItemResponse
	err := s.db.WithContext(ctx).Raw(`
	WITH ci_amount AS (
		SELECT
			ci.id AS ci_id,
			COALESCE((ci.unit_price*ci.discount_value)/100, 0.00) AS d_amount
		FROM cart_items ci
		JOIN store_products sp ON ci.store_product_id = sp.id
		WHERE ci.sale_id = ?
	)
	SELECT
		ci.id,
		ci.employee_id,
		ci.sale_id,
		ci.store_product_id,
		ci.unit_quantity / p.unit_per_pack AS quantity,
		ci.unit_quantity % p.unit_per_pack AS unit_quantity,
		ci.discount_type,
		ci.discount_value,
		ci.barcode,
		ci.unit_price,
		ci.total_price,
		ci.discount_price,
		ci.marking_count,
		ci.markings,
		ci.skip_auto_order,
		ci.created_at,
		ci.updated_at,
		p.name,
		p.photos,
		p.id as product_id,
		p.unit_per_pack,
		COALESCE(pb2.is_marking, false) AS is_marking,
		sp.is_checking,
		sp.expire_date,
		pb.bonus_amount,
		pb.start_date AS bonus_start_date,
		pb.end_date AS bonus_end_date,
		sp.vat AS vat_percent,

		ROUND(((ci.unit_price - ci_amount.d_amount) * 12) / 112, 2) AS vat_price,
		ROUND((((ci.unit_price - ci_amount.d_amount) * 12) / 112) / p.unit_per_pack, 4) AS unit_vat_price,

		ROUND((sp.vat_price / p.unit_per_pack) * ci.unit_quantity, 2) AS vat,
		ROUND(ci.unit_price / p.unit_per_pack, 2) AS unit_quantity_price,

		sp.unit_quantity / p.unit_per_pack AS quantity_stock,
		(sp.unit_quantity % p.unit_per_pack) AS unit_quantity_stock,

		u.unit_name,
		u.short_name,
		sh.name AS shelf,
		COALESCE(pb2.mxik, sp.mxik, p.mxik) AS class_code,
		COALESCE(pb2.unit_code, sp.unit_code, p.unit_code) AS package_code,
		COALESCE(sp.unit_label, p.unit_label) AS package_name,

		ci_amount.d_amount AS discount_amount,
		ROUND(ci_amount.d_amount / p.unit_per_pack, 4) AS discount_unit_amount,
		ROUND((ci.unit_quantity % p.unit_per_pack)::numeric / p.unit_per_pack, 4) AS unit_amount

	FROM cart_items ci
		JOIN ci_amount ON ci.id = ci_amount.ci_id
		JOIN store_products sp ON ci.store_product_id = sp.id
		JOIN products p ON sp.product_id = p.id
		LEFT JOIN unit_types u ON p.unit_type_id = u.id
		LEFT JOIN shelves sh ON p.shelf_id = sh.id
		LEFT JOIN product_bonuses pb ON p.id = pb.product_id
		LEFT JOIN LATERAL (
			SELECT mxik, unit_code, is_marking
			FROM product_barcodes
			WHERE product_id = p.id
			AND barcode = ci.barcode
			LIMIT 1
		) pb2 ON true
		WHERE ci.sale_id = ?
		ORDER BY ci.created_at DESC 
		LIMIT ? OFFSET ?;
	`, saleId, saleId, limit, offset).Scan(&res).Error
	if err != nil {
		s.log.Errorf("cound not get cart_items by sale(%s) error: %v", saleId, err.Error())
		return nil, domain.InternalServerError
	}

	var data domain.CartItemData
	err = s.db.WithContext(ctx).Raw(`
	SELECT
		SUM(total_price) AS sum,
		SUM(ci.unit_quantity/p.unit_per_pack) AS item_count,
		SUM(ci.discount_amount) AS discount_amount,
		MAX(dc.percent) AS card_percent,
		ROUND(SUM((sp.vat_price / p.unit_per_pack) * ci.unit_quantity), 2) AS vat_sum,
		SUM(total_price) - SUM(ci.discount_amount) as total_amount,
		COUNT(*) AS count
	FROM cart_items ci
	JOIN store_products sp ON sp.id = ci.store_product_id
	JOIN products p ON sp.product_id = p.id
	LEFT JOIN sale_customer_discounts cd ON cd.sale_id = ci.sale_id
	LEFT JOIN discount_cards dc ON cd.customer_id = dc.customer_id
	WHERE  ci.sale_id = ?;`, saleId).
		Scan(&data).Error
	if err != nil {
		s.log.Errorf("could not get cart_item sum amounts: %v", err)
		return nil, err
	}
	if res == nil {
		res = []domain.CartItemResponse{}
	}

	now := time.Now().Add(time.Hour * 5)
	for i := range res {
		if res[i].BonusStartDate != nil && res[i].BonusEndDate != nil {
			if now.Before(*res[i].BonusStartDate) || !now.Before(res[i].BonusEndDate.AddDate(0, 0, 1)) {
				res[i].BonusAmount = 0
			}
		}
	}

	data.Data = res

	return &data, nil
}

// Get cartItem by saleId and storeProductId
func (s *Services) GetCartItemBySaleIdAndSpId(ctx context.Context, tx *gorm.DB, saleId, spId string) (*domain.CartItem, error) {
	var cartItem domain.CartItem
	err := tx.WithContext(ctx).Where("sale_id = ? AND store_product_id = ?", saleId, spId).First(&cartItem).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, domain.NotFoundError
		}
		s.log.Error("could not get cart_item by id: %v", err)
		return nil, domain.InternalServerError
	}

	return &cartItem, nil
}

// Get cartItem by saleId and storeProductId with row-level lock
func (s *Services) GetCartItemBySaleIdAndSpIdWithLocking(ctx context.Context, tx *gorm.DB, saleId, spId string) (*domain.CartItem, error) {
	var cartItem domain.CartItem
	err := tx.WithContext(ctx).
		Where("sale_id = ? AND store_product_id = ?", saleId, spId).
		Clauses(clause.Locking{Strength: "UPDATE"}).
		Take(&cartItem).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, domain.NotFoundError
		}
		s.log.Error("could not get cart_item by id with locking: %v", err)
		return nil, domain.InternalServerError
	}

	return &cartItem, nil
}

// get cart items total amount
func (s *Services) GetCartItemsTotalAmount(ctx context.Context, tx *gorm.DB, saleId string) (*domain.CartItemData, error) {
	var res domain.CartItemData
	err := tx.WithContext(ctx).
		Select(
			"SUM(ci.total_price) AS sum",
			"SUM(ci.unit_quantity/p.unit_per_pack) AS item_count",
			"SUM(ci.discount_amount) AS discount_amount",
			"ROUND(SUM((sp.vat_price / p.unit_per_pack) * ci.unit_quantity), 2) AS vat_sum",
			"SUM(ci.total_price) - SUM(ci.discount_amount) as total_amount",
		).
		Table("cart_items ci").
		Joins("JOIN store_products sp ON ci.store_product_id = sp.id").
		Joins("JOIN products p ON sp.product_id = p.id").
		Where("ci.sale_id = ?", saleId).
		Take(&res).Error
	if err != nil {
		s.log.Errorf("could not get cart_items total_price: %v", err)
		return nil, domain.InternalServerError
	}

	return &res, nil
}

// check order product quantity and return collect cart_item
func (s *Services) GetOrCheckOnlineCartItems(ctx context.Context, storeId string, req []domain.OnlineCartItemRequest, saleId string) ([]domain.CartItemOnlineRequest, error) {
	// store product get query
	query := `
	SELECT
		sp.id,
		sp.product_id,
		COALESCE(osp.retail_price, sp.retail_price) AS retail_price,
		sp.unit_quantity,
		sp.unit_quantity / p.unit_per_pack AS quantity,
		p.name AS product_name,
		p.unit_per_pack,
		p.blister_count
	FROM store_products sp
	JOIN products p ON sp.product_id = p.id
	LEFT JOIN LATERAL (
		SELECT retail_price
		FROM online_products_price
		WHERE product_id = sp.product_id
		AND type = 'uzum'
		ORDER BY created_at DESC
		LIMIT 1
	) osp ON true
	WHERE sp.store_id = ?
	AND sp.product_id = ?
	AND p.unit_per_pack > 0
	AND sp.unit_quantity / p.unit_per_pack >= ?
	ORDER BY sp.unit_quantity DESC
	LIMIT 1;
	`

	cartItems := []domain.CartItemOnlineRequest{}
	for i := range req {
		storeProduct := domain.StoreProductOnline{}
		err := s.db.WithContext(ctx).Raw(query, storeId, req[i].ProductId, req[i].Quantity).Take(&storeProduct).Error
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				s.log.Errorf("no store_product found for product_id: %s", req[i].ProductId)
				return cartItems, domain.NotEnoughProductError
			}
			s.log.Errorf("could not get store_product: %v", err)
			return cartItems, domain.InternalServerError
		}

		if storeProduct.Quantity < float64(req[i].Quantity) { // checking quantity enough or not enough
			return cartItems, domain.NewNotAdditionError(http.StatusConflict, storeProduct.ProductId)
		}
		// req.quantity is in packs (like uzum):
		// example: unit_per_pack = 50, order quantity = 2 -> cart_item.unit_quantity = 2 * 50 = 100
		cartItems = append(cartItems, domain.CartItemOnlineRequest{
			SaleId:         saleId,
			StoreProductId: storeProduct.Id,
			ProductId:      storeProduct.ProductId,
			UnitQuantity:   req[i].Quantity * storeProduct.UnitPerPack,
			UnitPrice:      storeProduct.RetailPrice,
			TotalPrice:     storeProduct.RetailPrice * float64(req[i].Quantity),
		})
	}

	if len(cartItems) == 0 {
		return nil, domain.NotEnoughProductError
	}

	return cartItems, nil
}

func (s *Services) GetCartItems(ctx context.Context, tx *gorm.DB, saleID string) ([]domain.CartItemForDMED, error) {
	var res []domain.CartItemForDMED

	query := `
	SELECT
		ci.id,
		ci.store_product_id,
		ci.unit_quantity / p.unit_per_pack AS quantity,
		ci.unit_quantity % p.unit_per_pack  AS unit_quantity,
		ci.unit_price / p.unit_per_pack as unit_price,
		p.unit_per_pack,
		p.barcode,
		sp.serial_number
	FROM cart_items ci
	JOIN store_products sp ON ci.store_product_id = sp.id
	JOIN products p ON sp.product_id = p.id
	WHERE ci.sale_id = ?
	`
	err := tx.WithContext(ctx).Raw(query, saleID).Scan(&res).Error
	if err != nil {
		s.log.Errorf("could not get cart_items for dmed: %v", err)
		return nil, domain.InternalServerError
	}
	return res, nil
}

func (s *Services) GetCartItemById(ctx context.Context, id string) (*domain.CartItem, error) {
	var cartItem domain.CartItem
	err := s.db.First(&cartItem, "id = ?", id).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, domain.NotFoundError
		}
		s.log.Errorf("could not get cart_item by id error: %v", err)
		return nil, domain.InternalServerError
	}
	return &cartItem, nil
}

func (s *Services) GetCartItemByIdWithLocking(ctx context.Context, tx *gorm.DB, id string) (*domain.CartItem, error) {
	var cartItem domain.CartItem
	err := tx.WithContext(ctx).Take(&cartItem, "id = ?", id).Clauses(clause.Locking{Strength: "UPDATE"}).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, domain.NotFoundError
		}
		s.log.Errorf("could not get cart_item by id error: %v", err)
		return nil, domain.InternalServerError
	}
	return &cartItem, nil
}

func (s *Services) getCartItemWithProducts(ctx context.Context, tx *gorm.DB, saleId string) ([]domain.CartItemResponse, error) {
	var cartItems []domain.CartItemResponse
	err := tx.
		WithContext(ctx).
		Select(
			"ci.id",
			"ci.sale_id",
			"ci.store_product_id",
			"ci.unit_quantity % p.unit_per_pack AS unit_quantity",
			"ci.unit_quantity / p.unit_per_pack AS quantity",
			"ci.unit_price",
			"ci.total_price",
			"ci.discount_type",
			"ci.discount_value",
			"ci.discount_amount",
			"ci.discount_price",
			"ci.created_at",
			"ci.updated_at",
			"p.name",
			"p.barcode",
		).
		Table("cart_items ci").
		Joins("JOIN store_products sp ON ci.store_product_id = sp.id").
		Joins("JOIN products p ON sp.product_id = p.id").
		Where("sale_id = ?", saleId).
		Find(&cartItems).Error
	if err != nil {
		s.log.Errorf("could not get cart_items by sale(%s) error: %v", saleId, err)
		return nil, domain.InternalServerError
	}

	return cartItems, nil
}

func (s *Services) getCartItemsByIds(ctx context.Context, ids []string) ([]domain.CartItem, error) {
	var cartItems []domain.CartItem
	err := s.db.
		WithContext(ctx).
		Where("id IN (?)", ids).
		Find(&cartItems).Error
	if err != nil {
		s.log.Errorf("could not get cart_items by ids error: %v", err)
		return nil, domain.InternalServerError
	}

	return cartItems, nil
}

// region Update

func (s *Services) UpdateCartItemField(field string, value string, idField, idValue string) (*domain.CartItem, error) {
	var res domain.CartItem
	err := s.db.Raw(`UPDATE cart_items SET `+field+` = ? WHERE `+idField+` = ? RETURNING *`, value, idValue).Scan(&res).Error
	if err != nil {
		return nil, err
	}
	return &res, nil
}

func (s *Services) updateExistsCartItemQuantity(ctx context.Context, tx *gorm.DB, req *domain.CartItem, storeProduct *domain.StoreProduct) (*domain.CartItem, error) {
	quantity := 0
	totalPrice := 0.00
	// check remaining quantity for add cart item
	if storeProduct.UnitQuantity >= req.UnitQuantity+storeProduct.UnitPerPack {
		quantity += storeProduct.UnitPerPack
		totalPrice += req.UnitPrice
	} else if storeProduct.UnitQuantity > 0 && storeProduct.UnitQuantity < req.UnitQuantity {
		quantity += 1
		totalPrice += ((req.UnitPrice * 100) / float64(storeProduct.UnitPerPack)) / 100
	} else {
		return nil, domain.NotEnoughProductError
	}

	res, err := s.IncrementCartItemQuantity(ctx, tx, req.Id, quantity, totalPrice)
	if err != nil {
		return nil, err
	}

	return res, nil
}

func (s *Services) UpdateCartItemDiscount(ctx context.Context, saleId string, req *domain.CartItemDiscountRequest) error {
	// start transaction for update cart_items discount
	tx := s.db.Begin()
	defer func() {
		if r := recover(); r != nil {
			_ = tx.Rollback()
		}
	}()
	// Get sale with row-level lock
	sale, err := s.GetSaleByIdWithLocking(ctx, tx, saleId)
	if err != nil {
		_ = tx.Rollback()
		return err
	}

	// check sale status
	if !utils.In(sale.Stage, constants.PendingSaleStages...) {
		_ = tx.Rollback()
		return domain.SaleIsClosedError
	}

	// Get cart item total data
	cartItemTotal, err := s.GetCartItemsTotalAmount(ctx, tx, saleId)
	if err != nil {
		_ = tx.Rollback()
		return err
	}

	// validate discount type
	if req.DiscountType != constants.DiscountTypePercent && req.DiscountType != constants.PaymentTypeCash {
		_ = tx.Rollback()
		return domain.InvalidRequestBodyError
	}

	// validate sum with discount value
	if req.DiscountType == constants.PaymentTypeCash && cartItemTotal.TotalAmount < req.DiscountValue {
		_ = tx.Rollback()
		return domain.InvalidRequestBodyError
	}

	cartItems, err := s.getCartItemWithProducts(ctx, tx, saleId)
	if err != nil {
		_ = tx.Rollback()
		return err
	}

	// check discount type with percent or cash
	var discountPercent float64
	for i := range cartItems {
		if req.DiscountValue == 0 {
			cartItems[i].DiscountAmount = 0
			discountPercent = 0
		} else if req.DiscountType == constants.DiscountTypePercent && req.DiscountValue <= 100 {
			cartItems[i].DiscountAmount = cartItems[i].UnitPrice * req.DiscountValue / 100
			discountPercent = req.DiscountValue
		} else if req.DiscountType == constants.PaymentTypeCash {
			// a = 1100 b = 1200  d = 900         / a, b items, d - discount sum
			// x = (d / (a + b)) * a = (900 / (1100 + 1200)) * 1100 = 430.47
			// y = (d / (a + b)) * b = (900 / (1100 + 1200)) * 1200 = 469.56
			// percent1 = (1 - (430.47/1100)) * 100 = 60.87 \___  60.87% discount
			// percent2 = (1 - (469.56/1200)) * 100 = 60.87 /
			discountPrice := (req.DiscountValue / cartItemTotal.Sum) * cartItems[i].UnitPrice
			discountPercent = 1 - (discountPrice/cartItems[i].UnitPrice)*100
			cartItems[i].DiscountAmount = cartItems[i].UnitPrice - discountPrice
		} else {
			_ = tx.Rollback()
			return domain.InvalidRequestBodyError
		}
		err = tx.WithContext(ctx).
			Exec(`
		UPDATE cart_items
		SET
			discount_type = ?,
			discount_value = ?,
			discount_price = (CASE WHEN ? = 0 THEN 0 ELSE unit_price - ? END)
		WHERE id = ?`,
				req.DiscountType,
				discountPercent,
				req.DiscountValue,
				cartItems[i].DiscountAmount,
				cartItems[i].ID).Error
		if err != nil {
			_ = tx.Rollback()
			s.log.Errorf("could not update cart_items discount: %v", err)
			return domain.InternalServerError
		}
	}
	// commit transaction
	if err = tx.Commit().Error; err != nil {
		s.log.Errorf("could not commit update cart_items discount transaction: %v", err)
		return domain.InternalServerError
	}

	return nil
}

func (s *Services) UpdateCartItemQuantity(ctx context.Context, req *domain.CartItemUpdateUnit) (map[string]any, error) {
	if req.Quantity < 0 || req.UnitQuantity < 0 {
		return nil, domain.InvalidRequestBodyError
	}

	// start transaction for update cart_items discount
	tx := s.db.Begin()
	defer func() {
		if r := recover(); r != nil {
			_ = tx.Rollback()
		}
	}()
	// get cart_item before update
	cartItem, err := s.GetCartItemByIdWithLocking(ctx, tx, req.Id)
	if err != nil {
		_ = tx.Rollback()
		return nil, err
	}

	sale, err := s.GetSaleByIdWithLocking(ctx, tx, cartItem.SaleId)
	if err != nil {
		_ = tx.Rollback()
		return nil, err
	}

	// check sale status
	if !utils.In(sale.Stage, constants.NotFishishedStages...) {
		_ = tx.Rollback()
		return nil, domain.SaleIsClosedError
	}

	// block selling while the store's latest inventory is not finished
	if err = s.checkLastInventoryCompleted(ctx, tx, sale.StoreId); err != nil {
		_ = tx.Rollback()
		return nil, err
	}

	// get store_product by id
	storeProduct, err := s.GetStoreProductById(ctx, tx, req.StoreProductId)
	if err != nil {
		_ = tx.Rollback()
		return nil, err
	}

	// total remaining unit_quantity -> cart + store_product
	ostatok := storeProduct.UnitQuantity

	// total unit_quantity requested
	reqUnitQuantity := req.UnitQuantity + (req.Quantity * storeProduct.UnitPerPack)

	// validate quantity enough or no
	if sale.SaleType == constants.SaleTypeSale && ostatok < reqUnitQuantity {
		_ = tx.Rollback()
		return nil, domain.NotEnoughProductError
	}

	updateQuantity := reqUnitQuantity - cartItem.UnitQuantity

	// compare old and new quantities
	isIncrease := updateQuantity > 0
	quantityDiff := req.Quantity - (cartItem.UnitQuantity / storeProduct.UnitPerPack)
	unitQuantityDiff := req.UnitQuantity - (cartItem.UnitQuantity % storeProduct.UnitPerPack)

	// calculate cart_item total_price
	totalPrice := (((storeProduct.RetailPrice * 100) / float64(storeProduct.UnitPerPack)) * float64(updateQuantity)) / 100

	_, err = s.IncrementCartItemQuantity(ctx, tx, req.Id, updateQuantity, totalPrice)
	if err != nil {
		_ = tx.Rollback()
		return nil, err
	}

	// updated response
	response := map[string]any{
		"id":                 req.Id,
		"store_product_id":   req.StoreProductId,
		"increase":           isIncrease,
		"quantity":           req.Quantity,
		"unit_quantity":      req.UnitQuantity,
		"unit_per_pack":      storeProduct.UnitPerPack,
		"quantity_diff":      quantityDiff,
		"unit_quantity_diff": unitQuantityDiff,
	}
	// commit transaction
	if err = tx.Commit().Error; err != nil {
		s.log.Errorf("could not commit update cart_item transaction: %v", err)
		return nil, domain.InternalServerError
	}

	return response, nil

}

func (s *Services) UpdateCartItemQuantityTemporary(ctx context.Context, req *domain.CartItemUpdateUnit) (map[string]any, error) {
	// get cart_item before update
	cartItem, err := s.GetCartItemById(ctx, req.Id)
	if err != nil {
		return nil, err
	}

	// sale, err := s.GetSaleById(ctx, cartItem.SaleId)
	// if err != nil {
	//   return nil, err
	// }

	// // check sale status
	// if !utils.In(sale.Stage, constants.PendingSaleStages...) {
	//   return nil, domain.SaleIsClosedError
	// }

	// get store_product by id
	storeProduct, err := s.GetStoreProductById(ctx, s.db, req.StoreProductId)
	if err != nil {
		return nil, err
	}

	// // total remaining unit_quantity -> cart + store_product
	// ostatok := storeProduct.UnitQuantity

	// total unit_quantity requested
	reqUnitQuantity := req.UnitQuantity + (req.Quantity * storeProduct.UnitPerPack)

	// // validate quantity enough or no
	// if ostatok < reqUnitQuantity {
	//   return nil, domain.NotEnoughProductError
	// }

	updateQuantity := reqUnitQuantity - cartItem.UnitQuantity

	// compare old and new quantities
	isIncrease := updateQuantity > 0
	quantityDiff := req.Quantity - (cartItem.UnitQuantity / storeProduct.UnitPerPack)
	unitQuantityDiff := req.UnitQuantity - (cartItem.UnitQuantity % storeProduct.UnitPerPack)

	// calculate cart_item total_price
	totalPrice := (((storeProduct.RetailPrice * 100) / float64(storeProduct.UnitPerPack)) * float64(updateQuantity)) / 100

	_, err = s.IncrementCartItemQuantity(ctx, s.db, req.Id, updateQuantity, totalPrice)
	if err != nil {
		return nil, err
	}

	// updated response
	response := map[string]any{
		"id":                 req.Id,
		"store_product_id":   req.StoreProductId,
		"increase":           isIncrease,
		"quantity":           req.Quantity,
		"unit_quantity":      req.UnitQuantity,
		"unit_per_pack":      storeProduct.UnitPerPack,
		"quantity_diff":      quantityDiff,
		"unit_quantity_diff": unitQuantityDiff,
	}

	return response, nil

}

func (s *Services) UpdateCartItemMarkings(ctx context.Context, id string, req *domain.AppendMarkingRequest) error {
	// get cart item
	cartItem, err := s.GetCartItemById(ctx, id)
	if err != nil {
		return err
	}

	// get sale
	sale, err := s.GetSaleById(ctx, cartItem.SaleId)
	if err != nil {
		return err
	}

	// check if sale is completed
	// check sale status
	// stage 8 (to'lov o'tgan, savdo hali yakunlanmagan) da ham markirovka qo'shish mumkin.
	if !utils.In(sale.Stage, constants.PendingSaleStages...) && sale.Stage != constants.SaleStagePayFinished {
		return domain.SaleIsClosedError
	}

	// check duplicate
	// if utils.In(req.Marking, cartItem.Markings...) {
	// 	return domain.AlreadyExistsError
	// }

	storeId := req.StoreId
	if storeId == "" {
		storeId = sale.StoreId
	}

	// NEW_EPOS do'konda markirovka xatolari (sotilgan, yetmaydi, boshqa aptekada ochilgan) skanerni
	// to'xtatmaydi: markirovka qo'shiladi, holati javobda (marking_unit_sale, xtrace) qaytadi.
	newEpos, err := s.isNewEposStore(ctx, s.db, storeId)
	if err != nil {
		return err
	}

	if !newEpos {
		// check if marking is already sold in a finished sale
		if err = s.checkMarkingNotSold(ctx, s.db, req.Marking, storeId); err != nil {
			return err
		}

		// check marking: sold in another store, fully sold or not enough units for this cart item
		if err = s.checkMarkingCanCover(ctx, s.db, cartItem, req.Marking, storeId); err != nil {
			return err
		}
	}

	// append new marking
	err = s.db.Model(&cartItem).Update("markings", gorm.Expr("array_append(markings, ?)", req.Marking)).Error
	if err != nil {
		s.log.Errorf("could not update cart_item markings: %v", err)
		return domain.InternalServerError
	}

	return nil
}


func (s *Services) checkEmployeeIsInStore(ctx context.Context, employeeId string) error {
	if employeeId == "" {
		return nil
	}

	lastEventType, err := s.GetTodayLastAttendanceEventType(ctx, employeeId)
	if err != nil {
		return err
	}

	if lastEventType == domain.AttendanceEventCheckOut {
		return domain.AttendanceNotInStoreError
	}

	return nil
}

// checkLastInventoryCompleted: do'konning eng oxirgi pereuchyoti (imports.entry_type = 2)
// completed yoki canceled bo'lmasa savdoga yo'l qo'yilmaydi.
func (s *Services) checkLastInventoryCompleted(ctx context.Context, tx *gorm.DB, storeId string) error {
	query := `
	SELECT
		status
	FROM imports
	WHERE store_id = ?
		AND entry_type = ?
	ORDER BY created_at DESC
	LIMIT 1;`

	var status string
	result := tx.WithContext(ctx).Raw(query, storeId, constants.ProductMovementInventory).Scan(&status)
	if result.Error != nil {
		s.log.Errorf("could not check last inventory of store(%s): %v", storeId, result.Error)
		return domain.InternalServerError
	}
	if result.RowsAffected == 0 || status == constants.GeneralStatusCompleted || status == constants.GeneralStatusCanceled {
		return nil
	}

	return domain.ActiveInventoryError
}

// checkMarkingNotSold: donalanmaydigan dorining markirovkasi sotilgan holatda bo'lsa xato beradi.
// NEW_EPOS do'konda faqat bloklangani tekshiriladi: imkoniyati (extra_quantity) qolgan markirovkani
// sotilgan bo'lsa ham yana sotish mumkin. Boshqa do'konlarda eski logika.
func (s *Services) checkMarkingNotSold(ctx context.Context, tx *gorm.DB, marking, storeId string) error {
	if marking == "" {
		return nil
	}

	newEpos, err := s.isNewEposStore(ctx, tx, storeId)
	if err != nil {
		return err
	}

	if newEpos {
		var blocked bool
		err = tx.WithContext(ctx).Raw(`
		SELECT EXISTS (
			SELECT 1 FROM marking_unit_sales
			WHERE marking = ? AND is_blocked
		)`, marking).Scan(&blocked).Error
		if err != nil {
			s.log.Errorf("could not check blocked marking(%s): %v", marking, err)
			return domain.InternalServerError
		}
		if !blocked {
			return nil
		}
	}

	saleNumber, err := s.getMarkingSoldSaleNumber(ctx, tx, marking)
	if err != nil {
		return err
	}
	if saleNumber == 0 {
		return nil
	}

	return domain.NewError(
		domain.MarkingAlreadySoldError.Code,
		fmt.Sprintf("%s:%d", domain.MarkingAlreadySoldError.Message, saleNumber),
	)
}

// getMarkingSoldSaleNumber: markirovka hozir sotilgan holatda bo'lsa o'sha savdo raqami, aks holda 0.
// Vozvrat alohida sales qatori bo'lib, sale_number original savdo bilan bir xil qoladi:
// sotuv — stage 9, vozvrat — stage 11 va uning completed_at'i kechroq. Shuning uchun shu
// markirovka uchragan qatorlardan completed_at bo'yicha eng oxirgisi olinadi:
//
//	stage 11 — mahsulot qaytarilgan, markirovkani qayta sotsa bo'ladi;
//	stage 9  — hali sotilgan holatda.
//
// Qisman vozvratda ham to'g'ri ishlaydi: vozvrat qatoriga faqat qaytarilgan cart_item'lar
// markirovkasi bilan ko'chiriladi, qaytarilmagan markirovka esa stage 9 da qolaveradi.
func (s *Services) getMarkingSoldSaleNumber(ctx context.Context, tx *gorm.DB, marking string) (int, error) {
	query := `
	SELECT
		s.sale_number,
		s.stage
	FROM cart_items AS ci
	JOIN sales AS s ON s.id = ci.sale_id
	JOIN products AS p ON p.id = ci.product_id
	WHERE ci.markings @> ARRAY[?]::text[]
		AND s.stage IN (?, ?)
		AND p.unit_per_pack = 1
	ORDER BY s.completed_at DESC NULLS LAST, s.stage DESC
	LIMIT 1;`

	var res struct {
		SaleNumber int
		Stage      int
	}
	result := tx.WithContext(ctx).
		Raw(query, marking, constants.SaleStageFinished, constants.SaleStageReturnedFinish).
		Scan(&res)
	if result.Error != nil {
		s.log.Errorf("could not check sold marking: %v", result.Error)
		return 0, domain.InternalServerError
	}
	// hech qayerda uchramadi yoki oxirgi holati vozvrat
	if result.RowsAffected == 0 || res.Stage == constants.SaleStageReturnedFinish {
		return 0, nil
	}

	return res.SaleNumber, nil
}

func (s *Services) IncrementCartItemQuantity(ctx context.Context, tx *gorm.DB, id string, quantity int, totalPrice float64) (*domain.CartItem, error) {
	var res domain.CartItem
	query := `UPDATE cart_items SET unit_quantity = unit_quantity + ?, total_price = total_price + ?, updated_at = NOW() WHERE id = ? RETURNING *`
	err := tx.WithContext(ctx).Raw(query, quantity, totalPrice, id).Scan(&res).Error
	if err != nil {
		s.log.Errorf("could not increment cart_item quantity: %v", err)
		return nil, domain.InternalServerError
	}
	return &res, nil
}

// add marking count and markings to cart items
//
// FinalSale so'rovidagi marking_data har bir element uchun cart_item id (id),
// marking_count va marking_list olib keladi — hammasi bitta UPDATE bilan yoziladi.
// marking_list bo'sh kelgan qatorda markings tegilmaydi (COALESCE): savdo davomida
// "append marking" orqali yig'ilgan kodlar finalize paytida o'chib ketmasligi kerak.
func (s *Services) updateCartItemsMarkingCount(ctx context.Context, tx *gorm.DB, req []domain.MarkingData) error {
	if len(req) == 0 {
		return nil
	}

	// Build VALUES part: (?::uuid, ?::int, ARRAY[?,?]::text[]), ...
	// Marking kodlari ARRAY[] ichida alohida matn parametr bo'lib ketadi — massivni
	// bitta parametr qilib yuborish drayverdagi kodlashga bog'lanib qolardi.
	valueStrings := make([]string, 0, len(req))
	args := make([]any, 0, len(req)*3)
	for _, r := range req {
		if r.Id == "" {
			continue
		}

		// bo'sh ro'yxat NULL bo'lishi kerak, aks holda markings "{}" ga tozalanardi
		markings := "NULL::text[]"
		if len(r.MarkingList) > 0 {
			markings = "ARRAY[" + strings.TrimSuffix(strings.Repeat("?,", len(r.MarkingList)), ",") + "]::text[]"
		}

		valueStrings = append(valueStrings, fmt.Sprintf("(?::uuid, ?::int, %s)", markings))
		args = append(args, r.Id, r.MarkingCount)
		for _, m := range r.MarkingList {
			args = append(args, m)
		}
	}

	if len(valueStrings) == 0 {
		return nil
	}

	query := fmt.Sprintf(`
		UPDATE
			cart_items AS c
		SET
			marking_count = v.marking_count,
			markings      = COALESCE(v.markings, c.markings)
		FROM (
			VALUES %s
		) AS v(id, marking_count, markings)
		WHERE c.id = v.id;
	`, strings.Join(valueStrings, ","))

	// Execute raw SQL
	err := tx.WithContext(ctx).Exec(query, args...).Error
	if err != nil {
		s.log.Error("could not update cart_item marking_count: %v", err)
		return domain.InternalServerError
	}

	return nil
}

func (s *Services) updateCartItemDiscountValue(ctx context.Context, tx *gorm.DB, percent int, saleId string) error {
	err := tx.WithContext(ctx).Exec(`UPDATE cart_items SET discount_type = ?, discount_value = ? WHERE sale_id = ?;
	`, constants.DiscountTypePercent, percent, saleId).Error
	if err != nil {
		s.log.Errorf("could not update cart_item discount_value and type: %v", err)
		return domain.InternalServerError
	}
	return nil
}

// region Delete

func (s *Services) DeleteCartItem(ctx context.Context, id string) error {
	// start transaction for delete cart_item
	tx := s.db.Begin()
	defer func() {
		if r := recover(); r != nil {
			_ = tx.Rollback()
		}
	}()

	// Get cart item with lock
	cartItem, err := s.GetCartItemByIdWithLocking(ctx, tx, id)
	if err != nil {
		_ = tx.Rollback()
		return err
	}

	// Get sale with lock
	sale, err := s.GetSaleByIdWithLocking(ctx, tx, cartItem.SaleId)
	if err != nil {
		_ = tx.Rollback()
		return err
	}

	// check sale stage
	if !utils.In(sale.Stage, constants.NotFishishedStages...) {
		_ = tx.Rollback()
		return domain.SaleIsClosedError
	}

	// delete cart_item
	err = s.deleteCartItemByIds(ctx, tx, []string{id})
	if err != nil {
		_ = tx.Rollback()
		return err
	}

	// commit transaction
	if err = tx.Commit().Error; err != nil {
		s.log.Errorf("could not commit delete cart_item transaction: %v", err)
		return domain.InternalServerError
	}

	return nil
}

func (s *Services) DeleteCartItemMarkings(ctx context.Context, id string, req *domain.AppendMarkingRequest) error {
	// get cart item
	cartItem, err := s.GetCartItemById(ctx, id)
	if err != nil {
		return err
	}

	// get sale
	sale, err := s.GetSaleById(ctx, cartItem.SaleId)
	if err != nil {
		return err
	}

	// check if sale is completed
	// check sale status
	if !utils.In(sale.Stage, constants.PendingSaleStages...) {
		return domain.SaleIsClosedError
	}

	// remove marking
	err = s.db.Model(&cartItem).Update("markings", gorm.Expr("array_remove(markings, ?)", req.Marking)).Error
	if err != nil {
		s.log.Errorf("could not remove markings: %v", err)
		return domain.InternalServerError
	}

	return nil
}

func (s *Services) CheckCartItemMarking(ctx context.Context, req *domain.CartItemCheckMarkingRequest) (bool, error) {
	
	
	var result domain.BarcodeResponse
	err := s.db.WithContext(ctx).Table("product_barcodes pb").
		Select("pb.id, pb.barcode").
		Where("pb.product_id = ? AND pb.barcode = ? AND pb.status = 'completed' AND pb.mxik is not null AND pb.unit_code is not null", req.ProductId, req.Barcode).
		Order("pb.created_at desc").
		Limit(1).
		Scan(&result).Error
	if err != nil {
		s.log.Errorf("could not check cart_item marking barcode: %v", err)
		return false, domain.InternalServerError
	}

	if result.Id == "" {
		return false, nil
	}

	err = s.db.WithContext(ctx).Exec("UPDATE cart_items SET barcode = ? WHERE id = ?", req.Barcode, req.CartItemId).Error
	if err != nil {
		s.log.Errorf("could not update cart_item barcode: %v", err)
		return false, domain.InternalServerError
	}

	return true, nil
}

func (s *Services) deleteCartItemByIds(ctx context.Context, tx *gorm.DB, id []string) error {
	// an uzum order item may hold reserved stock — give it back before the row is gone
	if err := s.releaseReservedStock(ctx, tx, "", id); err != nil {
		return err
	}

	err := tx.WithContext(ctx).Delete(&domain.CartItem{}, "id IN (?)", id).Error
	if err != nil {
		s.log.Errorf("could not delete cart_item: %v", err)
		return domain.InternalServerError
	}
	return nil
}

func (s *Services) DeleteCartItems(ctx context.Context, ids []string) error {
	// start transaction for delete cart_items
	tx := s.db.Begin()
	defer func() {
		if r := recover(); r != nil {
			_ = tx.Rollback()
		}
	}()

	// getting cart item
	cartItems, err := s.getCartItemsByIds(ctx, ids)
	if err != nil {
		_ = tx.Rollback()
		return err
	}

	if len(cartItems) == 0 {
		_ = tx.Rollback()
		return domain.NotFoundError
	}

	// Get sale with lock
	sale, err := s.GetSaleByIdWithLocking(ctx, tx, cartItems[0].SaleId)
	if err != nil {
		_ = tx.Rollback()
		return err
	}

	// check sale status
	if !utils.In(sale.Stage, constants.PendingSaleStages...) {
		_ = tx.Rollback()
		return domain.SaleIsClosedError
	}

	err = s.deleteCartItemByIds(ctx, tx, ids)
	if err != nil {
		_ = tx.Rollback()
		return err
	}

	// commit transaction
	if err = tx.Commit().Error; err != nil {
		s.log.Errorf("could not commit delete cart_items transaction: %v", err)
		return domain.InternalServerError
	}

	return nil
}
