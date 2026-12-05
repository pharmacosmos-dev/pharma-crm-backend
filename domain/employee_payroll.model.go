package domain

import (
	"fmt"
	"time"

	"github.com/lib/pq"
)

// EmployeePayroll — xodimning oylik ish haqi vedomosti (bir xodimga oyiga bitta qator).
// Summalar hisoblanganda: gross_salary_amount = actual_salary + kpi_amount + bonus_amount,
// net_pay_amount = gross_salary_amount - (advance_* + deduction_*).
type EmployeePayroll struct {
	Id               string  `json:"id" gorm:"column:id;primaryKey"`
	EmployeeId       string  `json:"employee_id" gorm:"column:employee_id"`
	StoreId          *string `json:"store_id" gorm:"column:store_id"`
	PositionSnapshot string  `json:"position_snapshot" gorm:"column:position_snapshot"`
	ExperienceYears  float64 `json:"experience_years" gorm:"column:experience_years"`
	WorkedHours      float64 `json:"worked_hours" gorm:"column:worked_hours"`
	AvgMonthlyHours  float64 `json:"avg_monthly_hours" gorm:"column:avg_monthly_hours"`

	SalaryRateAmount      float64 `json:"salary_rate_amount" gorm:"column:salary_rate_amount"`
	ActualSalaryAmount    float64 `json:"actual_salary_amount" gorm:"column:actual_salary_amount"`
	IndividualSalesAmount float64 `json:"individual_sales_amount" gorm:"column:individual_sales_amount"`

	StoreTargetId    *string `json:"store_target_id" gorm:"column:store_target_id"`
	StorePlanAmount  float64 `json:"store_plan_amount" gorm:"column:store_plan_amount"`
	StoreSalesAmount float64 `json:"store_sales_amount" gorm:"column:store_sales_amount"`

	PlanKpiPercent     float64 `json:"plan_kpi_percent" gorm:"column:plan_kpi_percent"`
	EmployeeKpiPercent float64 `json:"employee_kpi_percent" gorm:"column:employee_kpi_percent"`
	KpiPercent         float64 `json:"kpi_percent" gorm:"column:kpi_percent"`
	KpiAmount          float64 `json:"kpi_amount" gorm:"column:kpi_amount"`

	BonusAmount       float64 `json:"bonus_amount" gorm:"column:bonus_amount"`
	GrossSalaryAmount float64 `json:"gross_salary_amount" gorm:"column:gross_salary_amount"`

	AdvanceCardAmount float64 `json:"advance_card_amount" gorm:"column:advance_card_amount"`
	AdvanceCashAmount float64 `json:"advance_cash_amount" gorm:"column:advance_cash_amount"`

	DeductionTermAmount    float64 `json:"deduction_term_amount" gorm:"column:deduction_term_amount"`
	DeductionRecountAmount float64 `json:"deduction_recount_amount" gorm:"column:deduction_recount_amount"`
	DeductionFineAmount    float64 `json:"deduction_fine_amount" gorm:"column:deduction_fine_amount"`

	NetPayAmount float64 `json:"net_pay_amount" gorm:"column:net_pay_amount"`

	Status     string  `json:"status" gorm:"column:status"`
	ApprovedBy *string `json:"approved_by" gorm:"column:approved_by"`
	Month      int     `json:"month" gorm:"column:month"`
	Year       int     `json:"year" gorm:"column:year"`

	CreatedAt   *time.Time `json:"created_at" gorm:"column:created_at"`
	UpdatedAt   *time.Time `json:"updated_at" gorm:"column:updated_at"`
	CompletedAt *time.Time `json:"completed_at" gorm:"column:completed_at"`

	Employee    *Employee    `json:"employee,omitempty" gorm:"foreignKey:EmployeeId"`
	Store       *Store       `json:"store,omitempty" gorm:"foreignKey:StoreId"`
	StoreTarget *StoreTarget `json:"store_target,omitempty" gorm:"foreignKey:StoreTargetId"`
	Approver    *Employee    `json:"approver,omitempty" gorm:"foreignKey:ApprovedBy"`
}

func (EmployeePayroll) TableName() string {
	return "employee_payrolls"
}

