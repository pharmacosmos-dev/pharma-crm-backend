package services

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/pharma-crm-backend/domain"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Обучение → Курсы. Kontrakt: frontend'ning education-api.md hujjati.
//
// Tartib qoidalari:
//   - kurslar: sort_order (qo'lda beriladi), keyin yaratilgan vaqti;
//   - modullar: kurs ichida yaratilish tartibida (sort_order = oxirgi + 1);
//   - darslar: guruh (course_id + module_id, NULL — modulsiz) ichida sort_order.
//     Yangi dars guruh oxiriga qo'shiladi, PUT /lesson/reorder guruhni qayta
//     raqamlaydi, modul o'chirilsa uning darslari modulsiz guruh oxiriga o'tadi.

// region Courses

const courseItemSelect = `
    c.id, c.title, c.description, c.category, c.sort_order, c.cover_url, c.is_published,
    (SELECT COUNT(*) FROM lessons l WHERE l.course_id = c.id) AS lessons_count`

// GetCourses — kurslar ro'yxati (yashirinlari ham).
func (s *Services) GetCourses(
	ctx context.Context, params *domain.CourseQueryParams,
) ([]domain.CourseItem, int64, error) {
	var totalCount int64
	if err := s.db.WithContext(ctx).Model(&domain.Course{}).Count(&totalCount).Error; err != nil {
		s.log.Errorf("course: could not count: %v", err)
		return nil, 0, domain.InternalServerError
	}

	items := []domain.CourseItem{}
	err := s.db.WithContext(ctx).
		Table("courses c").
		Select(courseItemSelect).
		Order("c.sort_order, c.created_at, c.id").
		Limit(params.Limit).
		Offset(params.Offset).
		Scan(&items).Error
	if err != nil {
		s.log.Errorf("course: could not get list: %v", err)
		return nil, 0, domain.InternalServerError
	}

	return items, totalCount, nil
}

// GetCourse — kurs modullari, darslari va (hozircha nol) statistikasi bilan.
func (s *Services) GetCourse(ctx context.Context, id string) (*domain.CourseDetail, error) {
	item, err := s.getCourseItem(ctx, id)
	if err != nil {
		return nil, err
	}

	var modules []domain.CourseModule
	err = s.db.WithContext(ctx).
		Where("course_id = ?", id).
		Order("sort_order, created_at, id").
		Find(&modules).Error
	if err != nil {
		s.log.Errorf("course: could not get modules: %v", err)
		return nil, domain.InternalServerError
	}

	// Modulsiz darslar birinchi, keyin modullar tartibida; guruh ichida sort_order.
	lessons := []domain.CourseLessonItem{}
	err = s.db.WithContext(ctx).
		Table("lessons l").
		Select(`l.id, l.module_id, l.title, l.passing_score,
		        (SELECT COUNT(*) FROM lesson_questions q WHERE q.lesson_id = l.id) AS questions_count`).
		Joins("LEFT JOIN course_modules m ON m.id = l.module_id").
		Where("l.course_id = ?", id).
		Order("m.sort_order NULLS FIRST, m.created_at, m.id, l.sort_order, l.created_at, l.id").
		Scan(&lessons).Error
	if err != nil {
		s.log.Errorf("course: could not get lessons: %v", err)
		return nil, domain.InternalServerError
	}

	detail := domain.CourseDetail{
		CourseItem: *item,
		Modules:    make([]domain.CourseModuleItem, 0, len(modules)),
		Lessons:    lessons,
	}
	for _, m := range modules {
		detail.Modules = append(detail.Modules, domain.CourseModuleItem{Id: m.Id, Title: m.Title})
	}
	return &detail, nil
}

func (s *Services) CreateCourse(ctx context.Context, req *domain.CourseRequest) (*domain.CourseItem, error) {
	title, err := requiredText(req.Title, "title")
	if err != nil {
		return nil, err
	}

	course := domain.Course{
		Id:          uuid.New().String(),
		Title:       title,
		Description: req.Description,
		Category:    strings.TrimSpace(req.Category),
		SortOrder:   req.SortOrder,
		CoverUrl:    emptyToNil(req.CoverUrl),
		IsPublished: req.IsPublished,
	}
	if err := s.db.WithContext(ctx).Create(&course).Error; err != nil {
		s.log.Errorf("course: could not create: %v", err)
		return nil, domain.InternalServerError
	}

	return s.getCourseItem(ctx, course.Id)
}

