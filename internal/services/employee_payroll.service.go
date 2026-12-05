package services

import (
	"context"
	"fmt"
	"time"

	"github.com/lib/pq"
	"github.com/pharma-crm-backend/domain"
	"github.com/pharma-crm-backend/domain/constants"
	"gorm.io/gorm"
)

// Xodimlarning oylik ish haqi hisoboti (payroll).
//
// Yozish va o'qish qat'iy ajratilgan:
//
//	YOZISH — RecalculateDailyPayrolls cron'i har kecha 02:00 (Toshkent) da
//	         employee_payrolls'ni qayta hisoblab UPSERT qiladi.
//	O'QISH — GetEmployeePayrolls / GetMyPayroll / GetStorePayrolls faqat
//	         employee_payrolls'dan o'qiydi, hech qanday JOIN yo'q.
//
// Shu sababli xodim ismi, do'kon nomi, roli va kompaniyasi payroll qatoriga
// snapshot qilinadi: hisobot tez o'qiladi va xodim keyin boshqa do'konga
// ko'chirilsa ham eski oy hisoboti o'sha paytdagi holatni ko'rsatadi.
//
// KPI DO'KON BO'YICHA va progressiv — har kuni o'zgaradi:
//
//	expected_plan = store_targets.amount * (o'tgan kun / oydagi kun)
//	achievement   = store_sales / expected_plan * 100
//	kpi_percent   = 0%    (achievement < 80; oy yakunlangach — achievement < 77)
//	                0.6%  (80 <= achievement < 90)
//	                0.6%  (77 <= achievement < 80, FAQAT oy yakunlanganda —
//	                       calc_date oyning oxirgi kuni bo'lsa)
//	                1.0%  (90 <= achievement < 100)
//	                1.4%  (achievement >= 100)
//	kpi_amount    = KPI bazasi * kpi_percent / 100
//
// YANGI APTEKA (stores.first_sale_at, Toshkent sanasi bo'yicha): birinchi savdo
// 15-sanadan oldin bo'lsa ochilgan oy + keyingi 1 oy, 15-sana yoki keyin bo'lsa
// ochilgan oy + keyingi 2 oy. Bu oylarda oy YAKUNLANGANDA (calc_date oyning
// oxirgi kuni) kpi_percent target foizidan qat'i nazar qat'iy 1.0% bo'ladi;
// oy davomida yuqoridagi pog'onalar ko'rsatiladi.
//
// expected_plan KALENDAR kunlari bo'yicha kesiladi (oy 31 kun, kecha 30-sana →
// reja * 30/31): yakshanba va bayramlar chegirilmaydi, chunki do'kon o'sha
// kunlari ham savdo qiladi. Ish kunlari sanog'i (month_work_days) faqat
// avg_monthly_hours, ya'ni oylik norma soati uchun ishlatiladi.
//
// Reja bajarilishi DO'KON bo'yicha o'lchanadi — bitta do'konning barcha
// xodimlarida achievement bir xil. Foiz va baza esa xodimga qarab aniqlanadi:
//
//	FOIZ (kpi_percent):
//	  employees.kpi_percent > 0 → o'sha ishlatiladi (qo'lda kelishilgan foiz;
//	                              do'kon rejani bajarmasa ham amal qiladi)
//	  employees.kpi_percent = 0 → yuqoridagi reja pog'onasi
//
//	BAZA:
//	  roli "Заведующий"  → store_sales_amount (do'kon aylanmasi)
//	  rolsiz head_pharmacist (Кассир/Заведующий yo'q) → store_sales_amount
//	  qolganlar          → individual_sales_amount (o'z savdosi)
//	  ikkala rol ham bo'lsa — "Заведующий" ustun turadi
//
//	QQSsiz BAZA (employees.kpi_bez_nds = true) — yuqoridagidan ustun:
//	  role_type = head_pharmacist → store_sales_amount      / 1.12
//	  role_type = pharmacist      → individual_sales_amount / 1.12
//	  boshqa role_type            → oddiy BAZA (o'zgarishsiz)
//
// employee_plan_amount (employee_targets) hisobga kirmaydi — u faqat ko'rsatish
// uchun saqlanadi.
//
// store_sales `sales` jadvalidan olinadi (stage IN (9, 11), completed_at bo'yicha,
// qaytarishlar ayirilgan sof summa), oy boshidan calc_date'gacha — ya'ni do'konning haqiqiy
// aylanmasi, xodimlarga biriktirilgan-biriktirilmaganidan qat'i nazar.
//
// Qolgan formulalar:
//
//	worked_hours         = SUM(employee_attendance_days.worked_minutes) / 60
//	individual_sales     = SUM(sales.total_amount) WHERE employee_id = xodim
//	bonus_amount         = SUM(employee_bonus.bonus_amount)
//
// Savdo — do'konniki ham, xodimniki ham — bitta manbadan, `sales` jadvalidan
// olinadi. Ilgari xodim savdosi employee_attendance_days.sales_amount'dan
// olinardi; u faqat davomat qatori bor kunlarni qamrardi va qaytarilgan
// sotuvlarni chiqarib tashlamasdi. Endi ikkala summa ham bir xil filtrdan
// o'tadi, shuning uchun ular bir-biriga mos keladi.
//
// `sales` jadvali so'rovda BIR MARTA o'qiladi: sales_agg uni (store_id,
// employee_id) kesimida yig'adi, do'kon va xodim summalari o'shandan chiqadi.
//	avg_monthly_hours    = oydagi ish kuni * kunlik smena
//	actual_salary_amount = salary_rate * (worked_hours / avg_monthly_hours)
//	gross_salary_amount  = actual_salary + kpi_amount + bonus_amount
//	net_pay_amount       = gross − (avanslar + ushlab qolishlar)
//
// Kunlik smena employees.daily_work_hours'dan olinadi (4/7/8). Kiritilmagan bo'lsa
// (0) payrollWorkDayHours default'i ishlaydi — shunda yarim stavkada ishlaydigan
// xodimning normasi kichik bo'lib, to'liq ishlagani uchun butun stavkasini oladi.
//
// Ish kuni soni esa kalendardan olinadi, ya'ni fevral va mart uchun norma har xil.
//
// Avanslar qo'lda kiritiladi — cron ularga TEGMAYDI. Ushlab qolishlar esa
// deduction_installments'dan olinadi: cron shu oyga tushgan to'lovlarni xodim +
// do'kon bo'yicha yig'ib deduction_*_amount ustunlariga yozadi. net_pay_amount
// ikkalasi ham ayirilgan holda qayta hisoblanadi.

// region Types

// payrollWorkDayHours — kunlik smenaning DEFAULT uzunligi. Xodimning
// employees.daily_work_hours'i 0 bo'lganda (kiritilmagan) shu ishlatiladi:
// avg_monthly_hours = oydagi ish kuni * COALESCE(daily_work_hours, 8).
const payrollWorkDayHours = 8

// payrollNdsDivisor — QQS (НДС) koeffitsiyenti. employees.kpi_bez_nds = true
// bo'lgan pharmacist/head_pharmacist'ning KPI bazasi shunga BO'LINADI (QQS chiqariladi):
//
//	pharmacist      → individual_sales / 1.12 * kpi_percent / 100
//	head_pharmacist → store_sales      / 1.12 * kpi_percent / 100
//
// kpi_bez_nds = false yoki boshqa role_type bo'lsa eski qoida o'zgarmaydi.
const payrollNdsDivisor = 1.12

// payrollOvertimeRateCap — normadan ORTIQ ishlangan soatlar uchun oylik stavka chegarasi.
// worked_hours > avg_monthly_hours bo'lsa:
//
//	actual_salary = oklad + (worked_hours − avg_monthly_hours) × MIN(oklad, chegara) / avg_monthly_hours
//
// Masalan oklad 4 mln, norma 208, ishlagan 220: 4 mln + 12 × 3 mln / 208.
// salary_rate_amount va employees.salary o'zgarmaydi.
const payrollOvertimeRateCap = 3_000_000

// payrollHalfShiftHours — yarim stavka kunlik smenasi. Normasi ish kunlari ×
// shu soat bo'lgan xodimning (masalan noyabr: 25 × 4 = 100) normadan ORTIQ
// soatlari to'liq stavka normasidan (ish kunlari × payrollWorkDayHours, ya'ni
// 200) hisoblanadi:
//
//	actual_salary = oklad + ortiqcha × MIN(oklad, chegara) / (ish kunlari × 8)
//
// Masalan oklad 2 mln, norma 100, ishlagan 160.5: 2 mln + 60.5 × 2 mln / 200.
// Norma ichidagi soatlar va boshqa smenadagi xodimlar o'zgarishsiz.
const payrollHalfShiftHours = 4

// storeRef — sahifalangan do'kon ro'yxati uchun minimal ma'lumot.
//
// Ikkala son ham employees/stores jadvallaridan keladi, payroll yig'indisidan
// emas — shuning uchun cron hali ishlamagan do'konda ham to'g'ri ko'rinadi.
type storeRef struct {
	Id                       string  `gorm:"column:id"`
	Name                     string  `gorm:"column:name"`
	EmployeeCount            float64 `gorm:"column:store_employee_count"`
	ActiveStoreEmployeeCount int     `gorm:"column:active_store_employee_count"`
	IsFranchise              bool    `gorm:"column:is_franchise"`
}

// employeePayrollPageRow — hisobot qatori + umumiy son. total_count har bir
// qatorda bir xil (COUNT(*) OVER ()) va faqat pagination uchun kerak, shuning
// uchun javobga chiqmaydi — domain.EmployeePayrollRow o'zgarishsiz qoladi.
type employeePayrollPageRow struct {
	domain.EmployeePayrollRow `gorm:"embedded"`

	TotalCount int64 `gorm:"column:total_count"`
}

// payrollReadFilter — o'qish so'rovining doirasi. Bo'sh maydon = filtrlamaslik.
type payrollReadFilter struct {
	EmployeeId       string
	CompanyId        string
	StoreId          string
	Search           string
	Roles            []string
	RoleType         string
	OutOfWorkedHours *bool
	OnlyWorked       bool
	// ExcludeFranchise — franshiza kompaniyasi do'konlaridagi qatorlarni chiqarib
	// tashlash (hisobot uchun). O'z oyligini ko'rishda qo'llanmaydi.
	ExcludeFranchise bool
	Limit            int // 0 = cheklovsiz
	Offset           int
}

// payrollSalesRoles — savdo nuqtasida ishlaydigan rollar. Xodimlar hisoboti
// faqat shularni ko'rsatadi; o'z oyligini ko'rishda rol tekshirilmaydi, aks
// holda menejer o'z oyligini ko'ra olmasdi.
var payrollSalesRoles = []string{constants.RoleNameCashier, constants.RoleNameZavStore}

// payrollNoLimit — 0 yoki manfiy limitni GORM'ning "cheklovsiz" qiymatiga (-1)
// aylantiradi. Limit(0) "LIMIT 0" bo'lib hech narsa qaytarmaydi.
func payrollNoLimit(limit int) int {
	if limit <= 0 {
		return -1
	}
	return limit
}

