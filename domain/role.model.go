package domain

import (
	"strings"
	"time"

	"github.com/pharma-crm-backend/domain/constants"
	"github.com/pharma-crm-backend/pkg/utils"
)

// Role type slugs — shared vocabulary for roles.role_type and employees.role_type.
const (
	RoleTypeHeadPharmacist       = "head_pharmacist"        // Заведующий
	RoleTypePharmacist           = "pharmacist"             // Фармацевт
	RoleTypeRegionalSalesManager = "regional_sales_manager" // РОП
	RoleTypeIntern               = "intern"                 // Стажер
	RoleTypeOperator             = "operator"               // Оператор
	RoleTypeFounder              = "founder"                // Учредитель
	RoleTypeAccountant           = "accountant"             // Бухгалтер
	RoleTypeOperationsDirector   = "operations_director"    // Операционный директор
	RoleTypeAutoOrderManager     = "auto_order_manager"     // Менеджер автозаказов
	RoleTypeReturnsManager       = "returns_manager"        // Менеджер по возвратам
	RoleTypeTechnicalSupport     = "tech_support"           // Техподдержка
	RoleTypeHeadPharmacistIntern = "head_pharmacist_intern" // Стажер заведующего
	RoleTypePharmacyAssistant    = "pharmacy_assistant"     // Помощник фармацевта
	RoleTypePharmacistAssistant  = "pharmacist_assistant"   // Помощник фармацевта — this is the slug actually stored in the database
	RoleTypeConsultant           = "consultant"             // Консультант
	// RoleTypePrivilegedEmployee — privileged employee. Not linked to
	// store_target at all (gets no employee_targets, plan tiers are not used),
	// does not pass face-id, does not sell, gets no bonus. Paid only from the
	// store turnover: store_sales_amount × employees.kpi_percent / 100
	// (turnover is divided by 1.12 when kpi_bez_nds is set). No base salary.
	RoleTypePrivilegedEmployee = "privileged_employee" // Привилегированный сотрудник
)

// PrivilegedEmployeeSQL — SQL condition checking that a column equals the
// privileged employee role_type. Case and surrounding spaces are ignored;
// a NULL role_type yields false (safe to use with NOT).
// column — the role_type column or expression, e.g. "e.role_type".
func PrivilegedEmployeeSQL(column string) string {
	return "(LOWER(TRIM(COALESCE(" + column + ", ''))) = '" + RoleTypePrivilegedEmployee + "')"
}

// restrictedRoleListViewers — employees with these role_types (by
// employees.role_type) do not see the full role list.
var restrictedRoleListViewers = map[string]struct{}{
	RoleTypeOperator:         {},
	RoleTypeTechnicalSupport: {},
}

// RoleListVisibleRoleTypes — roles.role_type values a restricted employee can
// see in GET /role/list.
var RoleListVisibleRoleTypes = []string{
	RoleTypeHeadPharmacist,
	RoleTypePharmacist,
	RoleTypeRegionalSalesManager,
	RoleTypeIntern,
}

// IsRopAptekaRoleType — reports whether the given employees.role_type is a РОП
// (pharmacy ROP). The database holds two spellings: older rows use
// constants.RoleRopApteka ("ROP_APTEKA"), the new role_type vocabulary uses
// RoleTypeRegionalSalesManager ("regional_sales_manager").
func IsRopAptekaRoleType(employeeRoleType string) bool {
	switch strings.ToLower(strings.TrimSpace(employeeRoleType)) {
	case strings.ToLower(constants.RoleRopApteka), RoleTypeRegionalSalesManager:
		return true
	default:
		return false
	}
}

// IsRestrictedRoleListViewer — reports whether the role list for the given
// employees.role_type must be limited to RoleListVisibleRoleTypes.
func IsRestrictedRoleListViewer(employeeRoleType string) bool {
	_, ok := restrictedRoleListViewers[strings.ToLower(strings.TrimSpace(employeeRoleType))]
	return ok
}

type Role struct {
	Id              string     `gorm:"id" json:"id"`
	PublicID        int        `gorm:"public_id" json:"public_id"`
	Name            string     `gorm:"name" json:"name"`
	PermissionCount int        `gorm:"permission_count" json:"permission_count"`
	Description     string     `gorm:"description" json:"description"`
	RoleType        *string    `gorm:"column:role_type" json:"role_type"`
	CreatedAt       *time.Time `gorm:"created_at" json:"created_at"`
	UpdatedAt       *time.Time `gorm:"updated_at" json:"updated_at"`
}

// RoleRequest structure for create, update
type RoleRequest struct {
	Id          string              `gorm:"id" json:"-"`
	Name        string              `gorm:"name" json:"name"`
	Description string              `gorm:"description" json:"description"`
	RoleType    *string             `gorm:"column:role_type" json:"role_type" binding:"omitempty,max=55" example:"CASHIER"`
	Permissions []RolePermissionReq `json:"permissions"`
}

// RoleUpdateRequest structure for update.
// If RoleType is not given (omitted or null), the existing value is kept.
type RoleUpdateRequest struct {
	Name        string              `gorm:"name" json:"name"`
	Description string              `gorm:"description" json:"description"`
	RoleType    *string             `gorm:"column:role_type" json:"role_type" binding:"omitempty,max=55" example:"CASHIER"`
	Permissions []RolePermissionReq `gorm:"-" json:"permissions"`
}

// RolePermissionRequest structure for create, update
type RolePermissionReq struct {
	RoleID       string   `gorm:"role_id" json:"-"`
	PermissionId string   `gorm:"permission_id" json:"parent_id"`
	IsActive     bool     `gorm:"is_active" json:"is_active"`
	ChildIds     []string `json:"children_ids"`
}

type RoleRef struct {
	Id   string `json:"id"`
	Name string `json:"name"`
}

type PermissionWithRoles struct {
	Id          string                `json:"id"`
	Name        string                `json:"name"`
	Description string                `json:"description"`
	Key         string                `json:"key"`
	Route       string                `json:"route"`
	Type        string                `json:"type"`
	ParentId    string                `json:"parent_id"`
	Method      utils.StringArray     `json:"method"`
	Roles       []RoleRef             `json:"roles"`
	Children    []PermissionWithRoles `json:"children"`
}

type MainPermWithRoles struct {
	ID          string                `json:"id"`
	Key         string                `json:"key"`
	Name        string                `json:"name"`
	Description string                `json:"description"`
	Permissions []PermissionWithRoles `json:"permissions"`
}
