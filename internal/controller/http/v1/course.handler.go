package v1

import (
	"context"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/pharma-crm-backend/domain"
	"github.com/pharma-crm-backend/domain/constants"
	"github.com/pharma-crm-backend/pkg/utils"
)

// CourseHandler — Обучение → Курсы (kurslar, modullar, darslar).
// Bo'lim hozircha faqat SUPERADMIN uchun. Fayllar (muqova, video, taqdimot,
// materiallar) POST /v1/upload/file orqali yuklanadi.
type CourseHandler struct {
	*Handler
}

func (h *Handler) NewCourseHandler(r *gin.RouterGroup) {
	course := &CourseHandler{h}
	course.CourseRoutes(r)
}

func (h *CourseHandler) CourseRoutes(r *gin.RouterGroup) {
	course := r.Group("/course")
	{
		course.GET("/list", h.ListCourses)
		course.GET("/:id", h.GetCourse)
		course.POST("", h.CreateCourse)
		course.PUT("/:id", h.UpdateCourse)
		course.DELETE("/:id", h.DeleteCourse)
	}

	module := r.Group("/course-module")
	{
		module.POST("", h.CreateModule)
		module.PUT("/:id", h.UpdateModule)
		module.DELETE("/:id", h.DeleteModule)
	}

	lesson := r.Group("/lesson")
	{
		// reorder /:id dan oldin: aks holda "reorder" id deb o'qiladi.
		lesson.PUT("/reorder", h.ReorderLessons)
		lesson.GET("/:id", h.GetLesson)
		lesson.POST("", h.CreateLesson)
		lesson.PUT("/:id", h.UpdateLesson)
		lesson.DELETE("/:id", h.DeleteLesson)
	}
}

// requireSuperAdmin — token egasi SUPERADMIN bo'lmasa 401/403 yozadi va false qaytaradi.
func (h *CourseHandler) requireSuperAdmin(c *gin.Context) bool {
	user := h.service.GetSignedUser(c)
	if user.UserId == "" {
		handleServiceResponse(c, nil, domain.UnauthorizedError)
		return false
	}
	if user.Role != constants.RoleSuperAdmin {
		handleServiceResponse(c, nil, domain.ForbiddinError)
		return false
	}
	return true
}

// pathId — :id ni UUID sifatida tekshiradi, noto'g'ri bo'lsa 400 yozadi.
func pathId(c *gin.Context) (string, bool) {
	id := c.Param("id")
	if uuid.Validate(id) != nil {
		handleResponse(c, BadRequest, "Invalid id")
		return "", false
	}
	return id, true
}

// region Courses

// ListCourses godoc
// @Summary      List courses
// @Description  Kurslar ro'yxati (yashirinlari ham). Saralash: sort_order o'sish bo'yicha, keyin yaratilgan vaqti.
// @Tags         course
// @Security     BearerAuth
// @Produce      json
// @Param        limit   query  int  false  "Limit"
// @Param        offset  query  int  false  "Offset"
// @Success      200  {object}  v1.Response{data=[]domain.CourseItem}
// @Failure      401  {object}  v1.Response
// @Failure      403  {object}  v1.Response
// @Failure      500  {object}  v1.Response
// @Router       /course/list [get]
func (h *CourseHandler) ListCourses(c *gin.Context) {
	if !h.requireSuperAdmin(c) {
		return
	}

	var params domain.CourseQueryParams
	if err := c.ShouldBindQuery(&params); err != nil {
		handleServiceResponse(c, nil, domain.InvalidQueryError)
		return
	}
	params.Limit, params.Offset = defaultLimitOffset(params.Limit, params.Offset)

	ctx, cancel := context.WithTimeout(context.Background(), constants.DefaultContextTimeout)
	defer cancel()

	res, totalCount, err := h.service.GetCourses(ctx, &params)
	if err != nil {
		handleServiceResponse(c, nil, err)
		return
	}

	handleResponse(c, OK, utils.ListResponse(res, totalCount, params.Limit, params.Offset))
}