// nullIfEmpty — bo'sh satrni SQL NULL'ga aylantiradi: "filtr berilmagan" degani.
func nullIfEmpty(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

func payrollSearchPattern(value string) string {
	if value == "" {
		return ""
	}
	return fmt.Sprintf("%%%s%%", value)
}

// region Get

// GetEmployeePayrolls — xodimlar hisoboti. employee_payrolls'dan to'g'ridan-to'g'ri
// o'qiydi: JOIN ham, hisob-kitob ham yo'q — hammasi cron tomonidan oldindan yozilgan.
//
// Ro'yxatga faqat roli "Кассир"/"Заведующий" va davomati bor (worked_hours > 0)
// yoki face-id ishlamaydigan (shu oy hech kimda davomat yo'q) do'kondagi aktiv
// xodimlar kiradi (qarang: payrollIncludedRowSQL). Boshqa do'konlarda oy davomida
// bironta smenaga chiqmagan xodimlar hisobotni nol qatorlar bilan to'ldirmasligi
// uchun chiqarib tashlanadi.
//
// out_of_worked_hours berilsa ro'yxat oylik normaga nisbatan toraytiriladi:
// true → normadan ortiq ishlaganlar, false → normani to'ldirmaganlar. Aynan
// normaga ishlagan xodim (worked_hours = avg_monthly_hours) hech qaysi tomonga
// kirmaydi. Bu filtr GetPayrollStatistics'ga o'tmaydi — parametr yuborilganda
// yig'ma raqamlar ro'yxatdagi qatorlarni tasvirlamasligini yodda tutish kerak.
//
// So'ralgan oy uchun cron hali ishlamagan bo'lsa natija bo'sh bo'ladi.
func (s *Services) GetEmployeePayrolls(
	ctx context.Context, params *domain.EmployeePayrollQueryParams,
) ([]domain.EmployeePayrollRow, int64, domain.PayrollPeriod, error) {
	period, err := resolvePayrollPeriod(params.Year, params.Month)
	if err != nil {
		s.log.Errorf("payroll: invalid period: %v", err)
		return nil, 0, period, domain.BadRequestError
	}

	page, err := s.selectPayrolls(ctx, period, payrollReadFilter{
		CompanyId:        params.CompanyId,
		StoreId:          params.StoreId,
		Search:           params.Search,
		RoleType:         params.RoleType,
		OutOfWorkedHours: params.OutOfWorkedHours,
		Roles:            payrollSalesRoles,
		OnlyWorked:       true,
		ExcludeFranchise: true,
		Limit:            params.Limit,
		Offset:           params.Offset,
	})
	if err != nil {
		return nil, 0, period, err
	}

	// Umumiy son har bir qatorda takrorlanadi (COUNT(*) OVER ()), birinchisidan olinadi.
	var totalCount int64
	if len(page) > 0 {
		totalCount = page[0].TotalCount
	}

	return payrollRowsOf(page), totalCount, period, nil
}

// GetMyPayroll — token egasining o'z oyligi. Rol filtri yo'q: xodim qaysi
// lavozimda bo'lishidan qat'i nazar o'z oyligini ko'ra oladi.
func (s *Services) GetMyPayroll(
	ctx context.Context, employeeId string, year, month int,
) (*domain.MyPayrollResponse, error) {
	period, err := resolvePayrollPeriod(year, month)
	if err != nil {
		s.log.Errorf("payroll: invalid period: %v", err)
		return nil, domain.BadRequestError
	}

	page, err := s.selectPayrolls(ctx, period, payrollReadFilter{
		EmployeeId: employeeId,
		Limit:      1,
	})
	if err != nil {
		return nil, err
	}
	if len(page) == 0 {
		return nil, domain.NotFoundError
	}
	payroll := page[0].EmployeePayrollRow

	deductions := []domain.MyPayrollDeduction{}
	if payroll.StoreId != nil {
		err = s.db.WithContext(ctx).Raw(myPayrollDeductionsQuery, map[string]any{
			"employee_id": employeeId,
			"store_id":    *payroll.StoreId,
			"year":        period.Year,
			"month":       period.Month,
		}).Scan(&deductions).Error
		if err != nil {
			s.log.Errorf("payroll: could not get my deductions: %v", err)
			return nil, domain.InternalServerError
		}
	}
	if deductions == nil {
		deductions = []domain.MyPayrollDeduction{}
	}

	return &domain.MyPayrollResponse{
		Period:     period,
		Payroll:    payroll,
		Deductions: deductions,
	}, nil
}

// myPayrollDeductionsQuery — xodimning shu oyga tushgan ushlab qolish
// to'lovlari, sababi (tur + izoh) bilan. Doira payrollDeductionInstallmentsSQL
// bilan bir xil: xodim + do'kon + oy, is_paid bo'yicha filtrsiz — shuning uchun
// summalar yig'indisi payroll'dagi deduction_*_amount'larga mos keladi.
const myPayrollDeductionsQuery = `
SELECT
    dd.id                    AS deduction_detail_id,
    COALESCE(dt.name, '')    AS deduction_type_name,
    COALESCE(dt.code, '')    AS deduction_type_code,
    COALESCE(dd.comment, '') AS comment,
    COALESCE(d.comment, '')  AS deduction_comment,
    i.amount                AS amount,
    dd.amount                AS total_amount,
    i.seq                    AS seq,
    dd.months_count          AS months_count,
    i.is_paid                AS is_paid
FROM deduction_installments i
JOIN deduction_details dd     ON dd.id = i.deduction_detail_id
LEFT JOIN deductions d        ON d.id  = dd.deduction_id
LEFT JOIN deduction_types dt  ON dt.id = dd.deduction_type_id
WHERE i.employee_id = CAST(@employee_id AS uuid)
  AND i.store_id    = CAST(@store_id AS uuid)
  AND i.year        = @year
  AND i.month       = @month
ORDER BY dd.created_at, i.seq`

// GetStorePayrolls — do'konlar kesimidagi yig'indilar, xodimlar ro'yxatisiz.
//
// Pagination do'konlarga qo'yiladi. Yig'indi GetEmployeePayrolls bilan bir xil
// doiradan chiqadi — faqat roli "Кассир"/"Заведующий" va worked_hours > 0
// bo'lgan qatorlar — shuning uchun do'kon summasi o'sha do'konning xodimlar
// ro'yxatini qo'lda qo'shib chiqqandagi natijaga teng bo'ladi.
//
// Xodimlar soni esa bundan mustasno: employee_count va
// active_store_employee_count stores/employees jadvallaridan olinadi, ya'ni
// cron hali qamramagan xodimlarni ham sanaydi.
//
// Franshiza do'konlari ro'yxatga umuman kirmaydi (qarang: paginateStores).
//
// out_of_worked_hours berilsa (GetEmployeePayrolls bilan bir xil ma'noda):
// ro'yxatda faqat shunday xodimi bor do'konlar qoladi va ularning yig'indisi
// ham faqat o'sha xodimlardan chiqadi. employee_count/active_store_employee_count
// esa avvalgidek do'konning umumiy soni bo'lib qoladi.
func (s *Services) GetStorePayrolls(
	ctx context.Context, params *domain.EmployeePayrollQueryParams,
) ([]domain.StorePayroll, int64, domain.PayrollPeriod, error) {
	period, err := resolvePayrollPeriod(params.Year, params.Month)
	if err != nil {
		s.log.Errorf("payroll: invalid period: %v", err)
		return nil, 0, period, domain.BadRequestError
	}

	stores, totalCount, err := s.paginateStores(ctx, period, params)
	if err != nil {
		return nil, 0, period, err
	}
	if len(stores) == 0 {
		return []domain.StorePayroll{}, totalCount, period, nil
	}

	var totals []domain.StorePayroll
	err = s.db.WithContext(ctx).Raw(storePayrollTotalsQuery, map[string]any{
		"year":                period.Year,
		"month":               period.Month,
		"store_ids":           pq.StringArray(storeIdsOf(stores)),
		"roles":               pq.StringArray(payrollSalesRoles),
		"out_of_worked_hours": params.OutOfWorkedHours,
		"work_day_hours":      payrollWorkDayHours,
	}).Scan(&totals).Error
	if err != nil {
		s.log.Errorf("payroll: could not get store totals: %v", err)
		return nil, 0, period, domain.InternalServerError
	}

	return mergeStoreTotals(stores, totals), totalCount, period, nil
}

// region Cron

// RecalculateDailyPayrolls — har kecha 02:00 (Toshkent) da chaqiriladi.
//
// Kechagi kun to'liq yakunlangani uchun hisob oy boshidan KECHAGI kungacha
// olib boriladi. Bitta INSERT ... ON CONFLICT DO UPDATE bilan:
//
//	qator yo'q bo'lsa → yaratiladi (oy boshi, yoki oy o'rtasida qo'shilgan yangi xodim)
//	qator bor bo'lsa  → qayta hisoblanib yangilanadi
//
// Oyning 1-kunida kecha o'tgan oyga tegishli bo'ladi: avval o'tgan oy yakuniy
// hisob bilan yopiladi, keyin yangi oy uchun qatorlar ochiladi.
func (s *Services) RecalculateDailyPayrolls() {
	const op = "cron RecalculateDailyPayrolls"

	ctx := context.Background()
	today := tashkentNow()
	yesterday := today.AddDate(0, 0, -1)

	// 1) Kecha qaysi oyga tegishli bo'lsa — o'sha oyni kechagi kungacha hisoblash.
	rows, err := s.recalculatePayrollMonth(ctx, yesterday.Year(), int(yesterday.Month()), yesterday)
	if err != nil {
		s.log.Errorf("%s: %d-%02d: %v", op, yesterday.Year(), int(yesterday.Month()), err)
		return
	}
	s.log.Infof("%s: %d-%02d recalculated through %s: %d rows",
		op, yesterday.Year(), int(yesterday.Month()), yesterday.Format(constants.TimeOnlyDateFormat), rows)

	// 2) Oy almashgan bo'lsa (bugun 1-kun) yangi oy uchun qatorlarni ochish.
	// elapsed_work_days = 0 bo'lgani uchun barcha summalar 0 dan boshlanadi.
	if today.Month() != yesterday.Month() {
		opened, err := s.recalculatePayrollMonth(ctx, today.Year(), int(today.Month()), today)
		if err != nil {
			s.log.Errorf("%s: new month %d-%02d: %v", op, today.Year(), int(today.Month()), err)
			return
		}
		s.log.Infof("%s: new month %d-%02d opened: %d rows", op, today.Year(), int(today.Month()), opened)
	}
}

// RecalculatePayroll — cron bajaradigan hisobni QO'LDA ishga tushiradi.
//
// Cron tunda ishlamay qolgan (server o'chgan, xato bo'lgan) hollar uchun: ertalab
// shu endpoint chaqirilsa ma'lumot darhol to'g'rilanadi. Eski oyni qayta hisoblash
// uchun ham ishlatiladi — masalan davomat qo'lda tuzatilgandan keyin.
//
// Xavfsiz: hisob har safar oy boshidan qayta quriladi, shuning uchun necha marta
// chaqirilishidan qat'i nazar natija bir xil (idempotent) va o'tkazib yuborilgan
// kunlarni alohida "o'ynatib chiqish" shart emas.
//
// year/month bo'sh bo'lsa joriy oy; dateStr bo'sh bo'lsa cron'dagi kabi kechagi kun.
func (s *Services) RecalculatePayroll(
	ctx context.Context, year, month int, dateStr string,
) (*domain.PayrollRecalcResult, error) {
	period, err := resolvePayrollPeriod(year, month)
	if err != nil {
		s.log.Errorf("payroll: invalid period: %v", err)
		return nil, domain.BadRequestError
	}

	calcDate, err := resolveCalcDate(period.Year, period.Month, dateStr)
	if err != nil {
		s.log.Errorf("payroll: invalid calc date: %v", err)
		return nil, domain.BadRequestError
	}

	startedAt := time.Now()
	rows, err := s.recalculatePayrollMonth(ctx, period.Year, period.Month, calcDate)
	if err != nil {
		s.log.Errorf("payroll: manual recalculation failed: %v", err)
		return nil, domain.InternalServerError
	}

	s.log.Infof("payroll: manual recalculation %d-%02d through %s: %d rows",
		period.Year, period.Month, calcDate.Format(constants.TimeOnlyDateFormat), rows)

	return &domain.PayrollRecalcResult{
		Year:         period.Year,
		Month:        period.Month,
		CalculatedTo: calcDate.Format(constants.TimeOnlyDateFormat),
		RowsAffected: rows,
		DurationMs:   time.Since(startedAt).Milliseconds(),
	}, nil
}

// recalculatePayrollMonth — bitta oyni oy boshidan calcDate'gacha qayta hisoblab
// employee_payrolls'ga UPSERT qiladi. Ta'sirlangan qatorlar sonini qaytaradi.
func (s *Services) recalculatePayrollMonth(
	ctx context.Context, year, month int, calcDate time.Time,
) (int64, error) {
	tx := s.db.WithContext(ctx).Exec(payrollUpsertQuery, map[string]any{
		"year":              year,
		"month":             month,
		"calc_date":         calcDate.Format(constants.TimeOnlyDateFormat),
		"status":            constants.GeneralStatusActive,
		"draft":             domain.EmployeePayrollStatusDraft,
		"work_day_hours":    payrollWorkDayHours,
		"zav_role":          constants.RoleNameZavStore,
		"sales_roles":       pq.StringArray(payrollSalesRoles),
		"head_pharmacist":   domain.RoleTypeHeadPharmacist,
		"pharmacist":        domain.RoleTypePharmacist,
		"nds_divisor":       payrollNdsDivisor,
		"overtime_rate_cap": payrollOvertimeRateCap,
		"half_shift_hours":  payrollHalfShiftHours,
	})
	if tx.Error != nil {
		return 0, fmt.Errorf("upsert payrolls: %w", tx.Error)
	}
	return tx.RowsAffected, nil
}

// UpdateEmployeePayrollAdvance — payroll qatoridagi qo'lda kiritiladigan
// maydonlarni yangilaydi: kpi_percent, salary va avanslar.
//
// Ikkita jadval tegiladi, ikkalasi ham BITTA transaksiyada:
//
//	employee_payrolls — kpi_percent, salary va avanslardan berilgani, ustiga
//	                    qayta hisoblangan summalar
//	employees         — kpi_percent / salary / daily_work_hours / shift_type /
//	                    role_type / ism-familiya / telefon / hire_date berilgan
//	                    bo'lsa (xodim kartochkasi, keyingi oylarga ham ta'sir qiladi)
//
// daily_work_hours FAQAT employees'ga yoziladi: payroll qatorida bunday ustun
// yo'q va oylik hisobiga ham kirmaydi. Ism-familiya, telefon va hire_date ham
// hisob-kitobga kirmaydi; ism o'zgarsa payroll qatoridagi snapshot sinxronlanadi.
//
// Telefon berilgan bo'lsa u BOSHQA xodimda band emasligi shu transaksiya ichida
// tekshiriladi (band bo'lsa DuplicatePhoneError va butun o'zgarish bekor bo'ladi).
// Formatni handler tekshiradi — /employee [post] bilan bir xil qoida.
//
// Summalar cron formulasi bilan AYNAN bir xil zanjir bo'yicha qayta hisoblanadi
// (qarang: payrollUpsertQuery'dagi calc / kpi_rate / final CTE'lari):
//
//	actual_salary = ROUND(salary * worked_hours / avg_monthly_hours, 2)
//	kpi_base      = zav bo'lsa store_sales, aks holda individual_sales
//	                (kpi_bez_nds = true: head_pharmacist → store_sales / 1.12,
//	                 pharmacist → individual_sales / 1.12)
//	kpi_amount    = ROUND(kpi_base * kpi_percent / 100, 2)
//	gross         = actual_salary + kpi_amount + bonus
//	net           = gross − (avanslar + ushlab qolishlar)
//
// Summalar payroll qatoridagi snapshot'dan olinadi. Faqat kpi_bez_nds va
// role_type employees'dan o'qiladi (so'rovda berilmagan bo'lsa) — ular
// payroll qatorida saqlanmaydi.
//
// NULL kelgan maydon o'zgarmaydi: COALESCE mavjud qiymatga tushadi.
func (s *Services) UpdateEmployeePayrollAdvance(
	ctx context.Context, id, updatedBy string, req *domain.EmployeePayrollAdvanceRequest,
) (*domain.EmployeePayroll, error) {

	payrollQuery := `
		UPDATE employee_payrolls p
		SET employee_kpi_percent = n.kpi_percent,
			kpi_percent          = n.kpi_percent,
			salary_rate_amount   = n.salary,
			avg_monthly_hours    = n.avg_monthly_hours,
			actual_salary_amount = n.actual_salary,
			kpi_amount           = n.kpi_amount,
			gross_salary_amount  = n.gross,
			advance_card_amount  = n.card,
			advance_cash_amount  = n.cash,
			net_pay_amount       = n.gross - (n.card + n.cash
									+ p.deduction_term_amount
									+ p.deduction_recount_amount
									+ p.deduction_fine_amount),
			updated_at           = NOW()
		FROM (
			SELECT
				y.*,
				y.actual_salary + y.kpi_amount + y.bonus_amount AS gross
			FROM (
				SELECT
					x.*,
					-- actual_salary yangi normadan hisoblanadi. Cron bilan bir xil:
					-- normadan ortiq soatlar LEAST(oklad, chegara) soatbayidan;
					-- yarim stavkada soatbay to'liq stavka normasidan olinadi.
					-- Imtiyozli xodimga oklad to'lanmaydi.
					COALESCE(ROUND(CASE
						WHEN x.is_privileged THEN 0
						WHEN x.worked_hours > x.avg_monthly_hours
						THEN x.salary
							+ (x.worked_hours - x.avg_monthly_hours)
							  * LEAST(x.salary, CAST(@overtime_rate_cap AS numeric))
							  / NULLIF(CASE
									WHEN x.avg_monthly_hours = x.month_work_days * CAST(@half_shift_hours AS numeric)
									THEN x.month_work_days * CAST(@work_day_hours AS numeric)
									ELSE x.avg_monthly_hours
								END, 0)
						ELSE x.salary * (x.worked_hours / NULLIF(x.avg_monthly_hours, 0))
					END, 2), 0) AS actual_salary
				FROM (
					SELECT
						r.id,
						-- Imtiyozli xodim (role_type shu so'rovda berilgan bo'lsa
						-- o'sha bo'yicha): bonus 0, norma 0, oklad 0, KPI faqat
						-- do'kon aylanmasidan — cron bilan bir xil qoida.
						` + domain.PrivilegedEmployeeSQL("COALESCE(CAST(@role_type AS varchar), e.role_type)") + ` AS is_privileged,
						CASE WHEN ` + domain.PrivilegedEmployeeSQL("COALESCE(CAST(@role_type AS varchar), e.role_type)") + `
							 THEN 0 ELSE r.bonus_amount
						END AS bonus_amount,
						r.worked_hours,
						r.month_work_days,
						COALESCE(CAST(@card AS numeric),   r.advance_card_amount) AS card,
						COALESCE(CAST(@cash AS numeric),   r.advance_cash_amount) AS cash,
						COALESCE(CAST(@kpi AS numeric),    r.kpi_percent)         AS kpi_percent,
						COALESCE(CAST(@salary AS numeric), r.salary_rate_amount)  AS salary,
						-- Kunlik soat berilgan bo'lsa oylik norma qaytadan chiqadi
						-- (ish kuni soni qatorda saqlangan), aks holda o'zgarmaydi.
						CASE WHEN ` + domain.PrivilegedEmployeeSQL("COALESCE(CAST(@role_type AS varchar), e.role_type)") + `
							 THEN 0
							 WHEN CAST(@daily_hours AS numeric) IS NOT NULL
							 THEN r.month_work_days * CAST(@daily_hours AS numeric)
							 ELSE r.avg_monthly_hours
						END AS avg_monthly_hours,
						-- QQSsiz KPI: bayroq/role_type shu so'rovda berilgan bo'lsa
						-- o'sha, aks holda xodim kartochkasidagi qiymat olinadi.
						ROUND(CASE
								WHEN ` + domain.PrivilegedEmployeeSQL("COALESCE(CAST(@role_type AS varchar), e.role_type)") + `
								 AND COALESCE(CAST(@kpi_bez_nds AS boolean), e.kpi_bez_nds, FALSE)
								THEN r.store_sales_amount / CAST(@nds_divisor AS numeric)
								WHEN ` + domain.PrivilegedEmployeeSQL("COALESCE(CAST(@role_type AS varchar), e.role_type)") + `
								THEN r.store_sales_amount
								WHEN COALESCE(CAST(@kpi_bez_nds AS boolean), e.kpi_bez_nds, FALSE)
								 AND COALESCE(CAST(@role_type AS varchar), e.role_type) = CAST(@head_pharmacist AS text)
								THEN r.store_sales_amount / CAST(@nds_divisor AS numeric)
								WHEN COALESCE(CAST(@kpi_bez_nds AS boolean), e.kpi_bez_nds, FALSE)
								 AND COALESCE(CAST(@role_type AS varchar), e.role_type) = CAST(@pharmacist AS text)
								THEN r.individual_sales_amount / CAST(@nds_divisor AS numeric)
								WHEN CAST(@zav_role AS text) = ANY(r.role_names)
								THEN r.store_sales_amount
								-- roli biriktirilmagan bosh farmatsevt (cron bilan bir xil qoida)
								WHEN COALESCE(CAST(@role_type AS varchar), e.role_type) = CAST(@head_pharmacist AS text)
								 AND NOT (r.role_names && CAST(@sales_roles AS text[]))
								THEN r.store_sales_amount
								ELSE r.individual_sales_amount
							END * COALESCE(CAST(@kpi AS numeric), r.kpi_percent) / 100.0, 2) AS kpi_amount
					FROM employee_payrolls r
					LEFT JOIN employees e ON e.id = r.employee_id
					WHERE r.id = CAST(@id AS uuid)
				) x
			) y
		) n
		WHERE p.id = n.id
		RETURNING p.*`

	// full_name alohida ustun bo'lgani uchun ism/familiya o'zgarganda u ham
	// qayta yig'iladi. Ikkalasi ham berilmagan bo'lsa qo'lda kiritilgan
	// full_name buzilmasin uchun eski qiymatida qoldiriladi.
	const employeeQuery = `
		UPDATE employees
		SET kpi_percent      = COALESCE(CAST(@kpi AS numeric), kpi_percent),
			kpi_bez_nds      = COALESCE(CAST(@kpi_bez_nds AS boolean), kpi_bez_nds),
			salary          = COALESCE(CAST(@salary AS numeric), salary),
			daily_work_hours = COALESCE(CAST(@daily_hours AS numeric), daily_work_hours),
			shift_type       = COALESCE(CAST(@shift_type AS varchar), shift_type),
			role_type        = COALESCE(CAST(@role_type AS varchar), role_type),
			first_name       = COALESCE(CAST(@first_name AS varchar), first_name),
			last_name        = COALESCE(CAST(@last_name AS varchar), last_name),
			full_name        = CASE
				WHEN CAST(@first_name AS varchar) IS NULL
				 AND CAST(@last_name AS varchar)  IS NULL
				THEN full_name
				ELSE TRIM(BOTH ' ' FROM
					COALESCE(CAST(@first_name AS varchar), first_name, '') || ' ' ||
					COALESCE(CAST(@last_name AS varchar),  last_name,  ''))
			END,
			phone            = COALESCE(CAST(@phone AS varchar), phone),
			hire_date        = COALESCE(CAST(@hire_date AS date), hire_date),
			birthdate        = COALESCE(CAST(@birth_date AS date), birthdate),
			passport         = COALESCE(CAST(@passport AS varchar), passport),
			staff            = COALESCE(CAST(@staff AS text), staff),
			updated_by       = CAST(@updated_by AS uuid),
			updated_at       = NOW()
		WHERE id = CAST(@employee_id AS uuid)`

	// phoneTakenQuery — raqam BOSHQA o'chirilmagan va FAOL xodimda bandmi.
	// Transaksiya ichida bajariladi: tekshiruv bilan yozuv orasida boshqa so'rov
	// o'sha raqamni olib qo'ya olmaydi.
	//
	// is_active = FALSE xodim bandlik hisobiga kirmaydi — ishdan bo'shagan
	// xodimning raqami yangisiga qayta biriktirilishi mumkin. Shu sababli bu
	// yerdagi qoida employee handler'dagi isPhoneTaken'dan ko'ra yumshoqroq.
	const phoneTakenQuery = `
		SELECT COUNT(*)
		FROM employees
		WHERE phone = CAST(@phone AS varchar)
		  AND deleted_at IS NULL
		  AND is_active = TRUE
		  AND id <> CAST(@employee_id AS uuid)`

	// nameSnapshotQuery — payroll qatoridagi ism nusxasini xodim kartochkasiga
	// moslaydi. Kerak, chunki tahrirlash ro'yxati p.full_name bo'yicha qidiradi
	// va tartiblaydi: aks holda ism o'zgargach xodim qidiruvda topilmay qolardi
	// (kechasi cron qatorni qayta yozguncha).
	const nameSnapshotQuery = `
		UPDATE employee_payrolls p
		SET first_name = e.first_name,
			last_name  = e.last_name,
			full_name  = e.full_name,
			updated_at = NOW()
		FROM employees e
		WHERE e.id = p.employee_id
		  AND p.id = CAST(@id AS uuid)`

	var res domain.EmployeePayroll

	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		result := tx.Raw(payrollQuery, map[string]any{
			"id":                id,
			"card":              req.AdvanceCardAmount,
			"cash":              req.AdvanceCashAmount,
			"kpi":               req.KpiPercent,
			"salary":            req.Salary,
			"daily_hours":       req.DailyWorkHours,
			"zav_role":          constants.RoleNameZavStore,
			"sales_roles":       pq.StringArray(payrollSalesRoles),
			"kpi_bez_nds":       req.KpiBezNds,
			"role_type":         req.RoleType,
			"head_pharmacist":   domain.RoleTypeHeadPharmacist,
			"pharmacist":        domain.RoleTypePharmacist,
			"nds_divisor":       payrollNdsDivisor,
			"overtime_rate_cap": payrollOvertimeRateCap,
			"half_shift_hours":  payrollHalfShiftHours,
			"work_day_hours":    payrollWorkDayHours,
		}).Scan(&res)
		if result.Error != nil {
			s.log.Errorf("payroll: could not update payroll row: %v", result.Error)
			return domain.InternalServerError
		}
		if result.RowsAffected == 0 {
			return domain.NotFoundError
		}

		// Avanslar faqat shu oyga tegishli — xodim kartochkasiga tegmaymiz.
		if !req.TouchesEmployee() {
			return nil
		}

		// Telefon raqami login uchun kalit, shuning uchun tizim bo'ylab yagona
		// bo'lishi shart. Xodimning o'zi hisobga olinmaydi: front eski raqamni
		// qaytarib yuborsa update to'xtab qolmasin.
		if req.Phone != nil {
			var count int64
			if err := tx.Raw(phoneTakenQuery, map[string]any{
				"phone":       *req.Phone,
				"employee_id": res.EmployeeId,
			}).Scan(&count).Error; err != nil {
				s.log.Errorf("payroll: could not check employee phone uniqueness: %v", err)
				return domain.InternalServerError
			}
			if count > 0 {
				return domain.DuplicatePhoneError
			}
		}

		if err := tx.Exec(employeeQuery, map[string]any{
			"employee_id": res.EmployeeId,
			"kpi":         req.KpiPercent,
			"kpi_bez_nds": req.KpiBezNds,
			"salary":      req.Salary,
			"daily_hours": req.DailyWorkHours,
			"shift_type":  req.ShiftType,
			"role_type":   req.RoleType,
			"first_name":  req.FirstName,
			"last_name":   req.LastName,
			"phone":       req.Phone,
			"hire_date":   req.HireDate,
			"birth_date":  req.BirthDate,
			"passport":    req.Passport,
			"staff":       req.Staff,
			"updated_by":  nullIfEmpty(updatedBy),
		}).Error; err != nil {
			s.log.Errorf("payroll: could not update employee card: %v", err)
			return domain.InternalServerError
		}

		if req.TouchesName() {
			if err := tx.Exec(nameSnapshotQuery, map[string]any{"id": id}).Error; err != nil {
				s.log.Errorf("payroll: could not sync payroll name snapshot: %v", err)
				return domain.InternalServerError
			}
		}

		return nil
	})
	if err != nil {
		return nil, err
	}

	return &res, nil
}