// employee_payrolls.status qiymatlari
const (
	EmployeePayrollStatusDraft     = "draft"
	EmployeePayrollStatusApproved  = "approved"
	EmployeePayrollStatusCompleted = "completed"
)

// EmployeePayrollAdvanceRequest — oylik kartochkasidagi qo'lda kiritiladigan
// maydonlar. Hammasi ixtiyoriy: berilgani yoziladi, berilmagani eski qiymatida
// qoladi. Hech biri bo'lmasa so'rov rad etiladi.
//
// Qaysi maydon qaysi jadvalga tushadi:
//
//	KpiPercent, Salary — IKKALASI ham: employees (xodim kartochkasi, keyingi
//	                     oylarga ta'sir qiladi) va employee_payrolls (shu oy).
//	DailyWorkHours     — FAQAT employees. employee_payrolls'da bunday ustun yo'q,
//	                     lekin oylik normasiga ta'sir qiladi: berilsa payroll
//	                     qatoridagi avg_monthly_hours qayta hisoblanadi.
//	ShiftType          — FAQAT employees. Hisob-kitobga umuman kirmaydi.
//	RoleType           — FAQAT employees. employee_payrolls'da bunday ustun yo'q
//	                     (u yerdagi role/role_names roles jadvalidan keladi va
//	                     boshqa tushuncha). Hisob-kitobga ta'sir qilmaydi.
//	FirstName/LastName — FAQAT employees; full_name shu ikkisidan qayta yig'iladi.
//	                     Payroll qatoridagi ism snapshot'i ham sinxronlanadi,
//	                     chunki ro'yxat p.full_name bo'yicha qidiradi/tartiblaydi.
//	Phone              — FAQAT employees. Login shu raqam bo'yicha ishlagani uchun
//	                     format va bandlik tekshiruvidan o'tadi.
//	HireDate           — FAQAT employees. Hisob-kitobga kirmaydi.
//	BirthDate          — FAQAT employees. Tug'ilgan sana, hisob-kitobga kirmaydi.
//	Passport           — FAQAT employees, `passport` ustuniga yoziladi.
//	Staff              — FAQAT employees. Shtat holati, hisob-kitobga kirmaydi.
//	Avanslar           — faqat employee_payrolls, ular shu oyga tegishli.
type EmployeePayrollAdvanceRequest struct {
	FirstName         *string  `json:"first_name" binding:"omitempty,max=55" example:"John"`
	LastName          *string  `json:"last_name" binding:"omitempty,max=55" example:"Doe"`
	Phone             *string  `json:"phone" binding:"omitempty,max=20" example:"998901234567"`
	HireDate          *string  `json:"hire_date" binding:"omitempty,datetime=2006-01-02" example:"2023-01-01"`
	BirthDate         *string  `json:"birthdate" binding:"omitempty,datetime=2006-01-02" example:"1995-04-12"`
	Passport          *string  `json:"passport" binding:"omitempty,max=50" example:"AA1234567"`
	Staff             *string  `json:"staff" binding:"omitempty,max=100" example:"shtat"`
	KpiPercent        *float64 `json:"kpi_percent" binding:"omitempty,min=0"`
	KpiBezNds         *bool    `json:"kpi_bez_nds" example:"false"`
	Salary            *float64 `json:"salary" binding:"omitempty,min=0"`
	RoleType          *string  `json:"role_type" binding:"omitempty,max=55" example:"CASHIER"`
	DailyWorkHours    *int     `json:"daily_work_hours" binding:"omitempty,oneof=4 7 8" example:"8"`
	ShiftType         *string  `json:"shift_type" binding:"omitempty,oneof=day night overnight middle" example:"night"`
	AdvanceCardAmount *float64 `json:"advance_card_amount" binding:"omitempty,min=0"`
	AdvanceCashAmount *float64 `json:"advance_cash_amount" binding:"omitempty,min=0"`
}