// GetCourse godoc
// @Summary      Get course
// @Description  Kurs modullari va darslari bilan. Modulsiz darslar (module_id: null) birinchi, keyin modullar tartibida.
// @Description  stats — o'quvchilar moduli hali yo'q, hozircha nollar.
// @Tags         course
// @Security     BearerAuth
// @Produce      json
// @Param        id  path  string  true  "Course id"
// @Success      200  {object}  v1.Response{data=domain.CourseDetail}
// @Failure      400  {object}  v1.Response
// @Failure      403  {object}  v1.Response
// @Failure      404  {object}  v1.Response
// @Failure      500  {object}  v1.Response
// @Router       /course/{id} [get]
func (h *CourseHandler) GetCourse(c *gin.Context) {
	if !h.requireSuperAdmin(c) {
		return
	}
	id, ok := pathId(c)
	if !ok {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), constants.DefaultContextTimeout)
	defer cancel()

	res, err := h.service.GetCourse(ctx, id)
	handleServiceResponse(c, res, err)
}

// CreateCourse godoc
// @Summary      Create course
// @Description  title majburiy. cover_url — POST /v1/upload/file javobidagi fayl.
// @Tags         course
// @Security     BearerAuth
// @Accept       json
// @Produce      json
// @Param        input  body  domain.CourseRequest  true  "Kurs"
// @Success      201  {object}  v1.Response{data=domain.CourseItem}
// @Failure      400  {object}  v1.Response
// @Failure      403  {object}  v1.Response
// @Failure      500  {object}  v1.Response
// @Router       /course [post]
func (h *CourseHandler) CreateCourse(c *gin.Context) {
	if !h.requireSuperAdmin(c) {
		return
	}

	var body domain.CourseRequest
	if err := c.ShouldBindJSON(&body); err != nil {
		handleResponse(c, BadRequest, err.Error())
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), constants.DefaultContextTimeout)
	defer cancel()

	res, err := h.service.CreateCourse(ctx, &body)
	if err != nil {
		handleServiceResponse(c, nil, err)
		return
	}
	handleResponse(c, CREATED, res)
}

// UpdateCourse godoc
// @Summary      Update course
// @Description  Butun obyektni almashtiradi (yoqish/yashirish ham shu yerda: is_published).
// @Tags         course
// @Security     BearerAuth
// @Accept       json
// @Produce      json
// @Param        id     path  string                true  "Course id"
// @Param        input  body  domain.CourseRequest  true  "Kurs"
// @Success      200  {object}  v1.Response{data=domain.CourseItem}
// @Failure      400  {object}  v1.Response
// @Failure      403  {object}  v1.Response
// @Failure      404  {object}  v1.Response
// @Failure      500  {object}  v1.Response
// @Router       /course/{id} [put]
func (h *CourseHandler) UpdateCourse(c *gin.Context) {
	if !h.requireSuperAdmin(c) {
		return
	}
	id, ok := pathId(c)
	if !ok {
		return
	}

	var body domain.CourseRequest
	if err := c.ShouldBindJSON(&body); err != nil {
		handleResponse(c, BadRequest, err.Error())
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), constants.DefaultContextTimeout)
	defer cancel()

	res, err := h.service.UpdateCourse(ctx, id, &body)
	handleServiceResponse(c, res, err)
}

// DeleteCourse godoc
// @Summary      Delete course
// @Description  Kursni modullari, darslari va test savollari bilan o'chiradi.
// @Tags         course
// @Security     BearerAuth
// @Produce      json
// @Param        id  path  string  true  "Course id"
// @Success      200  {object}  v1.Response
// @Failure      400  {object}  v1.Response
// @Failure      403  {object}  v1.Response
// @Failure      404  {object}  v1.Response
// @Failure      500  {object}  v1.Response
// @Router       /course/{id} [delete]
func (h *CourseHandler) DeleteCourse(c *gin.Context) {
	if !h.requireSuperAdmin(c) {
		return
	}
	id, ok := pathId(c)
	if !ok {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), constants.DefaultContextTimeout)
	defer cancel()

	if err := h.service.DeleteCourse(ctx, id); err != nil {
		handleServiceResponse(c, nil, err)
		return
	}
	handleResponse(c, OK, "DELETED")
}

// region Modules