// payrollManagementFilterSQL — tahrirlash ro'yxatining WHERE bo'lagi.
//
// Ro'yxat ham, statistika ham AYNAN shu shartdan foydalanadi: aks holda ekrandagi
// qatorlar bilan yuqoridagi yig'ma raqamlar bir-biriga mos kelmay qolardi.
//
// Ishdan bo'shatilgan (dismissed) xodimlar ham kiradi: ularga oxirgi oylik/avans
// kiritilishi mumkin. Payroll qatori faqat aktiv xodimga yaratilgani uchun ular
// faqat ishlagan oylarida ko'rinadi.
const payrollManagementFilterSQL = `
	WHERE p.year = @year
	  AND p.month = @month
	  AND (CAST(@store_id AS uuid)    IS NULL OR p.store_id    = CAST(@store_id AS uuid))
	  AND (CAST(@employee_id AS uuid) IS NULL OR p.employee_id = CAST(@employee_id AS uuid))
	  AND (CAST(@company_id AS uuid)  IS NULL OR p.company_id  = CAST(@company_id AS uuid))
	  -- role_type va shift_type payroll qatorida saqlanmaydi, xodim kartochkasidan
	  -- olinadi: ular tahrirlanganda filtr darhol yangi qiymatga qaraydi.
	  AND (CAST(@role_type AS text)   IS NULL OR e.role_type   = CAST(@role_type AS text))
	  AND (CAST(@shift_type AS text)  IS NULL OR e.shift_type  = CAST(@shift_type AS text))
	  AND (CAST(@staff AS text)       IS NULL OR e.staff       = CAST(@staff AS text))
	  AND (CAST(@search AS text)      IS NULL OR p.full_name ILIKE CAST(@search AS text)
											  OR e.phone     ILIKE CAST(@search AS text))
	  AND (p.role_names && CAST(@roles AS text[]) OR ` + payrollRoleTypeSQL + `)
	  AND e.deleted_at IS NULL
	  AND EXISTS (
		  SELECT 1
		  FROM stores st
		  JOIN companies co ON co.id = st.company_id
		  WHERE st.id = p.store_id
		    AND st.deleted_at IS NULL
		    AND st.is_active = TRUE
		    AND co.is_franchise = FALSE
	  )`

// payrollManagementArgs — ro'yxat va statistika uchun umumiy parametrlar.
// Limit/offset bu yerda yo'q: ular faqat ro'yxatga tegishli.
func payrollManagementArgs(
	period domain.PayrollPeriod, params *domain.EmployeePayrollAdvanceQueryParams,
) map[string]any {
	search := ""
	if params.Search != "" {
		search = fmt.Sprintf("%%%s%%", params.Search)
	}
	return map[string]any{
		"year":        period.Year,
		"month":       period.Month,
		"store_id":    nullIfEmpty(params.StoreId),
		"employee_id": nullIfEmpty(params.EmployeeId),
		"company_id":  nullIfEmpty(params.CompanyId),
		"role_type":   nullIfEmpty(params.RoleType),
		"shift_type":  nullIfEmpty(params.ShiftType),
		"staff":       nullIfEmpty(params.Staff),
		"search":      nullIfEmpty(search),
		"roles":       pq.StringArray(payrollSalesRoles),
	}
}