// IsEmpty — hech qanday maydon berilmaganini bildiradi.
func (r EmployeePayrollAdvanceRequest) IsEmpty() bool {
	return r.KpiPercent == nil && r.KpiBezNds == nil && r.Salary == nil && r.DailyWorkHours == nil &&
		r.ShiftType == nil && r.RoleType == nil &&
		r.FirstName == nil && r.LastName == nil &&
		r.Phone == nil && r.HireDate == nil && r.BirthDate == nil &&
		r.Passport == nil && r.Staff == nil &&
		r.AdvanceCardAmount == nil && r.AdvanceCashAmount == nil
}

// TouchesEmployee — employees jadvali ham yangilanishi kerakligini bildiradi.
func (r EmployeePayrollAdvanceRequest) TouchesEmployee() bool {
	return r.KpiPercent != nil || r.KpiBezNds != nil || r.Salary != nil ||
		r.DailyWorkHours != nil || r.ShiftType != nil || r.RoleType != nil ||
		r.FirstName != nil || r.LastName != nil ||
		r.Phone != nil || r.HireDate != nil || r.BirthDate != nil ||
		r.Passport != nil || r.Staff != nil
}

// TouchesName — ism yoki familiya berilgani: payroll qatoridagi ism snapshot'i
// ham yangilanishi kerak (ro'yxat p.full_name bo'yicha qidiradi va tartiblaydi).
func (r EmployeePayrollAdvanceRequest) TouchesName() bool {
	return r.FirstName != nil || r.LastName != nil
}

// EmployeePayrollAdvanceQueryParams — tahrirlash ro'yxatining filtrlari.
// Year/Month berilmasa joriy oy olinadi; kelajakdagi oy qabul qilinmaydi.
type EmployeePayrollAdvanceQueryParams struct {
	StoreId    string `form:"store_id"`
	EmployeeId string `form:"employee_id"`
	RoleType   string `form:"role_type"`
	ShiftType  string `form:"shift_type"`
	Staff      string `form:"staff" binding:"omitempty,oneof=temporary permanent"`
	Search     string `form:"search"`
	Year       int    `form:"year"`
	Month      int    `form:"month"`
	Date       string `form:"date"`
	Limit      int    `form:"limit"`
	Offset     int    `form:"offset"`
	CompanyId  string `form:"-"`
}

// ApplyDate — Date berilgan bo'lsa undan Year/Month'ni ajratib oladi.
// Bo'sh bo'lsa hech narsa qilmaydi (year/month o'z holicha qoladi).
func (p *EmployeePayrollAdvanceQueryParams) ApplyDate() error {
	year, month, err := yearMonthFromDate(p.Date)
	if err != nil || year == 0 {
		return err
	}
	p.Year, p.Month = year, month
	return nil
}

// yearMonthFromDate — "YYYY-MM-DD", "YYYY-MM" yoki RFC3339 satridan yil va oyni
// ajratadi. Bo'sh satrda (0, 0, nil) qaytadi — "sana berilmagan" degani.
func yearMonthFromDate(date string) (int, int, error) {
	if date == "" {
		return 0, 0, nil
	}
	for _, layout := range []string{"2006-01-02", time.RFC3339, "2006-01"} {
		if t, err := time.Parse(layout, date); err == nil {
			return t.Year(), int(t.Month()), nil
		}
	}
	return 0, 0, fmt.Errorf("date must be YYYY-MM-DD: %s", date)
}

// PayrollManagementStatistics — oylik tahrirlash ro'yxatining yig'ma ko'rsatkichlari.
// Ro'yxat bilan BIR XIL filtrlardan o'tadi (store_id, search, davr, kompaniya va
// "Кассир"/"Заведующий" doirasi), shuning uchun raqamlar
// ekrandagi ro'yxatga mos keladi — sahifalashdan qat'i nazar hammasi bo'yicha.
type PayrollManagementStatistics struct {
	TotalStores    int64 `json:"total_stores"`
	TotalEmployees int64 `json:"total_employees"`

	TotalSalary        float64          `json:"total_salary"`
	TotalAdvanceAmount float64          `json:"total_advance_amount"`
	RoleTypeCounts     map[string]int64 `json:"role_type_counts" gorm:"-"`
}