// UpdateCourse — butun obyektni almashtiradi (yoqish/yashirish ham shu yerda).
func (s *Services) UpdateCourse(ctx context.Context, id string, req *domain.CourseRequest) (*domain.CourseItem, error) {
	title, err := requiredText(req.Title, "title")
	if err != nil {
		return nil, err
	}

	result := s.db.WithContext(ctx).
		Model(&domain.Course{}).
		Where("id = ?", id).
		Updates(map[string]any{
			"title":        title,
			"description":  req.Description,
			"category":     strings.TrimSpace(req.Category),
			"sort_order":   req.SortOrder,
			"cover_url":    emptyToNil(req.CoverUrl),
			"is_published": req.IsPublished,
			"updated_at":   time.Now(),
		})
	if result.Error != nil {
		s.log.Errorf("course: could not update: %v", result.Error)
		return nil, domain.InternalServerError
	}
	if result.RowsAffected == 0 {
		return nil, domain.ResourceNotFoundError
	}

	return s.getCourseItem(ctx, id)
}

// DeleteCourse — kursni modul, dars va savollari bilan o'chiradi (FK CASCADE).
func (s *Services) DeleteCourse(ctx context.Context, id string) error {
	result := s.db.WithContext(ctx).Delete(&domain.Course{}, "id = ?", id)
	if result.Error != nil {
		s.log.Errorf("course: could not delete: %v", result.Error)
		return domain.InternalServerError
	}
	if result.RowsAffected == 0 {
		return domain.ResourceNotFoundError
	}
	return nil
}

func (s *Services) getCourseItem(ctx context.Context, id string) (*domain.CourseItem, error) {
	var items []domain.CourseItem
	err := s.db.WithContext(ctx).
		Table("courses c").
		Select(courseItemSelect).
		Where("c.id = ?", id).
		Scan(&items).Error
	if err != nil {
		s.log.Errorf("course: could not get %s: %v", id, err)
		return nil, domain.InternalServerError
	}
	if len(items) == 0 {
		return nil, domain.ResourceNotFoundError
	}
	return &items[0], nil
}

// region Modules

func (s *Services) CreateCourseModule(
	ctx context.Context, req *domain.CourseModuleCreateRequest,
) (*domain.CourseModule, error) {
	title, err := requiredText(req.Title, "title")
	if err != nil {
		return nil, err
	}
	if uuid.Validate(req.CourseId) != nil {
		return nil, badRequest("course_id noto'g'ri")
	}

	module := domain.CourseModule{
		Id:       uuid.New().String(),
		CourseId: req.CourseId,
		Title:    title,
	}

	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Kurs qatori qulflanadi: parallel yaratishda sort_order takrorlanmasin.
		if err := lockCourse(tx, req.CourseId); err != nil {
			return err
		}
		err := tx.Model(&domain.CourseModule{}).
			Where("course_id = ?", req.CourseId).
			Select("COALESCE(MAX(sort_order), 0) + 1").
			Scan(&module.SortOrder).Error
		if err != nil {
			return err
		}
		return tx.Create(&module).Error
	})
	if err != nil {
		return nil, s.courseError("create module", err)
	}

	return &module, nil
}

func (s *Services) UpdateCourseModule(
	ctx context.Context, id string, req *domain.CourseModuleUpdateRequest,
) (*domain.CourseModule, error) {
	title, err := requiredText(req.Title, "title")
	if err != nil {
		return nil, err
	}

	result := s.db.WithContext(ctx).
		Model(&domain.CourseModule{}).
		Where("id = ?", id).
		Updates(map[string]any{"title": title, "updated_at": time.Now()})
	if result.Error != nil {
		s.log.Errorf("course: could not update module: %v", result.Error)
		return nil, domain.InternalServerError
	}
	if result.RowsAffected == 0 {
		return nil, domain.ResourceNotFoundError
	}

	var module domain.CourseModule
	if err := s.db.WithContext(ctx).Take(&module, "id = ?", id).Error; err != nil {
		s.log.Errorf("course: could not read back module: %v", err)
		return nil, domain.InternalServerError
	}
	return &module, nil
}