// GetPayrollManagementStatistics — tahrirlash ro'yxatining yig'ma ko'rsatkichlari.
//
// Sahifalanmaydi: filtrga tushgan BARCHA xodimlar bo'yicha hisoblanadi, shuning
// uchun limit/offset o'zgarganda raqamlar o'zgarmaydi.
func (s *Services) GetPayrollManagementStatistics(
	ctx context.Context, params *domain.EmployeePayrollAdvanceQueryParams,
) (*domain.PayrollManagementStatistics, domain.PayrollPeriod, error) {
	period, err := resolvePayrollPeriod(params.Year, params.Month)
	if err != nil {
		s.log.Errorf("payroll: invalid period: %v", err)
		return nil, period, domain.BadRequestError
	}

	const query = `
		SELECT
			(SELECT COUNT(*)
			   FROM stores st2
			   JOIN companies co2 ON co2.id = st2.company_id
			  WHERE st2.deleted_at IS NULL
			    AND st2.is_active = TRUE
			    AND co2.is_franchise = FALSE
			    AND (CAST(@store_id AS uuid)   IS NULL OR st2.id         = CAST(@store_id AS uuid))
			    AND (CAST(@company_id AS uuid) IS NULL OR st2.company_id = CAST(@company_id AS uuid))
			)::bigint                          AS total_stores,
			COUNT(*)::bigint                   AS total_employees,
			-- oylik fond stavkasi: xodim kartochkasidagi oklad, ishlagan soatdan mustaqil
			COALESCE(SUM(e.salary), 0)         AS total_salary,
			-- karta va naqd avanslar birga
			COALESCE(SUM(p.advance_card_amount + p.advance_cash_amount), 0) AS total_advance_amount
		FROM employee_payrolls p
		LEFT JOIN employees e ON e.id = p.employee_id` + payrollManagementFilterSQL

	// role_type bo'yicha sanoq alohida so'rov: asosiy so'rov bitta qator
	// qaytaradi, bu esa har bir rol uchun qator. Filtri aynan bir xil, shuning
	// uchun map qiymatlarining yig'indisi total_employees'ga teng bo'ladi.
	const roleTypeQuery = `
		SELECT COALESCE(e.role_type, '') AS role_type,
		       COUNT(*)::bigint          AS count
		FROM employee_payrolls p
		LEFT JOIN employees e ON e.id = p.employee_id` + payrollManagementFilterSQL + `
		GROUP BY COALESCE(e.role_type, '')`

	args := payrollManagementArgs(period, params)

	var stats domain.PayrollManagementStatistics
	if err := s.db.WithContext(ctx).Raw(query, args).Scan(&stats).Error; err != nil {
		s.log.Errorf("payroll: could not get management statistics: %v", err)
		return nil, period, domain.InternalServerError
	}

	var roleRows []struct {
		RoleType string `gorm:"column:role_type"`
		Count    int64  `gorm:"column:count"`
	}
	if err := s.db.WithContext(ctx).Raw(roleTypeQuery, args).Scan(&roleRows).Error; err != nil {
		s.log.Errorf("payroll: could not get role type counts: %v", err)
		return nil, period, domain.InternalServerError
	}

	// Bo'sh bo'lsa ham map yaratiladi: JSON'da null emas, {} chiqsin.
	stats.RoleTypeCounts = make(map[string]int64, len(roleRows))
	for _, r := range roleRows {
		stats.RoleTypeCounts[r.RoleType] = r.Count
	}

	return &stats, period, nil
}

// GetEmployeePayrollManagement — oylik tahrirlash ro'yxati: xodim kartochkasidagi
// qiymatlar (salary, daily_work_hours, shift_type, experience_years, phone,
// role_type, hire_date, birthdate, pasport_number, staff) va so'ralgan oyning payroll
// qatoridan kpi_percent bilan avanslar.
//
// passport va staff ustunlari nullable, shuning uchun COALESCE bilan bo'sh satrga
// keltiriladi: struktura maydonlari pointer emas va NULL'ni qabul qilmaydi.
//
// employee_payrolls asosiy jadval, employees unga LEFT JOIN qilinadi: shu sababli
// qaytgan har bir qatorda id bo'ladi va uni to'g'ridan-to'g'ri
// UpdateEmployeePayrollManagement'ga berish mumkin.
//
// Doirasi hisobotdan (GetEmployeePayrolls) KENGROQ: rol filtri bir xil
// ("Кассир"/"Заведующий"), lekin davomat sharti yo'q — oy davomida hali
// ishlamagan xodim ham ro'yxatda turadi, chunki unga avans yozish kerak bo'lishi
// mumkin. Shu sababli bu ro'yxat hisobotdagidan ko'proq qator qaytarishi normal.
func (s *Services) GetEmployeePayrollManagement(
	ctx context.Context, params *domain.EmployeePayrollAdvanceQueryParams,
) ([]domain.EmployeePayrollAdvanceRow, int64, domain.PayrollPeriod, error) {
	period, err := resolvePayrollPeriod(params.Year, params.Month)
	if err != nil {
		s.log.Errorf("payroll: invalid period: %v", err)
		return nil, 0, period, domain.BadRequestError
	}

	const query = `
		SELECT
			p.id,
			p.employee_id,
			COALESCE(e.role_type, '')        AS role_type,
			COALESCE(e.first_name, '')       AS first_name,
			COALESCE(e.last_name, '')        AS last_name,
			COALESCE(e.phone, '')            AS phone,
			TO_CHAR(e.hire_date, 'YYYY-MM-DD') AS hire_date,
			TO_CHAR(e.birthdate, 'YYYY-MM-DD') AS birthdate,
			COALESCE(p.role_names, '{}')     AS roles,
			COALESCE(e.passport, '')         AS passport,
			COALESCE(e.staff, '')            AS staff,
			p.store_name,
			e.kpi_percent,
			COALESCE(e.kpi_bez_nds, FALSE)   AS kpi_bez_nds,
			COALESCE(e.salary, 0)            AS salary,
			COALESCE(e.daily_work_hours, 0)  AS daily_work_hours,
			e.shift_type,
			COALESCE(e.experience_years, 0)  AS experience_years,
			p.advance_card_amount,
			p.advance_cash_amount,
			COUNT(*) OVER () AS total_count
		FROM employee_payrolls p
		LEFT JOIN employees e ON e.id = p.employee_id` + payrollManagementFilterSQL + `
		ORDER BY p.store_name, p.full_name
		LIMIT NULLIF(@limit, 0) OFFSET @offset`

	var page []struct {
		domain.EmployeePayrollAdvanceRow `gorm:"embedded"`

		TotalCount int64 `gorm:"column:total_count"`
	}

	args := payrollManagementArgs(period, params)
	args["limit"] = params.Limit
	args["offset"] = params.Offset

	err = s.db.WithContext(ctx).Raw(query, args).Scan(&page).Error
	if err != nil {
		s.log.Errorf("payroll: could not get advance list: %v", err)
		return nil, 0, period, domain.InternalServerError
	}

	// Umumiy son har bir qatorda takrorlanadi (COUNT(*) OVER ()), birinchisidan olinadi.
	var totalCount int64
	if len(page) > 0 {
		totalCount = page[0].TotalCount
	}

	rows := make([]domain.EmployeePayrollAdvanceRow, 0, len(page))
	for _, r := range page {
		rows = append(rows, r.EmployeePayrollAdvanceRow)
	}

	return rows, totalCount, period, nil
}

// resolveCalcDate — hisob qaysi kungacha olib borilishini aniqlaydi.
//
// dateStr berilgan bo'lsa u tekshiriladi (shu oy ichida va kelajakda emas),
// bo'lmasa cron bilan bir xil qoida: kechagi kun, lekin oy chegarasidan chiqmagan
// holda. Oyning 1-kunida joriy oy uchun hali tugagan kun yo'q — oy boshi olinadi
// va barcha summalar 0 bo'ladi.
func resolveCalcDate(year, month int, dateStr string) (time.Time, error) {
	monthStart := time.Date(year, time.Month(month), 1, 0, 0, 0, 0, time.UTC)
	monthEnd := monthStart.AddDate(0, 1, -1)

	if dateStr != "" {
		date, err := time.Parse(constants.TimeOnlyDateFormat, dateStr)
		if err != nil {
			return time.Time{}, fmt.Errorf("date must be YYYY-MM-DD: %w", err)
		}
		if date.Before(monthStart) || date.After(monthEnd) {
			return time.Time{}, fmt.Errorf("date %s is outside %d-%02d", dateStr, year, month)
		}
		if date.After(tashkentNow()) {
			return time.Time{}, fmt.Errorf("date %s is in the future", dateStr)
		}
		return date, nil
	}

	yesterday := tashkentNow().AddDate(0, 0, -1)
	switch {
	case yesterday.Before(monthStart):
		return monthStart, nil
	case yesterday.After(monthEnd):
		return monthEnd, nil
	default:
		return yesterday, nil
	}
}

// region Period

// tashkentNow — Toshkent devor-vaqti. Loyihada sana chegaralari hamma joyda
// UTC+5 bo'yicha olinadi (qarang: attendance service, report handler).
func tashkentNow() time.Time {
	return time.Now().UTC().Add(domain.TashkentTimeDif)
}

// resolvePayrollPeriod — so'ralgan yil/oyni tekshiradi. year yoki month 0 bo'lsa
// joriy yil/oy olinadi.
//
// IsLive faqat ma'lumot uchun: hisob doim employee_payrolls'dan o'qiladi, lekin
// joriy oy qatorlari har kecha o'zgarib turadi, o'tgan oylar esa yakuniy.
func resolvePayrollPeriod(year, month int) (domain.PayrollPeriod, error) {
	now := tashkentNow()
	if year == 0 {
		year = now.Year()
	}
	if month == 0 {
		month = int(now.Month())
	}
	if month < 1 || month > 12 {
		return domain.PayrollPeriod{}, fmt.Errorf("invalid month: %d", month)
	}

	firstDay := time.Date(year, time.Month(month), 1, 0, 0, 0, 0, time.UTC)
	if firstDay.After(now) {
		return domain.PayrollPeriod{}, fmt.Errorf("period is in the future: %d-%02d", year, month)
	}

	isCurrentMonth := year == now.Year() && month == int(now.Month())

	lastDay := firstDay.AddDate(0, 1, -1)
	if isCurrentMonth {
		lastDay = now
	}

	return domain.PayrollPeriod{
		Year:   year,
		Month:  month,
		From:   firstDay.Format(constants.TimeOnlyDateFormat),
		To:     lastDay.Format(constants.TimeOnlyDateFormat),
		IsLive: isCurrentMonth,
	}, nil
}

// region Helpers

// selectPayrolls — employee_payrolls'dan bir sahifa o'qiydi.
func (s *Services) selectPayrolls(
	ctx context.Context, period domain.PayrollPeriod, filter payrollReadFilter,
) ([]employeePayrollPageRow, error) {
	var page []employeePayrollPageRow

	args := payrollSelectArgs(period, filter)
	args["limit"] = filter.Limit
	args["offset"] = filter.Offset

	err := s.db.WithContext(ctx).Raw(employeePayrollsSelectQuery, args).Scan(&page).Error
	if err != nil {
		s.log.Errorf("payroll: could not read payrolls: %v", err)
		return nil, domain.InternalServerError
	}

	return page, nil
}

// payrollSelectArgs — ro'yxat va statistika uchun umumiy parametrlar.
// Limit/offset bu yerda yo'q: ular faqat ro'yxatga tegishli.
func payrollSelectArgs(period domain.PayrollPeriod, filter payrollReadFilter) map[string]any {
	return map[string]any{
		"year":                period.Year,
		"month":               period.Month,
		"employee_id":         nullIfEmpty(filter.EmployeeId),
		"store_id":            nullIfEmpty(filter.StoreId),
		"company_id":          nullIfEmpty(filter.CompanyId),
		"role_type":           nullIfEmpty(filter.RoleType),
		"search":              nullIfEmpty(payrollSearchPattern(filter.Search)),
		"out_of_worked_hours": filter.OutOfWorkedHours,
		// Bo'sh massiv NULL bo'lib ketadi → o'sha shart tekshirilmaydi.
		"roles":             pq.StringArray(filter.Roles),
		"only_worked":       filter.OnlyWorked,
		"exclude_franchise": filter.ExcludeFranchise,
	}
}

// GetStorePayrollStatistics — GetStorePayrolls ro'yxatining yig'ma ko'rsatkichlari.
//
// Ro'yxat bilan bir xil filtrlardan o'tadi (davr, do'kon, kompaniya va rol +
// davomat doirasi, franshiza do'konlari chiqarib tashlanishi ham), lekin
// sahifalanmaydi: limit/offset o'zgarganda raqamlar o'zgarmaydi, filtrga mos
// barcha do'kon hisobga olinadi.
func (s *Services) GetStorePayrollStatistics(
	ctx context.Context, params *domain.EmployeePayrollQueryParams,
) (*domain.StorePayrollStatistics, domain.PayrollPeriod, error) {
	period, err := resolvePayrollPeriod(params.Year, params.Month)
	if err != nil {
		s.log.Errorf("payroll: invalid period: %v", err)
		return nil, period, domain.BadRequestError
	}

	var stats domain.StorePayrollStatistics
	err = s.db.WithContext(ctx).Raw(storePayrollStatisticsQuery, map[string]any{
		"year":           period.Year,
		"month":          period.Month,
		"company_id":     nullIfEmpty(params.CompanyId),
		"store_id":       nullIfEmpty(params.StoreId),
		"status":         constants.GeneralStatusActive,
		"roles":          pq.StringArray(payrollSalesRoles),
		"work_day_hours": payrollWorkDayHours,
	}).Scan(&stats).Error
	if err != nil {
		s.log.Errorf("payroll: could not get store statistics: %v", err)
		return nil, period, domain.InternalServerError
	}

	return &stats, period, nil
}