type EmployeePayrollAdvanceRow struct {
	Id         string         `json:"id"`
	EmployeeId string         `json:"employee_id"`
	RoleType   string         `json:"role_type"`
	FirstName  string         `json:"first_name"`
	LastName   string         `json:"last_name"`
	Phone      string         `json:"phone"`
	HireDate   *string        `json:"hire_date"`
	BirthDate  *string        `json:"birthdate" gorm:"column:birthdate"`
	StoreName  *string        `json:"store_name"`
	Roles      pq.StringArray `json:"roles" gorm:"type:text[]" swaggertype:"array,string"`
	Passport   string         `json:"passport" gorm:"column:passport"`
	Staff      string         `json:"staff"`

	// KpiPercent employee_payrolls'dan olinadi — shu oyda AMALDA ishlatilgan foiz.
	KpiPercent      float64 `json:"kpi_percent"`
	KpiBezNds       bool    `json:"kpi_bez_nds"`
	Salary          float64 `json:"salary"`
	DailyWorkHours  float64 `json:"daily_work_hours"`
	ShiftType       *string `json:"shift_type"`
	ExperienceYears float64 `json:"experience_years"`

	AdvanceCardAmount float64 `json:"advance_card_amount"`
	AdvanceCashAmount float64 `json:"advance_cash_amount"`
}

// Query params
type EmployeePayrollQueryParams struct {
	EmployeeId       string `form:"employee_id"`
	StoreId          string `form:"store_id"`
	Search           string `form:"search"`
	Status           string `form:"status"`
	RoleType         string `form:"role_type"`
	OutOfWorkedHours *bool  `form:"out_of_worked_hours"`
	Year             int    `form:"year"`
	Month            int    `form:"month"`

	Date   string `form:"date"`
	Limit  int    `form:"limit"`
	Offset int    `form:"offset"`

	CompanyId string `form:"-"`
}

// ApplyDate — Date berilgan bo'lsa undan Year/Month'ni ajratib oladi.
func (p *EmployeePayrollQueryParams) ApplyDate() error {
	year, month, err := yearMonthFromDate(p.Date)
	if err != nil || year == 0 {
		return err
	}
	p.Year, p.Month = year, month
	return nil
}

// PayrollStatistics — xodimlar hisoboti (/employee/payroll/employees) bo'yicha
// yig'ma ko'rsatkichlar. Ro'yxat bilan BIR XIL filtrlardan o'tadi, lekin
// sahifalanmaydi — limit/offset ta'sir qilmaydi.
//
// DIQQAT: store_plan, store_sales va expected_plan do'kon darajasidagi
// qiymatlar bo'lib, do'konning HAR BIR xodim qatorida takrorlanadi. Ularni
// oddiy SUM qilib bo'lmaydi — do'kondagi xodimlar soniga ko'payib ketardi.
// Shuning uchun ular avval do'kon bo'yicha yig'ilib, keyin qo'shiladi.
type PayrollStatistics struct {
	TotalEmployeesCount int64 `json:"total_employees_count"`
	TotalStoresCount    int64 `json:"total_stores_count"`

	TotalWorkedHours     float64 `json:"total_worked_hours"`
	TotalAvgMonthlyHours float64 `json:"total_avg_monthly_hours"`

	TotalSalaryRateAmount   float64 `json:"total_salary_rate_amount"`
	TotalActualSalaryAmount float64 `json:"total_actual_salary_amount"`

	// Do'kon bo'yicha bir marta sanaladi (xodimlar soniga ko'paymaydi)
	TotalStorePlanAmount    float64 `json:"total_store_plan_amount"`
	TotalStoreSalesAmount   float64 `json:"total_store_sales_amount"`
	TotalExpectedPlanAmount float64 `json:"total_expected_plan_amount"`

	TotalKpiAmount         float64 `json:"total_kpi_amount"`
	TotalBonusAmount       float64 `json:"total_bonus_amount"`
	TotalGrossSalaryAmount float64 `json:"total_gross_salary_amount"`

	TotalAdvanceCardAmount float64 `json:"total_advance_card_amount"`
	TotalAdvanceCashAmount float64 `json:"total_advance_cash_amount"`

	TotalDeductionTermAmount    float64 `json:"total_deduction_term_amount"`
	TotalDeductionRecountAmount float64 `json:"total_deduction_recount_amount"`
	TotalDeductionFineAmount    float64 `json:"total_deduction_fine_amount"`

	TotalNetPayAmount float64 `json:"total_net_pay_amount"`
}