// DeleteCourseModule — modulni o'chiradi. Darslari o'chirilmaydi: ular
// o'z tartibini saqlagan holda modulsiz guruh oxiriga o'tadi.
func (s *Services) DeleteCourseModule(ctx context.Context, id string) error {
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var module domain.CourseModule
		if err := tx.Take(&module, "id = ?", id).Error; err != nil {
			return err
		}
		if err := lockCourse(tx, module.CourseId); err != nil {
			return err
		}

		err := tx.Exec(`
			WITH base AS (
			    SELECT COALESCE(MAX(sort_order), 0) AS n
			    FROM lessons
			    WHERE course_id = ? AND module_id IS NULL
			), moved AS (
			    SELECT id, ROW_NUMBER() OVER (ORDER BY sort_order, created_at, id) AS rn
			    FROM lessons
			    WHERE module_id = ?
			)
			UPDATE lessons l
			SET module_id = NULL,
			    sort_order = base.n + moved.rn,
			    updated_at = NOW()
			FROM moved, base
			WHERE l.id = moved.id`, module.CourseId, id).Error
		if err != nil {
			return err
		}

		return tx.Delete(&domain.CourseModule{}, "id = ?", id).Error
	})
	if err != nil {
		return s.courseError("delete module", err)
	}
	return nil
}

// region Lessons

// GetLesson — darsning to'liq ma'lumoti savollari bilan.
func (s *Services) GetLesson(ctx context.Context, id string) (*domain.LessonDetail, error) {
	var lesson domain.Lesson
	if err := s.db.WithContext(ctx).Take(&lesson, "id = ?", id).Error; err != nil {
		return nil, s.courseError("get lesson", err)
	}

	var courseTitle string
	err := s.db.WithContext(ctx).
		Model(&domain.Course{}).
		Where("id = ?", lesson.CourseId).
		Select("title").
		Scan(&courseTitle).Error
	if err != nil {
		s.log.Errorf("course: could not get course title: %v", err)
		return nil, domain.InternalServerError
	}

	var questions []domain.LessonQuestion
	err = s.db.WithContext(ctx).
		Where("lesson_id = ?", id).
		Order("sort_order, created_at, id").
		Find(&questions).Error
	if err != nil {
		s.log.Errorf("course: could not get questions: %v", err)
		return nil, domain.InternalServerError
	}

	var options []domain.LessonQuestionOption
	err = s.db.WithContext(ctx).
		Table("lesson_question_options o").
		Select("o.*").
		Joins("JOIN lesson_questions q ON q.id = o.question_id").
		Where("q.lesson_id = ?", id).
		Order("o.sort_order, o.created_at, o.id").
		Scan(&options).Error
	if err != nil {
		s.log.Errorf("course: could not get options: %v", err)
		return nil, domain.InternalServerError
	}

	optionsByQuestion := map[string][]domain.LessonQuestionOptionItem{}
	for _, o := range options {
		optionsByQuestion[o.QuestionId] = append(optionsByQuestion[o.QuestionId],
			domain.LessonQuestionOptionItem{Id: o.Id, Text: o.Text, IsCorrect: o.IsCorrect})
	}

	items := make([]domain.LessonQuestionItem, 0, len(questions))
	for _, q := range questions {
		opts := optionsByQuestion[q.Id]
		if opts == nil {
			opts = []domain.LessonQuestionOptionItem{}
		}
		items = append(items, domain.LessonQuestionItem{Id: q.Id, Text: q.Text, Options: opts})
	}

	materials := lesson.Materials
	if materials == nil {
		materials = domain.LessonFiles{}
	}
	blocks := lesson.ContentBlocks
	if blocks == nil {
		blocks = domain.LessonContentBlocks{}
	}

	return &domain.LessonDetail{
		Id:            lesson.Id,
		CourseId:      lesson.CourseId,
		CourseTitle:   courseTitle,
		ModuleId:      lesson.ModuleId,
		Title:         lesson.Title,
		Description:   lesson.Description,
		PassingScore:  lesson.PassingScore,
		IsRequired:    lesson.IsRequired,
		ContentBlocks: blocks,
		Video:         nonEmptyFile(lesson.Video),
		Presentation:  nonEmptyFile(lesson.Presentation),
		Materials:     materials,
		TextContent:   lesson.TextContent,
		Questions:     items,
	}, nil
}