// GetPayrollStatistics — GetEmployeePayrolls ro'yxatining yig'ma ko'rsatkichlari.
//
// Ro'yxat bilan bir xil filtrlardan o'tadi (davr, do'kon, kompaniya, rol,
// role_type va "faqat ishlaganlar" doirasi), lekin sahifalanmaydi: limit/offset
// o'zgarganda raqamlar o'zgarmaydi, hamma mos xodim hisobga olinadi.
func (s *Services) GetPayrollStatistics(
	ctx context.Context, params *domain.EmployeePayrollQueryParams,
) (*domain.PayrollStatistics, domain.PayrollPeriod, error) {
	period, err := resolvePayrollPeriod(params.Year, params.Month)
	if err != nil {
		s.log.Errorf("payroll: invalid period: %v", err)
		return nil, period, domain.BadRequestError
	}

	filter := payrollReadFilter{
		CompanyId:        params.CompanyId,
		StoreId:          params.StoreId,
		Search:           params.Search,
		RoleType:         params.RoleType,
		Roles:            payrollSalesRoles,
		OnlyWorked:       true,
		ExcludeFranchise: true,
	}

	var stats domain.PayrollStatistics
	err = s.db.WithContext(ctx).
		Raw(payrollStatisticsQuery, payrollSelectArgs(period, filter)).
		Scan(&stats).Error
	if err != nil {
		s.log.Errorf("payroll: could not get statistics: %v", err)
		return nil, period, domain.InternalServerError
	}

	return &stats, period, nil
}

func payrollRowsOf(page []employeePayrollPageRow) []domain.EmployeePayrollRow {
	rows := make([]domain.EmployeePayrollRow, len(page))
	for i := range page {
		rows[i] = page[i].EmployeePayrollRow
	}
	return rows
}

// paginateStores — filtrga mos do'konlarning bir sahifasini va umumiy sonini qaytaradi.
//
// Franshiza do'konlari (companies.is_franchise = true) ro'yxatga kirmaydi.
// Kompaniyasi biriktirilmagan do'kon franshiza emas deb qaraladi — javobdagi
// is_franchise maydoni va tartiblash ham shu COALESCE qoidasiga tayanadi.
func (s *Services) paginateStores(
	ctx context.Context, period domain.PayrollPeriod, params *domain.EmployeePayrollQueryParams,
) ([]storeRef, int64, error) {
	newQuery := func() *gorm.DB {
		q := s.db.WithContext(ctx).
			Table("stores").
			Joins("LEFT JOIN companies c ON c.id = stores.company_id").
			Where("stores.deleted_at IS NULL").
			Where("stores.is_active = TRUE").
			Where("COALESCE(c.is_franchise, false) = false")
		if params.CompanyId != "" {
			q = q.Where("stores.company_id = ?", params.CompanyId)
		}
		if params.StoreId != "" {
			q = q.Where("stores.id = ?", params.StoreId)
		}
		// Normaga nisbatan filtr: faqat shunday xodimi bor do'konlar. Doira
		// storePayrollTotalsQuery bilan bir xil (rol mos, davomati bor).
		if params.OutOfWorkedHours != nil {
			q = q.Where(`EXISTS (
				SELECT 1
				FROM employee_payrolls p
				WHERE p.store_id = stores.id
				  AND p.year = ?
				  AND p.month = ?
				  AND (p.role_names && CAST(? AS text[]) OR `+payrollRoleTypeSQL+`)
				  AND `+payrollIncludedRowSQL+`
				  AND CASE WHEN CAST(? AS boolean)
				           THEN p.avg_monthly_hours < p.worked_hours
				           ELSE p.avg_monthly_hours > p.worked_hours
				      END)`,
				period.Year, period.Month, pq.StringArray(payrollSalesRoles), *params.OutOfWorkedHours)
		}
		return q
	}

	var totalCount int64
	if err := newQuery().Count(&totalCount).Error; err != nil {
		s.log.Errorf("payroll: could not count stores: %v", err)
		return nil, 0, domain.InternalServerError
	}

	var stores []storeRef
	err := newQuery().
		Select(`
			stores.id,
			stores.name,
			COALESCE(stores.employee_count, 0) AS store_employee_count,
			(SELECT COUNT(*)
			   FROM employees e
			  WHERE e.store_id = stores.id
			    AND e.is_active = TRUE
			    AND e.status = ?
			    AND e.deleted_at IS NULL) AS active_store_employee_count,
			COALESCE(c.is_franchise, false) AS is_franchise`,
			constants.GeneralStatusActive).
		Order("COALESCE(c.is_franchise, false) ASC").
		Order("stores.name ASC").
		// Limit <= 0 → cheklovsiz (Excel eksporti barcha do'konni oladi).
		// GORM'da Limit(0) "LIMIT 0" ga aylanadi va hech narsa qaytmaydi,
		// shuning uchun -1 beriladi: u LIMIT bandini butunlay tushiradi.
		Limit(payrollNoLimit(params.Limit)).
		Offset(params.Offset).
		Find(&stores).Error
	if err != nil {
		s.log.Errorf("payroll: could not get stores: %v", err)
		return nil, 0, domain.InternalServerError
	}

	return stores, totalCount, nil
}

func storeIdsOf(stores []storeRef) []string {
	ids := make([]string, 0, len(stores))
	for _, store := range stores {
		ids = append(ids, store.Id)
	}
	return ids
}

// mergeStoreTotals — do'kon ro'yxati tartibini saqlab, yig'indilarni ularga
// biriktiradi. Payroll qatori yo'q do'kon ham javobda qoladi (nol summalar
// bilan), aks holda sahifadagi do'konlar soni _meta bilan mos kelmasdi.
func mergeStoreTotals(stores []storeRef, totals []domain.StorePayroll) []domain.StorePayroll {
	byStore := make(map[string]domain.StorePayroll, len(totals))
	for _, total := range totals {
		byStore[total.StoreId] = total
	}

	result := make([]domain.StorePayroll, 0, len(stores))
	for _, store := range stores {
		total, ok := byStore[store.Id]
		if !ok {
			total = domain.StorePayroll{StoreId: store.Id}
		}
		total.StoreName = store.Name
		total.EmployeeCount = store.EmployeeCount
		total.ActiveStoreEmployeeCount = store.ActiveStoreEmployeeCount
		total.IsFranchise = store.IsFranchise
		result = append(result, total)
	}
	return result
}

// region SQL

// payrollNewStoreSQL — "yangi apteka" bayrog'ining SQL ifodasi. Cron
// (payrollUpsertQuery) ham, hisobot (employeePayrollsSelectQuery) ham AYNAN
// shu qoidani ishlatadi.
//
// firstSaleAt — stores.first_sale_at ustuni (UTC'da saqlanadi, Toshkent
// sanasiga +5 soat bilan o'giriladi); monthStart — hisoblanayotgan oyning
// 1-kuni (date). Birinchi savdo 15-sanadan oldin bo'lsa ochilgan oy + keyingi
// 1 oy, 15-sana yoki keyin bo'lsa ochilgan oy + keyingi 2 oy yangi hisoblanadi.
// first_sale_at bo'sh bo'lsa FALSE.
func payrollNewStoreSQL(firstSaleAt, monthStart string) string {
	opened := "date_trunc('month', (" + firstSaleAt + " + INTERVAL '5 hours')::date)"
	return `COALESCE(
            ` + monthStart + ` >= ` + opened + `
            AND ` + monthStart + ` < ` + opened + `
                + CASE WHEN EXTRACT(DAY FROM ` + firstSaleAt + ` + INTERVAL '5 hours') < 15
                       THEN INTERVAL '2 months'
                       ELSE INTERVAL '3 months'
                  END,
            FALSE)`
}