// EmployeePayrollRow — bitta xodimning oylik ko'rsatkichlari. Joriy oy uchun jonli
// hisoblanadi (attendance/bonus/target jadvallaridan), o'tgan oylar uchun
// employee_payrolls'dan o'qiladi — ikkalasi ham shu strukturaga tushadi.
type EmployeePayrollRow struct {
	// Id — employee_payrolls qatorining id'si. Avansni yangilash uchun kerak:
	// PUT /employee/payroll/{id}/advance.
	Id         string  `json:"id"`
	EmployeeId string  `json:"employee_id"`
	StoreId    *string `json:"store_id"`
	StoreName  string  `json:"store_name"`

	// FirstSaleAt — do'konning birinchi savdosi (stores.first_sale_at, UTC),
	// jonli olinadi. IsNewStore — shu oy do'kon "yangi apteka" hisoblanadimi
	// (qoida cron bilan bir xil); yangi aptekada oy yakunida KPI qat'iy 1%.
	FirstSaleAt *time.Time `json:"first_sale_at"`
	IsNewStore  bool       `json:"is_new_store"`

	FirstName        string `json:"first_name"`
	LastName         string `json:"last_name"`
	FullName         string `json:"full_name"`
	PositionSnapshot string `json:"position_snapshot"`
	// Role — roles jadvalidagi nom(lar)i, payroll qatoriga snapshot qilingan
	// ("Кассир", "Заведующий"). RoleType esa employees.role_type — tizimdagi
	// rol kodi ("CASHIER", "HEADOFCASHIER"). Ikkalasi turli tushuncha.
	//
	// RoleType snapshot emas, employees'dan jonli olinadi: u management
	// ekranidan tahrirlanadi va o'zgarish darhol ko'rinishi kerak.
	Role     string `json:"role"`
	RoleType string `json:"role_type"`

	ExperienceYears float64 `json:"experience_years"`
	WorkedHours     float64 `json:"worked_hours"`
	AvgMonthlyHours float64 `json:"avg_monthly_hours"`

	SalaryRateAmount      float64 `json:"salary_rate_amount"`
	ActualSalaryAmount    float64 `json:"actual_salary_amount"`
	IndividualSalesAmount float64 `json:"individual_sales_amount"`

	StoreTargetId    *string `json:"store_target_id"`
	StorePlanAmount  float64 `json:"store_plan_amount"`  // do'konning to'liq oylik rejasi
	StoreSalesAmount float64 `json:"store_sales_amount"` // do'konning shu kungacha savdosi

	// Reja bajarilishi DO'KON bo'yicha o'lchanadi: do'kon rejasi o'tgan ish
	// kunlariga proporsional kesiladi va do'kon savdosi shunga solishtiriladi.
	// Quyidagi uchtasi do'kondagi barcha xodimlarda BIR XIL bo'ladi — ular
	// kpi_percent'ni belgilaydi. KPI SUMMASI esa har kimning o'z savdosidan
	// hisoblanadi, ya'ni kpi_amount xodimdan xodimga farq qiladi.
	//
	// employee_plan_amount hisobga kirmaydi, faqat ma'lumot uchun qoladi.
	EmployeePlanAmount     float64 `json:"employee_plan_amount"`     // xodimning to'liq oylik rejasi (ma'lumot uchun)
	ExpectedPlanAmount     float64 `json:"expected_plan_amount"`     // do'konning shu kungacha kutilgan rejasi
	PlanAchievementPercent float64 `json:"plan_achievement_percent"` // store_sales / expected_plan * 100
	MonthWorkDays          int     `json:"month_work_days"`          // oydagi jami ish kuni
	ElapsedWorkDays        int     `json:"elapsed_work_days"`        // o'tgan ish kuni

	// KPI foizining ikkala manbai ham qaytadi — frontend qaysi biri ishlaganini
	// employee_kpi_percent > 0 sharti bilan aniqlaydi va ikkalasini ko'rsata oladi.
	// Foizlarni bir-biriga solishtirib aniqlab bo'lmaydi: qo'lda kiritilgan qiymat
	// pog'ona qiymatiga teng bo'lib qolishi mumkin.
	PlanKpiPercent     float64 `json:"plan_kpi_percent"`     // reja bajarilishidan chiqqan pog'ona
	EmployeeKpiPercent float64 `json:"employee_kpi_percent"` // xodim kartochkasidagi foiz, 0 = kiritilmagan
	KpiPercent         float64 `json:"kpi_percent"`          // AMALDAGI foiz — kpi_amount shundan hisoblangan
	KpiAmount          float64 `json:"kpi_amount"`
	// KpiBezNds — employees'dan jonli olinadi (role_type kabi). true bo'lsa
	// pharmacist/head_pharmacist'ning KPI bazasi 1.12 ga bo'lingan (QQSsiz).
	KpiBezNds bool `json:"kpi_bez_nds"`

	BonusAmount       float64 `json:"bonus_amount"`
	GrossSalaryAmount float64 `json:"gross_salary_amount"`

	AdvanceCardAmount float64 `json:"advance_card_amount"`
	AdvanceCashAmount float64 `json:"advance_cash_amount"`

	// Deduction*Amount — ro'yxatda employee_payrolls ustunlaridan EMAS,
	// deduction_installments'dan jonli olinadi: xodim + do'kon bo'yicha shu
	// oyga tushgan to'lovlar yig'indisi, tur bo'yicha (TERM/RECOUNT/FINE),
	// to'langan va to'lanmagan birga.
	DeductionTermAmount    float64 `json:"deduction_term_amount"`
	DeductionRecountAmount float64 `json:"deduction_recount_amount"`
	DeductionFineAmount    float64 `json:"deduction_fine_amount"`
	// DeductionIsPaid — shu oydagi BARCHA ushlab qolish to'lovlari to'langanmi
	// (deduction_installments.is_paid bo'yicha bool_and). To'lov yo'q bo'lsa
	// false. Bazada bunday ustun yo'q, faqat javobda hisoblanadi.
	DeductionIsPaid bool `json:"deduction_is_paid"`

	NetPayAmount float64 `json:"net_pay_amount"`

	Status      string     `json:"status"`
	Month       int        `json:"month"`
	Year        int        `json:"year"`
	CompletedAt *time.Time `json:"completed_at"`
	// CalculatedAt — cron oxirgi marta qachon qayta hisoblagani.
	CalculatedAt *time.Time `json:"calculated_at"`
}