// CreateLesson — guruh oxiriga standart qiymatlar bilan dars qo'shadi.
func (s *Services) CreateLesson(ctx context.Context, req *domain.LessonCreateRequest) (*domain.LessonDetail, error) {
	title, err := requiredText(req.Title, "title")
	if err != nil {
		return nil, err
	}
	if uuid.Validate(req.CourseId) != nil {
		return nil, badRequest("course_id noto'g'ri")
	}
	moduleId := emptyToNil(req.ModuleId)

	blocks := make(domain.LessonContentBlocks, 0, len(domain.LessonBlockTypes))
	for _, t := range domain.LessonBlockTypes {
		blocks = append(blocks, domain.LessonContentBlock{Type: t, IsEnabled: true})
	}

	lesson := domain.Lesson{
		Id:            uuid.New().String(),
		CourseId:      req.CourseId,
		ModuleId:      moduleId,
		Title:         title,
		PassingScore:  domain.LessonDefaultPassingScore,
		IsRequired:    true,
		ContentBlocks: blocks,
		Materials:     domain.LessonFiles{},
	}

	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockCourse(tx, req.CourseId); err != nil {
			return err
		}
		if err := checkModuleInCourse(tx, moduleId, req.CourseId); err != nil {
			return err
		}
		next, err := nextLessonSortOrder(tx, req.CourseId, moduleId)
		if err != nil {
			return err
		}
		lesson.SortOrder = next
		return tx.Create(&lesson).Error
	})
	if err != nil {
		return nil, s.courseError("create lesson", err)
	}

	return s.GetLesson(ctx, lesson.Id)
}

// UpdateLesson — darsni butunlay almashtiradi, savollar va variantlar id
// bo'yicha sinxronlanadi.
func (s *Services) UpdateLesson(
	ctx context.Context, id string, req *domain.LessonUpdateRequest,
) (*domain.LessonDetail, error) {
	if req.Id != "" && req.Id != id {
		return nil, badRequest("body'dagi id yo'ldagi id bilan mos emas")
	}
	title, err := requiredText(req.Title, "title")
	if err != nil {
		return nil, err
	}
	if *req.PassingScore < 0 || *req.PassingScore > 100 {
		return nil, badRequest("passing_score 0 dan 100 gacha bo'lishi kerak")
	}
	blocks, err := normalizeContentBlocks(req.ContentBlocks)
	if err != nil {
		return nil, err
	}
	if err := validateLessonFiles(req.Video, req.Presentation, req.Materials); err != nil {
		return nil, err
	}
	if err := validateLessonQuestions(req.Questions); err != nil {
		return nil, err
	}
	moduleId := emptyToNil(req.ModuleId)
	materials := req.Materials
	if materials == nil {
		materials = domain.LessonFiles{}
	}

	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var lesson domain.Lesson
		if err := tx.Take(&lesson, "id = ?", id).Error; err != nil {
			return err
		}
		if err := lockCourse(tx, lesson.CourseId); err != nil {
			return err
		}

		sortOrder := lesson.SortOrder
		if !sameModule(lesson.ModuleId, moduleId) {
			if err := checkModuleInCourse(tx, moduleId, lesson.CourseId); err != nil {
				return err
			}
			next, err := nextLessonSortOrder(tx, lesson.CourseId, moduleId)
			if err != nil {
				return err
			}
			sortOrder = next
		}

		err := tx.Model(&domain.Lesson{}).
			Where("id = ?", id).
			Updates(map[string]any{
				"module_id":      moduleId,
				"title":          title,
				"description":    req.Description,
				"passing_score":  *req.PassingScore,
				"is_required":    req.IsRequired,
				"content_blocks": blocks,
				"video":          fileOrNull(req.Video),
				"presentation":   fileOrNull(req.Presentation),
				"materials":      materials,
				"text_content":   req.TextContent,
				"sort_order":     sortOrder,
				"updated_at":     time.Now(),
			}).Error
		if err != nil {
			return err
		}

		return syncLessonQuestions(tx, id, req.Questions)
	})
	if err != nil {
		return nil, s.courseError("update lesson", err)
	}

	return s.GetLesson(ctx, id)
}