// payrollUpsertQuery — bitta oyni oy boshidan @calc_date'gacha hisoblab
// employee_payrolls'ga yozadi.
//
// Bosqichlar:
//
//	workdays — oydagi va o'tgan ish kunlari (yakshanba va holidays chiqarilgan)
//	*_agg    — davomat, bonus, do'kon savdosi, rejalar, rollar — har biri bir marta
//	base     — xodim ma'lumotlari + yuqoridagi yig'indilar
//	calc     — actual_salary va kesilgan DO'KON rejasi (expected_plan)
//	kpi      — do'kon bajarilish foizi
//	kpi_tier — foizdan reja pog'onasi (plan_kpi_percent)
//	kpi_rate — amaldagi kpi_percent: xodimniki bo'lsa o'sha, bo'lmasa pog'ona
//	final    — kpi_amount = (zav bo'lsa do'kon, aks holda o'z savdosi) * kpi_percent
//	INSERT   — UPSERT: qator yo'q bo'lsa yaratadi, bor bo'lsa yangilaydi
//
// ON CONFLICT'da avans, status, approved_by va completed_at YANGILANMAYDI —
// ular qo'lda kiritiladi. Ushlab qolishlar (deduction_*_amount) esa har safar
// deduction_installments'dan shu oy uchun qayta yig'ilib yoziladi (qarang:
// deduction_agg). net_pay_amount mavjud qatordagi avanslar va yangi yig'ilgan
// ushlab qolishlar ayirilgan holda qayta hisoblanadi.
var payrollUpsertQuery = `
WITH bounds AS (
    SELECT
        make_date(@year, @month, 1)                                      AS month_start,
        (make_date(@year, @month, 1) + INTERVAL '1 month - 1 day')::date AS month_end,
        CAST(@calc_date AS date)                                         AS calc_date
),
workdays AS (
    SELECT
        b.month_start,
        b.calc_date,
        -- Toshkent kun chegaralarining UTC timestamp ko'rinishi. employee_bonus'da
        -- created_at UTC'da saqlanadi; ustunning o'ziga funksiya qo'llash
        -- ((created_at + interval '5 hours')::date) indeksdan foydalanishga yo'l
        -- qo'ymaydi, shuning uchun chegara qiymatlari suriladi.
        b.month_start::timestamp - INTERVAL '5 hours'     AS from_ts,
        (b.calc_date + 1)::timestamp - INTERVAL '5 hours' AS to_ts,
        (SELECT COUNT(*)::int
           FROM generate_series(b.month_start, b.month_end, INTERVAL '1 day') d
          WHERE EXTRACT(DOW FROM d) <> 0
            AND NOT EXISTS (SELECT 1 FROM holidays h WHERE h.date = d::date)) AS month_work_days,
        (SELECT COUNT(*)::int
           FROM generate_series(b.month_start, b.calc_date, INTERVAL '1 day') d
          WHERE EXTRACT(DOW FROM d) <> 0
            AND NOT EXISTS (SELECT 1 FROM holidays h WHERE h.date = d::date)) AS elapsed_work_days,
        EXTRACT(DAY FROM b.month_end)::int  AS month_days,
        EXTRACT(DAY FROM b.calc_date)::int  AS elapsed_days
    FROM bounds b
),
-- Yig'indilar barcha xodimlar uchun BIR MARTA hisoblanadi.
-- Ilgari bular LATERAL orqali har bir xodimga alohida bajarilardi — xodimlar
-- soniga ko'paytirilgan skan bo'lib, so'rov daqiqalab cho'zilardi.
attendance_agg AS (
    SELECT d.employee_id,
           SUM(d.worked_minutes)::numeric / 60.0 AS worked_hours
    FROM employee_attendance_days d, workdays w
    WHERE d.employee_id IS NOT NULL
      AND d.work_date BETWEEN w.month_start AND w.calc_date
    GROUP BY d.employee_id
),
bonus_agg AS (
    SELECT b2.employee_id, SUM(b2.bonus_amount) AS bonus_amount
    FROM employee_bonus b2, workdays w
    WHERE b2.employee_id IS NOT NULL
      AND b2.deleted_at IS NULL
      AND b2.created_at >= w.from_ts
      AND b2.created_at <  w.to_ts
    GROUP BY b2.employee_id
),
-- Davr savdosi — yagona manba sales jadvali. U BIR MARTA o'qiladi, natija
-- do'kon va xodim kesimida ikkiga bo'linadi: do'kon summasi KPI uchun, xodim
-- summasi ko'rsatish uchun.
--
-- Filtr GetSalesStats'dagi bilan bir xil: yakunlangan sotuv (stage = 9) va
-- yakunlangan qaytarish (stage = 11, total_amount manfiy) completed_at bo'yicha.
-- Ya'ni sof savdo: qisman qaytarishda asl chek butunlay emas, faqat qaytarilgan
-- qism ayiriladi. Ilgari is_returned = true cheklar to'liq chiqarib tashlanardi.
--
-- Qaytarish cheki qaytarishni rasmiylashtirgan kassir nomiga yoziladi; summa
-- parent_id orqali asl sotuvchi (va asl do'kon) hisobidan ayiriladi.
sales_agg AS (
    SELECT CASE WHEN p.id IS NOT NULL THEN p.store_id    ELSE sl.store_id    END AS store_id,
           CASE WHEN p.id IS NOT NULL THEN p.employee_id ELSE sl.employee_id END AS employee_id,
           SUM(sl.total_amount) AS amount
    FROM sales sl
    CROSS JOIN workdays w
    LEFT JOIN sales p ON p.id = sl.parent_id AND sl.sale_type = 'RETURN'
    WHERE sl.stage IN (9, 11)
      AND sl.completed_at >= w.from_ts
      AND sl.completed_at <  w.to_ts
    GROUP BY 1, 2
),
-- Do'kon aylanmasi: xodimga biriktirilmagan sotuv ham kiradi.
store_sales_agg AS (
    SELECT sa.store_id, SUM(sa.amount) AS store_sales_amount
    FROM sales_agg sa
    WHERE sa.store_id IS NOT NULL
    GROUP BY sa.store_id
),
-- Xodimning shaxsiy savdosi. Do'kon bo'yicha cheklanmaydi: xodim boshqa
-- do'konda smenaga chiqib sotgan bo'lsa ham o'z hisobiga tushadi.
employee_sales_agg AS (
    SELECT sa.employee_id, SUM(sa.amount) AS individual_sales_amount
    FROM sales_agg sa
    WHERE sa.employee_id IS NOT NULL
    GROUP BY sa.employee_id
),
-- Xodimning oylik rejasi. employee_targets'ning unikal kaliti
-- (employee_id, store_id, year, month) — ya'ni ichida store_id bor, va xodim oy
-- davomida boshqa do'konga ko'chirilsa unda BIR NECHTA qator bo'ladi.
-- To'g'ridan-to'g'ri JOIN qilinsa xodim bir necha marta chiqib, INSERT bitta
-- (employee_id, year, month) ga ikki marta urinardi va Postgres
-- "ON CONFLICT DO UPDATE cannot affect row a second time" bilan yiqilardi.
-- Do'konlar bo'yicha yig'indi olinadi: xodimning oy uchun umumiy rejasi.
targets_agg AS (
    SELECT et.employee_id, SUM(et.amount) AS amount
    FROM employee_targets et
    WHERE et.year = @year AND et.month = @month
    GROUP BY et.employee_id
),
roles_agg AS (
    SELECT er.employee_id,
           string_agg(r.name, ', ' ORDER BY r.name) AS role,
           array_agg(r.name ORDER BY r.name)        AS role_names
    FROM employee_roles er
    JOIN roles r ON r.id = er.role_id
    GROUP BY er.employee_id
),
-- Ushlab qolishlar: shu oyga tushgan to'lovlar (deduction_installments), xodim +
-- do'kon bo'yicha yig'ilgan va tur bo'yicha uchta ustunga ajratilgan. Qoida
-- ro'yxatdagi payrollDeductionInstallmentsSQL bilan bir xil: to'langan ham,
-- to'lanmagan ham kiradi; TERM/RECOUNT/FINE'dan boshqa tur hech qaysi summaga
-- kirmaydi (payroll qatorida unga ustun yo'q).
deduction_agg AS (
    SELECT i.employee_id, i.store_id,
           COALESCE(SUM(i.amount) FILTER (WHERE dt.code = '` + domain.DeductionCodeTerm + `'), 0)    AS term_amount,
           COALESCE(SUM(i.amount) FILTER (WHERE dt.code = '` + domain.DeductionCodeRecount + `'), 0) AS recount_amount,
           COALESCE(SUM(i.amount) FILTER (WHERE dt.code = '` + domain.DeductionCodeFine + `'), 0)    AS fine_amount
    FROM deduction_installments i
    JOIN deduction_details dd ON dd.id = i.deduction_detail_id
    JOIN deduction_types  dt ON dt.id = dd.deduction_type_id
    WHERE i.year = @year AND i.month = @month
    GROUP BY i.employee_id, i.store_id
),
base AS (
    SELECT
        e.id                                    AS employee_id,
        e.company_id                            AS company_id,
        e.store_id                              AS store_id,
        COALESCE(s.name, '')                    AS store_name,
        -- YANGI APTEKA (qarang: payrollNewStoreSQL va kpi_tier).
        ` + payrollNewStoreSQL("s.first_sale_at", "w.month_start") + ` AS is_new_store,
        COALESCE(e.first_name, '')              AS first_name,
        COALESCE(e.last_name, '')               AS last_name,
        COALESCE(e.full_name, '')               AS full_name,
        COALESCE(e.position, '')                AS position_snapshot,
        COALESCE(rl.role, '')                   AS role,
        COALESCE(rl.role_names, '{}')           AS role_names,
        e.experience_years                      AS experience_years,
        -- Oylik norma = oydagi ish kunlari × xodimning kunlik smenasi. Kun soni
        -- kalendardan olinadi, shuning uchun fevral va mart uchun norma har xil
        -- bo'ladi va actual_salary to'g'ri proporsiyada chiqadi.
        --
        -- Kunlik smena employees.daily_work_hours'dan olinadi (4/7/8). Kiritilmagan
        -- bo'lsa (0) payrollWorkDayHours default'iga tushadi (eski xatti-harakat).
        -- DIQQAT: izohlarda parametr nomini yozmang. GORM ularni oddiy matn
        -- almashtirish bilan topadi va izoh ichidagisini ham bog'laydi; keyin
        -- Postgres "could not determine data type of parameter" bilan yiqiladi.
        --
        -- Imtiyozli xodim (is_privileged) face-id o'tmaydi: normasi 0, oklad
        -- to'lanmaydi, bonus olmaydi va store_target'ga bog'lanmaydi (reja
        -- ustunlari 0). Oyligi faqat do'kon aylanmasidan (qarang: final).
        ` + domain.PrivilegedEmployeeSQL("e.role_type") + ` AS is_privileged,
        CASE WHEN ` + domain.PrivilegedEmployeeSQL("e.role_type") + ` THEN 0
             ELSE w.month_work_days
                  * COALESCE(NULLIF(e.daily_work_hours, 0), CAST(@work_day_hours AS numeric))
        END                                     AS avg_monthly_hours,
        e.salary                                AS salary_rate_amount,
        -- Xodim kartochkasidagi shaxsiy KPI foizi. 0 bo'lsa "kiritilmagan"
        -- degani va reja pog'onasi ishlatiladi (qarang: kpi_rate).
        COALESCE(e.kpi_percent, 0)              AS employee_kpi_percent,
        -- QQSsiz KPI bayrog'i va rol kodi — faqat kpi_amount bazasi uchun.
        COALESCE(e.kpi_bez_nds, FALSE)          AS kpi_bez_nds,
        COALESCE(e.role_type, '')               AS role_type,
        COALESCE(att.worked_hours, 0)            AS worked_hours,
        COALESCE(es.individual_sales_amount, 0)  AS individual_sales_amount,
        CASE WHEN ` + domain.PrivilegedEmployeeSQL("e.role_type") + ` THEN 0
             ELSE COALESCE(bon.bonus_amount, 0)
        END                                     AS bonus_amount,
        CASE WHEN ` + domain.PrivilegedEmployeeSQL("e.role_type") + ` THEN NULL
             ELSE st.id
        END                                     AS store_target_id,
        CASE WHEN ` + domain.PrivilegedEmployeeSQL("e.role_type") + ` THEN 0
             ELSE COALESCE(st.amount, 0)
        END                                     AS store_plan_amount,
        COALESCE(ss.store_sales_amount, 0)      AS store_sales_amount,
        CASE WHEN ` + domain.PrivilegedEmployeeSQL("e.role_type") + ` THEN 0
             ELSE COALESCE(et.amount, 0)
        END                                     AS employee_plan_amount,
        COALESCE(ded.term_amount, 0)            AS deduction_term_amount,
        COALESCE(ded.recount_amount, 0)         AS deduction_recount_amount,
        COALESCE(ded.fine_amount, 0)            AS deduction_fine_amount,
        w.month_work_days,
        w.elapsed_work_days,
        w.month_days,
        w.elapsed_days
    FROM employees e
    CROSS JOIN workdays w
    LEFT JOIN stores s          ON s.id = e.store_id
    LEFT JOIN roles_agg rl      ON rl.employee_id = e.id
    LEFT JOIN attendance_agg att ON att.employee_id = e.id
    LEFT JOIN employee_sales_agg es ON es.employee_id = e.id
    LEFT JOIN bonus_agg bon     ON bon.employee_id = e.id
    LEFT JOIN store_sales_agg ss ON ss.store_id = e.store_id
    LEFT JOIN store_targets st
           ON st.store_id = e.store_id AND st.year = @year AND st.month = @month
    LEFT JOIN targets_agg et ON et.employee_id = e.id
    LEFT JOIN deduction_agg ded ON ded.employee_id = e.id AND ded.store_id = e.store_id
    WHERE e.is_active
      AND e.status = @status
      AND e.deleted_at IS NULL
),
calc AS (
    SELECT b.*,
           -- Norma ichidagi soatlar o'z okladidan, normadan ORTIQ soatlar esa
           -- oklad bilan chegara (qarang: payrollOvertimeRateCap) dan kichigining
           -- soatbayidan hisoblanadi. avg_monthly_hours = 0 bo'lsa 0 qaytadi.
           --
           -- Yarim stavka (kunlik smena 4 soat, ya'ni norma = ish kunlari × 4):
           -- ortiqcha soatlarning soatbayi o'z normasidan emas, TO'LIQ stavka
           -- normasidan (ish kunlari × kunlik smena default'i) olinadi. Masalan
           -- norma 100, to'liq norma 200: ortiqcha soat oklad / 200 dan to'lanadi.
           -- Norma ichidagi hisob va boshqa xodimlar o'zgarishsiz.
           COALESCE(ROUND(CASE
               -- Imtiyozli xodimga oklad to'lanmaydi.
               WHEN b.is_privileged THEN 0
               WHEN b.worked_hours > b.avg_monthly_hours
               THEN b.salary_rate_amount
                    + (b.worked_hours - b.avg_monthly_hours)
                      * LEAST(b.salary_rate_amount, CAST(@overtime_rate_cap AS numeric))
                      / NULLIF(CASE
                            WHEN b.avg_monthly_hours = b.month_work_days * CAST(@half_shift_hours AS numeric)
                            THEN b.month_work_days * CAST(@work_day_hours AS numeric)
                            ELSE b.avg_monthly_hours
                        END, 0)
               ELSE b.salary_rate_amount * (b.worked_hours / NULLIF(b.avg_monthly_hours, 0))
           END, 2), 0) AS actual_salary_amount,
           -- DO'KON rejasi o'tgan KALENDAR kunlariga proporsional kesiladi:
           -- oy 31 kun, kecha 30-sana bo'lsa → reja * 30 / 31.
           -- Ish kuni emas, ketma-ket kun — buxgalteriya shu tartibda hisoblaydi.
           COALESCE(ROUND(b.store_plan_amount * b.elapsed_days / NULLIF(b.month_days, 0), 2), 0) AS expected_plan_amount
    FROM base b
),
kpi AS (
    SELECT c.*,
           -- Do'kon savdosi kesilgan do'kon rejasiga nisbatan o'lchanadi.
           -- Reja 0 bo'lsa (oy boshi yoki target yo'q) foiz ham 0.
           COALESCE(ROUND(c.store_sales_amount / NULLIF(c.expected_plan_amount, 0) * 100, 2), 0) AS plan_achievement_percent
    FROM calc c
),
kpi_tier AS (
    SELECT k.*,
           -- 77–79.99% oraliq ham 0.6 oladi, lekin FAQAT oy yakunlanganda
           -- (hisob oyning oxirgi kunigacha yetganda: cron oyning 1-kunida
           -- o'tgan oyni yopganda yoki o'tgan oy qo'lda qayta hisoblanganda).
           -- Oy davomida bu oraliq 0 ko'rsatadi.
           --
           -- Yangi apteka (is_new_store) oy yakunlanganda target foizidan qat'i
           -- nazar QAT'IY 1.0 oladi (0% ham, 120% ham). Oy davomida esa
           -- oddiy pog'onalar bo'yicha ko'rsatiladi.
           CAST(CASE
               -- Imtiyozli xodim reja pog'onasiga bog'lanmaydi.
               WHEN k.is_privileged                   THEN 0
               WHEN k.is_new_store
                AND k.elapsed_days >= k.month_days    THEN 1.0
               WHEN k.plan_achievement_percent >= 100 THEN 1.4
               WHEN k.plan_achievement_percent >= 90  THEN 1.0
               WHEN k.plan_achievement_percent >= 80  THEN 0.6
               WHEN k.plan_achievement_percent >= 77
                AND k.elapsed_days >= k.month_days    THEN 0.6
               ELSE 0
           END AS numeric) AS plan_kpi_percent
    FROM kpi k
),
kpi_rate AS (
    SELECT t.*,
           -- Xodim kartochkasida foiz kiritilgan bo'lsa (kpi_percent > 0) o'sha
           -- ISHLATILADI va reja pog'onasi e'tiborga olinmaydi — ya'ni do'kon
           -- rejani bajarmasa ham bu xodim KPI oladi. Kiritilmagan bo'lsa
           -- (0) umumiy qoida: pog'ona do'kon rejasidan chiqadi.
           -- Imtiyozli xodimda faqat kartochkadagi foiz (0 bo'lsa KPI ham 0).
           CASE WHEN t.is_privileged
                THEN t.employee_kpi_percent
                WHEN t.employee_kpi_percent > 0
                THEN t.employee_kpi_percent
                ELSE t.plan_kpi_percent
           END AS kpi_percent
    FROM kpi_tier t
),
final AS (
    SELECT r.*,
           -- QQSsiz KPI (kpi_bez_nds = true): baza role_type'dan olinadi va
           -- 1.12 ga bo'linadi (QQS chiqariladi) — head_pharmacist do'kon aylanmasidan,
           -- pharmacist o'z savdosidan. Qolgan hamma holatda eski qoida:
           -- zav do'kon aylanmasidan, qolganlar o'z savdosidan oladi.
           -- Xodimda ikkala rol ham bo'lsa zav ustun turadi.
           -- Imtiyozli xodim har doim do'kon aylanmasidan oladi (QQSsiz bo'lsa / 1.12).
           ROUND(CASE WHEN r.is_privileged AND r.kpi_bez_nds
                      THEN r.store_sales_amount / CAST(@nds_divisor AS numeric)
                      WHEN r.is_privileged
                      THEN r.store_sales_amount
                      WHEN r.kpi_bez_nds AND r.role_type = CAST(@head_pharmacist AS text)
                      THEN r.store_sales_amount / CAST(@nds_divisor AS numeric)
                      WHEN r.kpi_bez_nds AND r.role_type = CAST(@pharmacist AS text)
                      THEN r.individual_sales_amount / CAST(@nds_divisor AS numeric)
                      WHEN @zav_role = ANY(r.role_names)
                      THEN r.store_sales_amount
                      -- Roli biriktirilmagan bosh farmatsevt ham Заведующий kabi
                      -- do'kon aylanmasidan oladi. Roli bor xodimga tegmaydi.
                      -- role_names bu yerda array_agg(roles.name) — varchar[];
                      -- text[] bilan solishtirish uchun aniq cast shart.
                      WHEN r.role_type = CAST(@head_pharmacist AS text)
                       AND NOT (CAST(r.role_names AS text[]) && CAST(@sales_roles AS text[]))
                      THEN r.store_sales_amount
                      ELSE r.individual_sales_amount
                 END * r.kpi_percent / 100.0, 2) AS kpi_amount
    FROM kpi_rate r
)
INSERT INTO employee_payrolls (
    id, employee_id, company_id, store_id, store_name,
    first_name, last_name, full_name, position_snapshot, role, role_names,
    experience_years, worked_hours, avg_monthly_hours,
    salary_rate_amount, actual_salary_amount, individual_sales_amount,
    store_target_id, store_plan_amount, store_sales_amount,
    employee_plan_amount, expected_plan_amount, plan_achievement_percent,
    month_work_days, elapsed_work_days,
    plan_kpi_percent, employee_kpi_percent, kpi_percent, kpi_amount, bonus_amount,
    deduction_term_amount, deduction_recount_amount, deduction_fine_amount,
    gross_salary_amount, net_pay_amount,
    status, year, month, calculated_at
)
SELECT
    uuid_generate_v4(), f.employee_id, f.company_id, f.store_id, f.store_name,
    f.first_name, f.last_name, f.full_name, f.position_snapshot, f.role, f.role_names,
    f.experience_years, f.worked_hours, f.avg_monthly_hours,
    f.salary_rate_amount, f.actual_salary_amount, f.individual_sales_amount,
    f.store_target_id, f.store_plan_amount, f.store_sales_amount,
    f.employee_plan_amount, f.expected_plan_amount, f.plan_achievement_percent,
    f.month_work_days, f.elapsed_work_days,
    f.plan_kpi_percent, f.employee_kpi_percent, f.kpi_percent,
    f.kpi_amount,
    f.bonus_amount,
    f.deduction_term_amount, f.deduction_recount_amount, f.deduction_fine_amount,
    f.actual_salary_amount + f.kpi_amount + f.bonus_amount,
    -- Yangi qatorda avans hali yo'q: itog = gross minus ushlab qolishlar
    f.actual_salary_amount + f.kpi_amount + f.bonus_amount
        - (f.deduction_term_amount + f.deduction_recount_amount + f.deduction_fine_amount),
    @draft, @year, @month, NOW()
FROM final f
ON CONFLICT (employee_id, year, month) DO UPDATE SET
    company_id               = EXCLUDED.company_id,
    store_id                 = EXCLUDED.store_id,
    store_name               = EXCLUDED.store_name,
    first_name               = EXCLUDED.first_name,
    last_name                = EXCLUDED.last_name,
    full_name                = EXCLUDED.full_name,
    position_snapshot        = EXCLUDED.position_snapshot,
    role                     = EXCLUDED.role,
    role_names               = EXCLUDED.role_names,
    experience_years         = EXCLUDED.experience_years,
    worked_hours             = EXCLUDED.worked_hours,
    avg_monthly_hours        = EXCLUDED.avg_monthly_hours,
    salary_rate_amount       = EXCLUDED.salary_rate_amount,
    actual_salary_amount     = EXCLUDED.actual_salary_amount,
    individual_sales_amount  = EXCLUDED.individual_sales_amount,
    store_target_id          = EXCLUDED.store_target_id,
    store_plan_amount        = EXCLUDED.store_plan_amount,
    store_sales_amount       = EXCLUDED.store_sales_amount,
    employee_plan_amount     = EXCLUDED.employee_plan_amount,
    expected_plan_amount     = EXCLUDED.expected_plan_amount,
    plan_achievement_percent = EXCLUDED.plan_achievement_percent,
    month_work_days          = EXCLUDED.month_work_days,
    elapsed_work_days        = EXCLUDED.elapsed_work_days,
    plan_kpi_percent         = EXCLUDED.plan_kpi_percent,
    employee_kpi_percent     = EXCLUDED.employee_kpi_percent,
    kpi_percent              = EXCLUDED.kpi_percent,
    kpi_amount               = EXCLUDED.kpi_amount,
    bonus_amount             = EXCLUDED.bonus_amount,
    gross_salary_amount      = EXCLUDED.gross_salary_amount,
    deduction_term_amount    = EXCLUDED.deduction_term_amount,
    deduction_recount_amount = EXCLUDED.deduction_recount_amount,
    deduction_fine_amount    = EXCLUDED.deduction_fine_amount,
    -- Avanslar qo'lda kiritilgan: MAVJUD qatordan olinadi. Ushlab qolishlar esa
    -- to'lov jadvalidan qayta yig'ilgan, shuning uchun EXCLUDED'dan.
    net_pay_amount           = EXCLUDED.gross_salary_amount
                               - (employee_payrolls.advance_card_amount
                                + employee_payrolls.advance_cash_amount
                                + EXCLUDED.deduction_term_amount
                                + EXCLUDED.deduction_recount_amount
                                + EXCLUDED.deduction_fine_amount),
    calculated_at            = NOW(),
    updated_at               = NOW()`