// StorePayroll — do'kon va uning ichidagi xodimlar oyligi. API 1 shu shaklda qaytadi.
type StorePayroll struct {
	StoreId   string `json:"store_id"`
	StoreName string `json:"store_name"`
	// IsFranchise — do'kon kompaniyasi franshizami. Ro'yxat shu maydon bo'yicha
	// tartiblangan: franshiza do'konlari eng oxirida keladi.
	IsFranchise bool `json:"is_franchise"`

	// EmployeeCount — stores.employee_count, ya'ni rejadagi son: yarim stavka
	// uchun kasr bo'lishi mumkin (2.5). Qolgan ikkitasi haqiqiy sanoq — butun.
	EmployeeCount            float64 `json:"employee_count"`
	ActiveStoreEmployeeCount int     `json:"active_store_employee_count"`
	PayrollCount             int     `json:"payroll_count"`

	WorkedHours     float64 `json:"worked_hours"`
	AvgMonthlyHours float64 `json:"avg_monthly_hours"`

	SalaryRateAmount      float64 `json:"salary_rate_amount"`
	ActualSalaryAmount    float64 `json:"actual_salary_amount"`
	IndividualSalesAmount float64 `json:"individual_sales_amount"`
	StorePlanAmount       float64 `json:"store_plan_amount"`
	// StoreSalesAmount — do'konning savdosi. Xodim qatorlarida takrorlanadi,
	// shuning uchun yig'indi emas, bittasidan olinadi (MAX).
	StoreSalesAmount float64 `json:"store_sales_amount"`
	// KpiAmount — xodimlar KPI'sining yig'indisi, ya'ni do'konning umumiy KPI xarajati.
	KpiAmount         float64 `json:"kpi_amount"`
	BonusAmount       float64 `json:"bonus_amount"`
	GrossSalaryAmount float64 `json:"gross_salary_amount"`
	// SalaryPercent — gross_salary_amount / store_sales_amount * 100, ya'ni oylik
	// xarajati do'kon aylanmasining necha foizini tashkil qiladi. Faqat javobda
	// hisoblanadi, bazada bunday ustun yo'q. Savdo 0 bo'lsa 0 qaytadi.
	SalaryPercent float64 `json:"salary_percent"`
	AdvanceAmount float64 `json:"advance_amount"`
	// TotalDeduction — uchala ushlab qolishning yig'indisi: deduction_term +
	// deduction_recount + deduction_fine.
	TotalDeduction float64 `json:"total_deduction"`
	NetPayAmount   float64 `json:"net_pay_amount"`
}