func (s *Services) DeleteLesson(ctx context.Context, id string) error {
	result := s.db.WithContext(ctx).Delete(&domain.Lesson{}, "id = ?", id)
	if result.Error != nil {
		s.log.Errorf("course: could not delete lesson: %v", result.Error)
		return domain.InternalServerError
	}
	if result.RowsAffected == 0 {
		return domain.ResourceNotFoundError
	}
	return nil
}

// ReorderLessons — guruhdagi darslarni lesson_ids tartibida qayta raqamlaydi.
// lesson_ids guruhdagi darslar bilan aynan bir xil to'plam bo'lishi shart.
func (s *Services) ReorderLessons(ctx context.Context, req *domain.LessonReorderRequest) error {
	if uuid.Validate(req.CourseId) != nil {
		return badRequest("course_id noto'g'ri")
	}
	moduleId := emptyToNil(req.ModuleId)

	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockCourse(tx, req.CourseId); err != nil {
			return err
		}
		if err := checkModuleInCourse(tx, moduleId, req.CourseId); err != nil {
			return err
		}

		var current []string
		err := lessonGroup(tx, req.CourseId, moduleId).
			Model(&domain.Lesson{}).
			Pluck("id", &current).Error
		if err != nil {
			return err
		}

		if !sameIdSet(current, req.LessonIds) {
			return badRequest("lesson_ids guruhdagi barcha darslarni aynan bir martadan o'z ichiga olishi kerak")
		}

		for i, lessonId := range req.LessonIds {
			err := tx.Model(&domain.Lesson{}).
				Where("id = ?", lessonId).
				Updates(map[string]any{"sort_order": i + 1, "updated_at": time.Now()}).Error
			if err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return s.courseError("reorder lessons", err)
	}
	return nil
}

// region Lesson helpers

// syncLessonQuestions — body'dagi savollar/variantlarni bazaga moslaydi:
// id bor — yangilanadi, yo'q — yaratiladi, body'da yo'qlari o'chiriladi.
// Massiv tartibi sort_order bo'lib saqlanadi.
func syncLessonQuestions(tx *gorm.DB, lessonId string, questions []domain.LessonQuestionInput) error {
	var existingQuestionIds []string
	err := tx.Model(&domain.LessonQuestion{}).
		Where("lesson_id = ?", lessonId).
		Pluck("id", &existingQuestionIds).Error
	if err != nil {
		return err
	}
	existingQuestions := toSet(existingQuestionIds)

	var existingOptions []domain.LessonQuestionOption
	err = tx.Table("lesson_question_options o").
		Select("o.id, o.question_id").
		Joins("JOIN lesson_questions q ON q.id = o.question_id").
		Where("q.lesson_id = ?", lessonId).
		Scan(&existingOptions).Error
	if err != nil {
		return err
	}
	optionQuestion := map[string]string{}
	for _, o := range existingOptions {
		optionQuestion[o.Id] = o.QuestionId
	}

	now := time.Now()
	keptQuestions := make([]string, 0, len(questions))

	for qi, q := range questions {
		questionId := q.Id
		if questionId != "" {
			if !existingQuestions[questionId] {
				return badRequest(fmt.Sprintf("questions[%d].id bu darsga tegishli emas", qi))
			}
			err := tx.Model(&domain.LessonQuestion{}).
				Where("id = ?", questionId).
				Updates(map[string]any{
					"text":       strings.TrimSpace(q.Text),
					"sort_order": qi + 1,
					"updated_at": now,
				}).Error
			if err != nil {
				return err
			}
		} else {
			questionId = uuid.New().String()
			err := tx.Create(&domain.LessonQuestion{
				Id:        questionId,
				LessonId:  lessonId,
				Text:      strings.TrimSpace(q.Text),
				SortOrder: qi + 1,
			}).Error
			if err != nil {
				return err
			}
		}
		keptQuestions = append(keptQuestions, questionId)

		keptOptions := make([]string, 0, len(q.Options))
		for oi, o := range q.Options {
			optionId := o.Id
			if optionId != "" {
				if optionQuestion[optionId] != questionId {
					return badRequest(fmt.Sprintf("questions[%d].options[%d].id bu savolga tegishli emas", qi, oi))
				}
				err := tx.Model(&domain.LessonQuestionOption{}).
					Where("id = ?", optionId).
					Updates(map[string]any{
						"text":       strings.TrimSpace(o.Text),
						"is_correct": o.IsCorrect,
						"sort_order": oi + 1,
						"updated_at": now,
					}).Error
				if err != nil {
					return err
				}
			} else {
				optionId = uuid.New().String()
				err := tx.Create(&domain.LessonQuestionOption{
					Id:         optionId,
					QuestionId: questionId,
					Text:       strings.TrimSpace(o.Text),
					IsCorrect:  o.IsCorrect,
					SortOrder:  oi + 1,
				}).Error
				if err != nil {
					return err
				}
			}
			keptOptions = append(keptOptions, optionId)
		}

		// Shu savolning body'da qolmagan variantlari.
		err := tx.Where("question_id = ? AND id NOT IN ?", questionId, keptOptions).
			Delete(&domain.LessonQuestionOption{}).Error
		if err != nil {
			return err
		}
	}

	// Body'da qolmagan savollar (variantlari CASCADE bilan).
	del := tx.Where("lesson_id = ?", lessonId)
	if len(keptQuestions) > 0 {
		del = del.Where("id NOT IN ?", keptQuestions)
	}
	return del.Delete(&domain.LessonQuestion{}).Error
}