// employeePayrollsSelectQuery — hisobotni employee_payrolls'dan o'qiydi.
// Deyarli hamma narsa qatorning o'zida snapshot qilingan; ikkita istisno
// JONLI olinadi: role_type employees'dan, deduction_*_amount va
// deduction_is_paid esa deduction_installments'dan (qarang:
// payrollDeductionInstallmentsSQL).
//
// Nega snapshot emas: role_type management ekranidan tahrirlanadi
// (PUT /employee/payroll/{id}/management) va faqat employees'ga yoziladi.
// Snapshot bo'lganida tahrirdan keyin cron ishlagunicha hisobotda eski qiymat
// turgan bo'lardi. Ushlab qolishlar ham shunday: ular deduction_* jadvallarida
// yuritiladi va payroll qatoriga yozilmaydi.
//
// first_sale_at va is_new_store ham JONLI: stores'dan, so'ralgan oy bo'yicha
// (payrollNewStoreSQL — cron bilan bir xil qoida). Frontend yangi/eski aptekani
// shu ikki maydon bilan ajratadi.
//
// Filtrlar ixtiyoriy — NULL berilsa o'sha shart tekshirilmaydi.
var employeePayrollsSelectQuery = `
SELECT
    p.id, p.employee_id, p.store_id, p.store_name,
    ps.first_sale_at,
    ` + payrollNewStoreSQL("ps.first_sale_at", "make_date(p.year, p.month, 1)") + ` AS is_new_store,
    p.first_name, p.last_name, p.full_name, p.position_snapshot, p.role,
    COALESCE(e.role_type, '') AS role_type,
    p.experience_years, p.worked_hours, p.avg_monthly_hours,
    p.salary_rate_amount, p.actual_salary_amount, p.individual_sales_amount,
    p.store_target_id, p.store_plan_amount, p.store_sales_amount,
    p.employee_plan_amount, p.expected_plan_amount, p.plan_achievement_percent,
    p.month_work_days, p.elapsed_work_days,
    p.plan_kpi_percent, p.employee_kpi_percent, p.kpi_percent,
    p.kpi_amount, COALESCE(e.kpi_bez_nds, FALSE) AS kpi_bez_nds,
    p.bonus_amount, p.gross_salary_amount,
    p.advance_card_amount, p.advance_cash_amount,
    COALESCE(r.term_amount, 0)    AS deduction_term_amount,
    COALESCE(r.recount_amount, 0) AS deduction_recount_amount,
    COALESCE(r.fine_amount, 0)    AS deduction_fine_amount,
    COALESCE(r.is_paid, FALSE)    AS deduction_is_paid,
    p.net_pay_amount, p.status, p.year, p.month, p.completed_at, p.calculated_at,
    COUNT(*) OVER () AS total_count
FROM employee_payrolls p
LEFT JOIN employees e ON e.id = p.employee_id
LEFT JOIN stores ps   ON ps.id = p.store_id` + payrollDeductionInstallmentsSQL + payrollSelectFilterSQL + `
ORDER BY p.store_name, p.full_name
LIMIT NULLIF(@limit, 0) OFFSET @offset`

// payrollDeductionInstallmentsSQL — ushlab qolish qarzlarining so'ralgan oyga
// to'g'ri keladigan to'lovlari, xodim + do'kon bo'yicha yig'ilgan
// (p = employee_payrolls).
//
// Hamma tur kiradi, har biri o'z ustuniga tushadi: TERM → term_amount,
// RECOUNT → recount_amount, FINE → fine_amount. Keyin qo'shilgan boshqa tur
// (masalan SHORTAGE) hech qaysi summaga kirmaydi — payroll qatorida unga
// ustun yo'q — lekin is_paid'ga ta'sir qiladi.
//
// Bir xodimda bir oyda bir necha to'lov bo'lishi mumkin (ikki alohida qarz,
// yoki shtraf + pereuchyot), shuning uchun avval GROUP BY bilan yig'iladi,
// keyin JOIN qilinadi — aks holda payroll qatori ko'payib ketardi. Mos to'lov
// yo'q bo'lsa NULL, SELECT'da summalar 0 ga, is_paid FALSE ga tushiriladi.
//
// Summalarda is_paid bo'yicha filtr YO'Q: to'langan ham, to'lanmagan ham
// kiradi — ro'yxat "shu oyda qancha ushlab qolinadi"ni ko'rsatadi. is_paid esa
// bool_and: shu oydagi BARCHA to'lovlar to'langandagina true. Bitta qarz
// to'langan, ikkinchisi to'lanmagan bo'lsa false.
//
// Bu O'QISH tomoni. Cron (payrollUpsertQuery) xuddi shu qoida bilan summalarni
// employee_payrolls.deduction_*_amount ustunlariga yozadi va net_pay_amount'dan
// ayiradi; avans yangilash va statistikalar o'sha ustunlarga tayanadi. Cron
// ishlagunicha kunduzi kiritilgan o'zgarish faqat shu yerda (ro'yxatda) ko'rinadi.
const payrollDeductionInstallmentsSQL = `
LEFT JOIN (
    SELECT i.employee_id, i.store_id,
           SUM(i.amount) FILTER (WHERE dt.code = '` + domain.DeductionCodeTerm + `')    AS term_amount,
           SUM(i.amount) FILTER (WHERE dt.code = '` + domain.DeductionCodeRecount + `') AS recount_amount,
           SUM(i.amount) FILTER (WHERE dt.code = '` + domain.DeductionCodeFine + `')    AS fine_amount,
           bool_and(i.is_paid) AS is_paid
    FROM deduction_installments i
    JOIN deduction_details dd ON dd.id = i.deduction_detail_id
    JOIN deduction_types  dt ON dt.id = dd.deduction_type_id
    WHERE i.year  = @year
      AND i.month = @month
    GROUP BY i.employee_id, i.store_id
) r ON r.employee_id = p.employee_id AND r.store_id = p.store_id`

// payrollSelectFilterSQL — hisobotning WHERE bo'lagi. Ro'yxat ham, statistika
// ham AYNAN shu shartdan foydalanadi: aks holda ekrandagi qatorlar bilan
// yuqoridagi yig'ma raqamlar bir-biriga mos kelmay qolardi.
const payrollSelectFilterSQL = `
WHERE p.year = @year
  AND p.month = @month
  AND (CAST(@employee_id AS uuid) IS NULL OR p.employee_id = CAST(@employee_id AS uuid))
  AND (CAST(@store_id AS uuid)    IS NULL OR p.store_id    = CAST(@store_id AS uuid))
  AND (CAST(@company_id AS uuid)  IS NULL OR p.company_id  = CAST(@company_id AS uuid))
  AND (CAST(@role_type AS text)   IS NULL OR e.role_type   = CAST(@role_type AS text))
	AND (CAST(@search AS text)      IS NULL OR p.full_name ILIKE CAST(@search AS text))
  AND (CAST(@roles AS text[])     IS NULL OR p.role_names && CAST(@roles AS text[])
                                          OR ` + payrollRoleTypeSQL + `)
  AND (NOT CAST(@only_worked AS boolean) OR ` + payrollIncludedRowSQL + `)
  -- Franshiza do'koni qatorlari hisobotga kirmaydi (do'konlar ro'yxatidagi
  -- paginateStores qoidasi bilan bir xil). Do'konsiz qator kiraveradi.
  AND (NOT CAST(@exclude_franchise AS boolean) OR NOT EXISTS (
       SELECT 1
       FROM stores sf
       JOIN companies cf ON cf.id = sf.company_id
       WHERE sf.id = p.store_id
         AND cf.is_franchise = TRUE))` + payrollOutOfWorkedHoursSQL

// payrollRoleTypeSQL — rol filtrining ikkinchi yo'li (p = employee_payrolls):
// xodimga "Кассир"/"Заведующий" roli biriktirilmagan bo'lsa ham employees.role_type
// apteka xodimiga tegishli bo'lsa (farmatsevt, bosh farmatsevt, stajyorlar,
// yordamchi) hisobotga kiradi. role_type payroll qatorida saqlanmaydi, xodim
// kartochkasidan JONLI olinadi.
//
// Yordamchining ikkala slug'i ham bor: bazada pharmacist_assistant saqlanadi,
// pharmacy_assistant esa kodda ishlatilgan eski nom.
const payrollRoleTypeSQL = `EXISTS (
       SELECT 1
       FROM employees er
       WHERE er.id = p.employee_id
         AND (er.role_type IN (
                 '` + domain.RoleTypePharmacist + `',
                 '` + domain.RoleTypeHeadPharmacist + `',
                 '` + domain.RoleTypeIntern + `',
                 '` + domain.RoleTypeHeadPharmacistIntern + `',
                 '` + domain.RoleTypePharmacistAssistant + `',
                 '` + domain.RoleTypePharmacyAssistant + `')
              OR LOWER(TRIM(COALESCE(er.role_type, ''))) = '` + domain.RoleTypePrivilegedEmployee + `'))`