// StorePayrollStatistics — do'konlar ro'yxatining (/employee/payroll/stores)
// yig'ma ko'rsatkichlari. Ro'yxat bilan bir xil filtrlardan o'tadi, lekin
// sahifalanmaydi: limit/offset ta'sir qilmaydi, filtrga mos BARCHA do'konlar.
//
// Uchta xodim sanog'i uchta boshqa narsani bildiradi:
//
//	TotalEmployeeCount            — stores.employee_count yig'indisi (kartochkadagi son)
//	TotalActiveStoreEmployeeCount — haqiqatan faol xodimlar (employees'dan jonli)
//	TotalPayrollCount             — oylik hisobga kirgan xodimlar (rol + davomat doirasi)
//
// Odatda TotalPayrollCount <= TotalActiveStoreEmployeeCount: rol mos kelmagan
// yoki smenaga chiqmagan xodimlar hisobga kirmaydi.
type StorePayrollStatistics struct {
	TotalStoresCount              int64   `json:"total_stores_count"`
	TotalEmployeeCount            float64 `json:"total_employee_count"`
	TotalActiveStoreEmployeeCount int64   `json:"total_active_store_employee_count"`
	TotalPayrollCount             int64   `json:"total_payroll_count"`

	TotalWorkedHours     float64 `json:"total_worked_hours"`
	TotalAvgMonthlyHours float64 `json:"total_avg_monthly_hours"`

	TotalSalaryRateAmount      float64 `json:"total_salary_rate_amount"`
	TotalActualSalaryAmount    float64 `json:"total_actual_salary_amount"`
	TotalIndividualSalesAmount float64 `json:"total_individual_sales_amount"`

	// Do'kon darajasidagi qiymatlar — har bir do'kon bo'yicha BIR MARTA
	// sanaladi, xodimlar soniga ko'paymaydi.
	TotalStorePlanAmount  float64 `json:"total_store_plan_amount"`
	TotalStoreSalesAmount float64 `json:"total_store_sales_amount"`

	TotalKpiAmount         float64 `json:"total_kpi_amount"`
	TotalBonusAmount       float64 `json:"total_bonus_amount"`
	TotalGrossSalaryAmount float64 `json:"total_gross_salary_amount"`

	SalaryPercent float64 `json:"salary_percent"`

	// TotalAdvanceAmount — karta va naqd avans birga.
	TotalAdvanceAmount float64 `json:"total_advance_amount"`
	// TotalDeductionAmount — uchala ushlab qolish birga: muddat, qayta hisob, jarima.
	TotalDeductionAmount float64 `json:"total_deduction_amount"`

	TotalNetPayAmount float64 `json:"total_net_pay_amount"`
}

// Eslatma: bu strukturada xodimlar ro'yxati YO'Q va bo'lmasligi kerak.
// Do'kon qatorlari GORM'ning Scan'i orqali to'ldiriladi; ichida []struct maydon
// bo'lsa GORM uni bog'lanish (relation) deb hisoblab, foreign key talab qiladi
// va so'rov "invalid field found for struct ... define a valid foreign key"
// xatosi bilan yiqiladi. Xodimlar alohida /employee/payroll/employees
// endpointidan store_id bo'yicha olinadi.