// lockCourse — kurs qatorini FOR UPDATE bilan qulflaydi (tartib raqamlari
// parallel so'rovlarda takrorlanmasligi uchun). Kurs yo'q bo'lsa 404.
func lockCourse(tx *gorm.DB, courseId string) error {
	var ids []string
	err := tx.Model(&domain.Course{}).
		Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("id = ?", courseId).
		Pluck("id", &ids).Error
	if err != nil {
		return err
	}
	if len(ids) == 0 {
		return domain.ResourceNotFoundError
	}
	return nil
}

// checkModuleInCourse — module_id berilgan bo'lsa, u shu kursniki bo'lishi shart.
func checkModuleInCourse(tx *gorm.DB, moduleId *string, courseId string) error {
	if moduleId == nil {
		return nil
	}
	if uuid.Validate(*moduleId) != nil {
		return badRequest("module_id noto'g'ri")
	}
	var count int64
	err := tx.Model(&domain.CourseModule{}).
		Where("id = ? AND course_id = ?", *moduleId, courseId).
		Count(&count).Error
	if err != nil {
		return err
	}
	if count == 0 {
		return badRequest("module_id bu kursga tegishli emas")
	}
	return nil
}

func lessonGroup(tx *gorm.DB, courseId string, moduleId *string) *gorm.DB {
	q := tx.Where("course_id = ?", courseId)
	if moduleId == nil {
		return q.Where("module_id IS NULL")
	}
	return q.Where("module_id = ?", *moduleId)
}

func nextLessonSortOrder(tx *gorm.DB, courseId string, moduleId *string) (int, error) {
	var next int
	err := lessonGroup(tx, courseId, moduleId).
		Model(&domain.Lesson{}).
		Select("COALESCE(MAX(sort_order), 0) + 1").
		Scan(&next).Error
	return next, err
}

// normalizeContentBlocks — turlari ma'lum va takrorlanmas bo'lishi kerak.
// Yuborilmasa (null) hamma blok yoqilgan standart ro'yxat olinadi.
func normalizeContentBlocks(blocks domain.LessonContentBlocks) (domain.LessonContentBlocks, error) {
	if blocks == nil {
		out := make(domain.LessonContentBlocks, 0, len(domain.LessonBlockTypes))
		for _, t := range domain.LessonBlockTypes {
			out = append(out, domain.LessonContentBlock{Type: t, IsEnabled: true})
		}
		return out, nil
	}

	known := toSet(domain.LessonBlockTypes)
	seen := map[string]bool{}
	for i, b := range blocks {
		if !known[b.Type] {
			return nil, badRequest(fmt.Sprintf("content_blocks[%d].type noma'lum: %q", i, b.Type))
		}
		if seen[b.Type] {
			return nil, badRequest(fmt.Sprintf("content_blocks[%d].type takrorlangan: %q", i, b.Type))
		}
		seen[b.Type] = true
	}
	return blocks, nil
}