// CreateModule godoc
// @Summary      Create course module
// @Description  Modul kurs oxiriga qo'shiladi.
// @Tags         course
// @Security     BearerAuth
// @Accept       json
// @Produce      json
// @Param        input  body  domain.CourseModuleCreateRequest  true  "Modul"
// @Success      201  {object}  v1.Response{data=domain.CourseModule}
// @Failure      400  {object}  v1.Response
// @Failure      403  {object}  v1.Response
// @Failure      404  {object}  v1.Response
// @Failure      500  {object}  v1.Response
// @Router       /course-module [post]
func (h *CourseHandler) CreateModule(c *gin.Context) {
	if !h.requireSuperAdmin(c) {
		return
	}

	var body domain.CourseModuleCreateRequest
	if err := c.ShouldBindJSON(&body); err != nil {
		handleResponse(c, BadRequest, err.Error())
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), constants.DefaultContextTimeout)
	defer cancel()

	res, err := h.service.CreateCourseModule(ctx, &body)
	if err != nil {
		handleServiceResponse(c, nil, err)
		return
	}
	handleResponse(c, CREATED, res)
}

// UpdateModule godoc
// @Summary      Rename course module
// @Tags         course
// @Security     BearerAuth
// @Accept       json
// @Produce      json
// @Param        id     path  string                            true  "Module id"
// @Param        input  body  domain.CourseModuleUpdateRequest  true  "Yangi nom"
// @Success      200  {object}  v1.Response{data=domain.CourseModule}
// @Failure      400  {object}  v1.Response
// @Failure      403  {object}  v1.Response
// @Failure      404  {object}  v1.Response
// @Failure      500  {object}  v1.Response
// @Router       /course-module/{id} [put]
func (h *CourseHandler) UpdateModule(c *gin.Context) {
	if !h.requireSuperAdmin(c) {
		return
	}
	id, ok := pathId(c)
	if !ok {
		return
	}

	var body domain.CourseModuleUpdateRequest
	if err := c.ShouldBindJSON(&body); err != nil {
		handleResponse(c, BadRequest, err.Error())
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), constants.DefaultContextTimeout)
	defer cancel()

	res, err := h.service.UpdateCourseModule(ctx, id, &body)
	handleServiceResponse(c, res, err)
}

// DeleteModule godoc
// @Summary      Delete course module
// @Description  Modulni o'chiradi. Darslari o'chirilmaydi: module_id null bo'lib, modulsiz darslar oxiriga o'tadi.
// @Tags         course
// @Security     BearerAuth
// @Produce      json
// @Param        id  path  string  true  "Module id"
// @Success      200  {object}  v1.Response
// @Failure      400  {object}  v1.Response
// @Failure      403  {object}  v1.Response
// @Failure      404  {object}  v1.Response
// @Failure      500  {object}  v1.Response
// @Router       /course-module/{id} [delete]
func (h *CourseHandler) DeleteModule(c *gin.Context) {
	if !h.requireSuperAdmin(c) {
		return
	}
	id, ok := pathId(c)
	if !ok {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), constants.DefaultContextTimeout)
	defer cancel()

	if err := h.service.DeleteCourseModule(ctx, id); err != nil {
		handleServiceResponse(c, nil, err)
		return
	}
	handleResponse(c, OK, "DELETED")
}

// region Lessons

// GetLesson godoc
// @Summary      Get lesson
// @Description  Darsning to'liq ma'lumoti: kontent bloklari, fayllar, matn va test savollari.
// @Tags         course
// @Security     BearerAuth
// @Produce      json
// @Param        id  path  string  true  "Lesson id"
// @Success      200  {object}  v1.Response{data=domain.LessonDetail}
// @Failure      400  {object}  v1.Response
// @Failure      403  {object}  v1.Response
// @Failure      404  {object}  v1.Response
// @Failure      500  {object}  v1.Response
// @Router       /lesson/{id} [get]
func (h *CourseHandler) GetLesson(c *gin.Context) {
	if !h.requireSuperAdmin(c) {
		return
	}
	id, ok := pathId(c)
	if !ok {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), constants.DefaultContextTimeout)
	defer cancel()

	res, err := h.service.GetLesson(ctx, id)
	handleServiceResponse(c, res, err)
}