// PayrollPeriod — so'ralgan davr haqidagi meta. is_live=true bo'lsa ma'lumot jonli
// hisoblangan (joriy oy, bugungi kungacha), false bo'lsa employee_payrolls'dan olingan.
type PayrollPeriod struct {
	Year   int    `json:"year"`
	Month  int    `json:"month"`
	From   string `json:"from"`
	To     string `json:"to"`
	IsLive bool   `json:"is_live"`
}

// PayrollAdvanceImportRow — avans import Excel'ining bitta qatori.
// Card/Cash nil bo'lsa (katak bo'sh yoki ustun yo'q) o'sha avans o'zgarmaydi.
type PayrollAdvanceImportRow struct {
	Row       int
	StoreName string
	FullName  string
	Card      *float64
	Cash      *float64
	Invalid   string // qatorni o'qishdagi xato, bo'sh bo'lsa qator yaroqli
}

// Avans import qatorining natijasi.
const (
	PayrollImportUpdated     = "updated"      // yozildi
	PayrollImportWouldUpdate = "would_update" // dry_run: yoziladi
	PayrollImportSkipped     = "skipped"      // avans allaqachon bor (overwrite=false)
	PayrollImportNotFound    = "not_found"    // shu oy, filial va ism bo'yicha payroll yo'q
	PayrollImportAmbiguous   = "ambiguous"    // bir nechta payroll mos keldi
	PayrollImportDuplicate   = "duplicate"    // shu xodim faylda yuqoriroqda bor
	PayrollImportInvalid     = "invalid"      // qator noto'g'ri to'ldirilgan
	PayrollImportError       = "error"        // yozishda xato
)

type PayrollAdvanceImportRowResult struct {
	Row               int      `json:"row"`
	StoreName         string   `json:"store_name"`
	FullName          string   `json:"full_name"`
	PayrollId         string   `json:"payroll_id,omitempty"`
	AdvanceCardAmount *float64 `json:"advance_card_amount"`
	AdvanceCashAmount *float64 `json:"advance_cash_amount"`
	Status            string   `json:"status"`
	Reason            string   `json:"reason,omitempty"`
}

type PayrollAdvanceImportResult struct {
	Period PayrollPeriod                   `json:"period"`
	DryRun bool                            `json:"dry_run"`
	Total  int                             `json:"total"`
	Counts map[string]int                  `json:"counts"`
	Rows   []PayrollAdvanceImportRowResult `json:"rows"`
}

type MyPayrollResponse struct {
	Period     PayrollPeriod        `json:"period"`
	Payroll    EmployeePayrollRow   `json:"payroll"`
	Deductions []MyPayrollDeduction `json:"deductions"`
}

// MyPayrollDeduction — bitta qarzning so'ralgan oyga tushgan to'lovi.
type MyPayrollDeduction struct {
	DeductionDetailId string `json:"deduction_detail_id"`
	DeductionTypeName string `json:"deduction_type_name"`
	DeductionTypeCode string `json:"deduction_type_code"`
	// Comment — xodimga yozilgan qarzning izohi (deduction_details.comment).
	Comment string `json:"comment"`
	// DeductionComment — do'kon + oy sarlavhasining izohi (deductions.comment).
	DeductionComment string  `json:"deduction_comment"`
	Amount           float64 `json:"amount"`       // shu oydagi to'lov
	TotalAmount      float64 `json:"total_amount"` // qarzning to'liq summasi
	Seq              int     `json:"seq"`          // nechanchi to'lov
	MonthsCount      int     `json:"months_count"` // jami necha oyga bo'lingan
	IsPaid           bool    `json:"is_paid"`
}

// PayrollRecalcResult — qo'lda qayta hisoblash natijasi. Cron tunda ishlamay
// qolganda ertalab nima qilinganini ko'rish uchun.
type PayrollRecalcResult struct {
	Year         int    `json:"year"`
	Month        int    `json:"month"`
	CalculatedTo string `json:"calculated_to"` // hisob shu kungacha olib borildi
	RowsAffected int64  `json:"rows_affected"`
	DurationMs   int64  `json:"duration_ms"`
}