func validateLessonFiles(video, presentation *domain.LessonFile, materials domain.LessonFiles) error {
	if video != nil && strings.TrimSpace(video.Url) == "" {
		return badRequest("video.url bo'sh bo'lmasligi kerak")
	}
	if presentation != nil && strings.TrimSpace(presentation.Url) == "" {
		return badRequest("presentation.url bo'sh bo'lmasligi kerak")
	}
	for i, m := range materials {
		if strings.TrimSpace(m.Url) == "" {
			return badRequest(fmt.Sprintf("materials[%d].url bo'sh bo'lmasligi kerak", i))
		}
	}
	return nil
}

// validateLessonQuestions — matn bo'sh emas, kamida 2 variant, aynan bitta to'g'ri.
func validateLessonQuestions(questions []domain.LessonQuestionInput) error {
	seenQuestions := map[string]bool{}
	seenOptions := map[string]bool{}

	for qi, q := range questions {
		if strings.TrimSpace(q.Text) == "" {
			return badRequest(fmt.Sprintf("questions[%d].text bo'sh bo'lmasligi kerak", qi))
		}
		if q.Id != "" {
			if uuid.Validate(q.Id) != nil || seenQuestions[q.Id] {
				return badRequest(fmt.Sprintf("questions[%d].id noto'g'ri yoki takrorlangan", qi))
			}
			seenQuestions[q.Id] = true
		}
		if len(q.Options) < 2 {
			return badRequest(fmt.Sprintf("questions[%d]: kamida 2 ta variant bo'lishi kerak", qi))
		}

		correct := 0
		for oi, o := range q.Options {
			if strings.TrimSpace(o.Text) == "" {
				return badRequest(fmt.Sprintf("questions[%d].options[%d].text bo'sh bo'lmasligi kerak", qi, oi))
			}
			if o.Id != "" {
				if uuid.Validate(o.Id) != nil || seenOptions[o.Id] {
					return badRequest(fmt.Sprintf("questions[%d].options[%d].id noto'g'ri yoki takrorlangan", qi, oi))
				}
				seenOptions[o.Id] = true
			}
			if o.IsCorrect {
				correct++
			}
		}
		if correct != 1 {
			return badRequest(fmt.Sprintf("questions[%d]: aynan bitta to'g'ri variant bo'lishi kerak", qi))
		}
	}
	return nil
}

// region Common helpers

// courseError — tranzaksiya xatosini javob xatosiga aylantiradi.
func (s *Services) courseError(action string, err error) error {
	var domainErr *domain.Error
	if errors.As(err, &domainErr) {
		return domainErr
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return domain.ResourceNotFoundError
	}
	s.log.Errorf("course: could not %s: %v", action, err)
	return domain.InternalServerError
}

func badRequest(message string) error {
	return domain.NewError(http.StatusBadRequest, message)
}

func requiredText(value, field string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", badRequest(field + " majburiy")
	}
	return value, nil
}

// emptyToNil — null yoki "" → nil (cover_url, module_id uchun).
func emptyToNil(value *string) *string {
	if value == nil || strings.TrimSpace(*value) == "" {
		return nil
	}
	v := strings.TrimSpace(*value)
	return &v
}

func sameModule(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// fileOrNull — Updates map'ida nil *LessonFile JSON "null" emas, SQL NULL bo'lishi uchun.
func fileOrNull(file *domain.LessonFile) any {
	if file == nil {
		return gorm.Expr("NULL")
	}
	return *file
}

// nonEmptyFile — NULL ustun ba'zan bo'sh struct bo'lib scan qilinadi; javobda null bo'lsin.
func nonEmptyFile(file *domain.LessonFile) *domain.LessonFile {
	if file == nil || file.Url == "" {
		return nil
	}
	return file
}

func sameIdSet(current, requested []string) bool {
	if len(current) != len(requested) {
		return false
	}
	want := toSet(current)
	seen := map[string]bool{}
	for _, id := range requested {
		if !want[id] || seen[id] {
			return false
		}
		seen[id] = true
	}
	return true
}

func toSet(values []string) map[string]bool {
	set := make(map[string]bool, len(values))
	for _, v := range values {
		set[v] = true
	}
	return set
}