// payrollIncludedRowSQL — hisobotga kiradigan payroll qatori (p = employee_payrolls):
// davomati bor (worked_hours > 0) YOKI face-id ishlamaydigan do'kondagi aktiv xodim.
//
// Face-id yo'q do'kon (masalan, Moxiniso) alohida belgilanmaydi: shu oyda do'konning
// BIRORTA ham xodimida davomat bo'lmasa, o'sha do'konning aktiv, franshiza
// bo'lmagan kompaniyadagi xodimlari nol soat bilan ko'rinadi. Face-id ishlaydigan
// do'konda smenaga chiqmagan xodim (ta'til, ketib qolgan) esa avvalgidek
// ro'yxatni nol qatorlar bilan to'ldirmaydi. Do'konsiz qator bu yo'ldan kirmaydi.
// Xodimlar va do'konlar ro'yxati AYNAN shu shartni ishlatadi.
//
// Imtiyozli xodim (privileged_employee) face-id o'tmaydi, shuning uchun
// davomatsiz ham kiradi — aktiv bo'lsa kifoya.
const payrollIncludedRowSQL = `
  (p.worked_hours > 0
   OR EXISTS (
       SELECT 1
       FROM employees ep
       WHERE ep.id = p.employee_id
         AND ep.status = '` + constants.GeneralStatusActive + `'
         AND ep.deleted_at IS NULL
         AND LOWER(TRIM(COALESCE(ep.role_type, ''))) = '` + domain.RoleTypePrivilegedEmployee + `')
   OR (p.store_id IS NOT NULL
       AND EXISTS (
           SELECT 1
           FROM employees ea
           JOIN companies ca ON ca.id = ea.company_id
           WHERE ea.id = p.employee_id
             AND ea.status = '` + constants.GeneralStatusActive + `'
             AND ea.deleted_at IS NULL
             AND ca.is_franchise = FALSE)
       AND NOT EXISTS (
           SELECT 1
           FROM employee_payrolls pw
           WHERE pw.store_id = p.store_id
             AND pw.year = p.year
             AND pw.month = p.month
             AND pw.worked_hours > 0)))`

// payrollOutOfWorkedHoursSQL — oylik normaga nisbatan filtr (p = employee_payrolls).
// NULL → filtrsiz, true → normadan ortiq ishlaganlar, false → normani
// to'ldirmaganlar. Xodimlar va do'konlar ro'yxati AYNAN shu shartni ishlatadi,
// shuning uchun do'kon summasi xodimlar ro'yxatini qo'shib chiqqanga teng.
const payrollOutOfWorkedHoursSQL = `
  AND (CAST(@out_of_worked_hours AS boolean) IS NULL
       OR (CAST(@out_of_worked_hours AS boolean)
           AND p.avg_monthly_hours < p.worked_hours)
       OR (NOT CAST(@out_of_worked_hours AS boolean)
           AND p.avg_monthly_hours > p.worked_hours))`

// payrollStatisticsQuery — hisobotning yig'ma ko'rsatkichlari.
//
// store_plan, store_sales va expected_plan do'kon darajasidagi qiymatlar bo'lib,
// do'konning har bir xodim qatorida takrorlanadi. Ularni filtered ustidan SUM
// qilsa, do'kondagi xodimlar soniga ko'payib ketardi — shuning uchun avval
// per_store'da do'kon bo'yicha bittaga tushiriladi, keyin qo'shiladi.
const payrollStatisticsQuery = `
WITH filtered AS (
    -- Ushlab qolishlar ro'yxatdagi kabi deduction_installments'dan jonli olinadi
    -- (payrollDeductionInstallmentsSQL): cron hali yozmagan shtraf/pereuchyot ham
    -- statistikada darhol ko'rinadi.
    SELECT p.*,
           COALESCE(r.term_amount, 0)    AS live_deduction_term_amount,
           COALESCE(r.recount_amount, 0) AS live_deduction_recount_amount,
           COALESCE(r.fine_amount, 0)    AS live_deduction_fine_amount
    FROM employee_payrolls p
    LEFT JOIN employees e ON e.id = p.employee_id` + payrollDeductionInstallmentsSQL + payrollSelectFilterSQL + `
),
per_store AS (
    SELECT store_id,
           MAX(store_plan_amount)    AS store_plan_amount,
           MAX(store_sales_amount)   AS store_sales_amount,
           MAX(expected_plan_amount) AS expected_plan_amount
    FROM filtered
    GROUP BY store_id
)
SELECT
    COUNT(*)::bigint                   AS total_employees_count,
    COUNT(DISTINCT f.store_id)::bigint AS total_stores_count,

    COALESCE(SUM(f.worked_hours), 0)      AS total_worked_hours,
    COALESCE(SUM(f.avg_monthly_hours), 0) AS total_avg_monthly_hours,

    COALESCE(SUM(f.salary_rate_amount), 0)   AS total_salary_rate_amount,
    COALESCE(SUM(f.actual_salary_amount), 0) AS total_actual_salary_amount,

    COALESCE((SELECT SUM(store_plan_amount)    FROM per_store), 0) AS total_store_plan_amount,
    COALESCE((SELECT SUM(store_sales_amount)   FROM per_store), 0) AS total_store_sales_amount,
    COALESCE((SELECT SUM(expected_plan_amount) FROM per_store), 0) AS total_expected_plan_amount,

    COALESCE(SUM(f.kpi_amount), 0)          AS total_kpi_amount,
    COALESCE(SUM(f.bonus_amount), 0)        AS total_bonus_amount,
    COALESCE(SUM(f.gross_salary_amount), 0) AS total_gross_salary_amount,

    COALESCE(SUM(f.advance_card_amount), 0) AS total_advance_card_amount,
    COALESCE(SUM(f.advance_cash_amount), 0) AS total_advance_cash_amount,

    COALESCE(SUM(f.live_deduction_term_amount), 0)    AS total_deduction_term_amount,
    COALESCE(SUM(f.live_deduction_recount_amount), 0) AS total_deduction_recount_amount,
    COALESCE(SUM(f.live_deduction_fine_amount), 0)    AS total_deduction_fine_amount,

    COALESCE(SUM(f.net_pay_amount), 0) AS total_net_pay_amount
FROM filtered f`

// storePayrollTotalsQuery — do'kon kesimidagi yig'indilar. store_plan_amount
// har bir xodim qatorida takrorlanadi (bitta store_target'dan keladi), shuning
// uchun SUM emas, MAX olinadi.
const storePayrollTotalsQuery = `
SELECT
    p.store_id                     AS store_id,
    -- Yig'indilarga kirgan xodimlar soni. employee_payrolls'da bir xodimga oyiga
    -- bitta qator (UNIQUE employee_id, year, month), shuning uchun qator soni =
    -- xodim soni. Quyidagi WHERE'dan o'tganlar sanaladi, ya'ni rol mos kelmagan
    -- va smenaga chiqmagan xodimlar bu songa kirmaydi.
    --
    -- Do'kondagi umumiy xodimlar soni esa paginateStores'da employees/stores
    -- jadvallaridan olinadi — cron hali qamramaganlar ham o'sha yerda sanaladi.
    COUNT(*)::int                  AS payroll_count,
    SUM(p.worked_hours)            AS worked_hours,
    -- Do'konning umumiy norma soati shtat bo'yicha: ish kunlari × kunlik smena
    -- default'i × stores.employee_count. Shtat kiritilmagan (0) bo'lsa — eski
    -- qoida: har bir xodimning oylik normasi qo'shiladi.
    -- Xodim qatoridagi avg_monthly_hours va actual_salary bunga TEGMAYDI.
    CASE WHEN COALESCE(s.employee_count, 0) > 0
         THEN MAX(p.month_work_days) * CAST(@work_day_hours AS numeric) * s.employee_count
         ELSE SUM(p.avg_monthly_hours)
    END                            AS avg_monthly_hours,
    SUM(p.salary_rate_amount)      AS salary_rate_amount,
    SUM(p.actual_salary_amount)    AS actual_salary_amount,
    SUM(p.individual_sales_amount) AS individual_sales_amount,
    MAX(p.store_plan_amount)       AS store_plan_amount,
    -- Do'kon savdosi ham har bir xodim qatorida takrorlanadi
    MAX(p.store_sales_amount)      AS store_sales_amount,
    SUM(p.kpi_amount)              AS kpi_amount,
    SUM(p.bonus_amount)            AS bonus_amount,
    SUM(p.gross_salary_amount)     AS gross_salary_amount,
    -- Oylik xarajati do'kon aylanmasining necha foizini yeyapti.
    -- store_sales_amount har bir xodim qatorida takrorlanadi, shuning uchun
    -- maxrajda SUM emas, MAX. Savdo 0 bo'lsa foiz ham 0 (bo'lishdan himoya).
    COALESCE(ROUND(
        SUM(p.gross_salary_amount) / NULLIF(MAX(p.store_sales_amount), 0) * 100
    , 2), 0)                       AS salary_percent,
    -- Karta va naqd avans bitta songa qo'shiladi: do'kon bo'yicha jami avans
    SUM(p.advance_card_amount + p.advance_cash_amount) AS advance_amount,
    -- Uchala ushlab qolish turi ham bitta songa: muddat, qayta hisob va jarima
    SUM(p.deduction_term_amount
      + p.deduction_recount_amount
      + p.deduction_fine_amount)   AS total_deduction,
    SUM(p.net_pay_amount)          AS net_pay_amount
FROM employee_payrolls p
JOIN stores s ON s.id = p.store_id
WHERE p.year = @year
  AND p.month = @month
  AND p.store_id = ANY(CAST(@store_ids AS uuid[]))
  -- GetEmployeePayrolls bilan bir xil doira: do'kon yig'indisi aynan xodimlar
  -- ro'yxatida ko'rinadigan qatorlardan chiqadi, shuning uchun ro'yxatni qo'lda
  -- qo'shib chiqqanda do'kon summasi bilan mos keladi.
  AND (p.role_names && CAST(@roles AS text[]) OR ` + payrollRoleTypeSQL + `)
  AND ` + payrollIncludedRowSQL + payrollOutOfWorkedHoursSQL + `
GROUP BY p.store_id, s.employee_count`

// storePayrollStatisticsQuery — do'konlar ro'yxatining yig'ma ko'rsatkichlari.
//
// Ikkita manba birlashtiriladi:
//
//	stores_f   — do'konlar va ulardagi xodimlar soni (paginateStores bilan bir xil
//	             filtr, lekin sahifasiz: filtrga mos BARCHA do'konlar)
//	payrolls_f — o'sha do'konlarning oylik qatorlari (storePayrollTotalsQuery
//	             bilan bir xil doira: rol mos va davomati bor xodimlar)
//
// store_plan va store_sales do'kon darajasidagi qiymatlar bo'lib, do'konning har
// bir xodim qatorida takrorlanadi. Ularni payrolls_f ustidan SUM qilsa,
// do'kondagi xodimlar soniga ko'payib ketardi — shuning uchun per_store'da
// avval do'kon bo'yicha bittaga tushiriladi.
const storePayrollStatisticsQuery = `
WITH stores_f AS (
    SELECT
        s.id,
        s.created_at,
        COALESCE(s.employee_count, 0) AS employee_count,
        (SELECT COUNT(*)
           FROM employees e
          WHERE e.store_id = s.id
            AND e.is_active = TRUE
            AND e.status = CAST(@status AS text)
            AND e.deleted_at IS NULL) AS active_employee_count
    FROM stores s
    LEFT JOIN companies c ON c.id = s.company_id
    WHERE s.deleted_at IS NULL
      AND s.is_active = TRUE
      AND COALESCE(c.is_franchise, false) = false
      AND (CAST(@company_id AS uuid) IS NULL OR s.company_id = CAST(@company_id AS uuid))
      AND (CAST(@store_id AS uuid)   IS NULL OR s.id         = CAST(@store_id AS uuid))
),
payrolls_f AS (
    SELECT p.*
    FROM employee_payrolls p
    WHERE p.year = @year
      AND p.month = @month
      AND p.store_id IN (SELECT id FROM stores_f)
      AND (p.role_names && CAST(@roles AS text[]) OR ` + payrollRoleTypeSQL + `)
      AND ` + payrollIncludedRowSQL + `
),
per_store AS (
    SELECT pf.store_id,
           MAX(pf.store_plan_amount)  AS store_plan_amount,
           MAX(pf.store_sales_amount) AS store_sales_amount,
           -- Do'kon norma soati — storePayrollTotalsQuery bilan bir xil qoida:
           -- shtat kiritilgan bo'lsa undan, aks holda xodimlar normasi yig'indisi.
           CASE WHEN sf.employee_count > 0
                THEN MAX(pf.month_work_days) * CAST(@work_day_hours AS numeric) * sf.employee_count
                ELSE SUM(pf.avg_monthly_hours)
           END AS avg_monthly_hours
    FROM payrolls_f pf
    JOIN stores_f sf ON sf.id = pf.store_id
    GROUP BY pf.store_id, sf.employee_count
)
SELECT
    -- davr oxirigacha (Toshkent vaqti bilan oy tugaguncha) ochilgan faol do'konlar
    (SELECT COUNT(*) FROM stores_f
      WHERE created_at < (make_date(@year, @month, 1) + interval '1 month') AT TIME ZONE 'Asia/Tashkent'
    )::bigint                                                           AS total_stores_count,
    COALESCE((SELECT SUM(employee_count) FROM stores_f), 0)::numeric    AS total_employee_count,
    COALESCE((SELECT SUM(active_employee_count) FROM stores_f), 0)::bigint AS total_active_store_employee_count,
    (SELECT COUNT(*) FROM payrolls_f)::bigint                           AS total_payroll_count,

    COALESCE(SUM(f.worked_hours), 0)      AS total_worked_hours,
    COALESCE((SELECT SUM(avg_monthly_hours) FROM per_store), 0) AS total_avg_monthly_hours,

    COALESCE(SUM(f.salary_rate_amount), 0)      AS total_salary_rate_amount,
    COALESCE(SUM(f.actual_salary_amount), 0)    AS total_actual_salary_amount,
    COALESCE(SUM(f.individual_sales_amount), 0) AS total_individual_sales_amount,

    COALESCE((SELECT SUM(store_plan_amount)  FROM per_store), 0) AS total_store_plan_amount,
    COALESCE((SELECT SUM(store_sales_amount) FROM per_store), 0) AS total_store_sales_amount,

    COALESCE(SUM(f.kpi_amount), 0)          AS total_kpi_amount,
    COALESCE(SUM(f.bonus_amount), 0)        AS total_bonus_amount,
    COALESCE(SUM(f.gross_salary_amount), 0) AS total_gross_salary_amount,

    COALESCE(ROUND(
        SUM(f.gross_salary_amount)
        / NULLIF((SELECT SUM(store_sales_amount) FROM per_store), 0) * 100
    , 2), 0) AS salary_percent,

    COALESCE(SUM(f.advance_card_amount + f.advance_cash_amount), 0) AS total_advance_amount,
    COALESCE(SUM(f.deduction_term_amount
               + f.deduction_recount_amount
               + f.deduction_fine_amount), 0)                       AS total_deduction_amount,

    COALESCE(SUM(f.net_pay_amount), 0) AS total_net_pay_amount
FROM payrolls_f f`