// CreateLesson godoc
// @Summary      Create lesson
// @Description  Dars guruhi (modul yoki modulsiz) oxiriga qo'shiladi. Standart: passing_score 70, is_required true, hamma bloklar yoqilgan.
// @Tags         course
// @Security     BearerAuth
// @Accept       json
// @Produce      json
// @Param        input  body  domain.LessonCreateRequest  true  "Dars"
// @Success      201  {object}  v1.Response{data=domain.LessonDetail}
// @Failure      400  {object}  v1.Response
// @Failure      403  {object}  v1.Response
// @Failure      404  {object}  v1.Response
// @Failure      500  {object}  v1.Response
// @Router       /lesson [post]
func (h *CourseHandler) CreateLesson(c *gin.Context) {
	if !h.requireSuperAdmin(c) {
		return
	}

	var body domain.LessonCreateRequest
	if err := c.ShouldBindJSON(&body); err != nil {
		handleResponse(c, BadRequest, err.Error())
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), constants.DefaultContextTimeout)
	defer cancel()

	res, err := h.service.CreateLesson(ctx, &body)
	if err != nil {
		handleServiceResponse(c, nil, err)
		return
	}
	handleResponse(c, CREATED, res)
}

// UpdateLesson godoc
// @Summary      Update lesson
// @Description  Darsni butunlay almashtiradi. questions/options: id bor — yangilanadi, yo'q — yaratiladi, body'da yo'qlari o'chiriladi; massiv tartibi saqlanadi.
// @Description  Har savolda kamida 2 variant va aynan bitta is_correct: true. passing_score 0–100.
// @Description  module_id o'zgarsa dars yangi guruh oxiriga o'tadi.
// @Tags         course
// @Security     BearerAuth
// @Accept       json
// @Produce      json
// @Param        id     path  string                      true  "Lesson id"
// @Param        input  body  domain.LessonUpdateRequest  true  "Dars"
// @Success      200  {object}  v1.Response{data=domain.LessonDetail}
// @Failure      400  {object}  v1.Response
// @Failure      403  {object}  v1.Response
// @Failure      404  {object}  v1.Response
// @Failure      500  {object}  v1.Response
// @Router       /lesson/{id} [put]
func (h *CourseHandler) UpdateLesson(c *gin.Context) {
	if !h.requireSuperAdmin(c) {
		return
	}
	id, ok := pathId(c)
	if !ok {
		return
	}

	var body domain.LessonUpdateRequest
	if err := c.ShouldBindJSON(&body); err != nil {
		handleResponse(c, BadRequest, err.Error())
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), constants.DefaultContextTimeout)
	defer cancel()

	res, err := h.service.UpdateLesson(ctx, id, &body)
	handleServiceResponse(c, res, err)
}

// DeleteLesson godoc
// @Summary      Delete lesson
// @Tags         course
// @Security     BearerAuth
// @Produce      json
// @Param        id  path  string  true  "Lesson id"
// @Success      200  {object}  v1.Response
// @Failure      400  {object}  v1.Response
// @Failure      403  {object}  v1.Response
// @Failure      404  {object}  v1.Response
// @Failure      500  {object}  v1.Response
// @Router       /lesson/{id} [delete]
func (h *CourseHandler) DeleteLesson(c *gin.Context) {
	if !h.requireSuperAdmin(c) {
		return
	}
	id, ok := pathId(c)
	if !ok {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), constants.DefaultContextTimeout)
	defer cancel()

	if err := h.service.DeleteLesson(ctx, id); err != nil {
		handleServiceResponse(c, nil, err)
		return
	}
	handleResponse(c, OK, "DELETED")
}

// ReorderLessons godoc
// @Summary      Reorder lessons
// @Description  lesson_ids — guruhdagi (course_id + module_id, null — modulsiz) BARCHA darslar yangi tartibda.
// @Tags         course
// @Security     BearerAuth
// @Accept       json
// @Produce      json
// @Param        input  body  domain.LessonReorderRequest  true  "Yangi tartib"
// @Success      200  {object}  v1.Response
// @Failure      400  {object}  v1.Response
// @Failure      403  {object}  v1.Response
// @Failure      404  {object}  v1.Response
// @Failure      500  {object}  v1.Response
// @Router       /lesson/reorder [put]
func (h *CourseHandler) ReorderLessons(c *gin.Context) {
	if !h.requireSuperAdmin(c) {
		return
	}

	var body domain.LessonReorderRequest
	if err := c.ShouldBindJSON(&body); err != nil {
		handleResponse(c, BadRequest, err.Error())
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), constants.DefaultContextTimeout)
	defer cancel()

	if err := h.service.ReorderLessons(ctx, &body); err != nil {
		handleServiceResponse(c, nil, err)
		return
	}
	handleResponse(c, OK, "UPDATED")
}
