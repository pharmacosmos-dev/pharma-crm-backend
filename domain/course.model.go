package domain

import (
	"database/sql/driver"
	"encoding/json"
	"errors"
	"time"
)

// Обучение → Курсы. Kontrakt: frontend'ning education-api.md hujjati.
// Tuzilma: kurs → modul (ixtiyoriy) → dars → test savollari → variantlar.

// Dars kontent bloklari turlari.
const (
	LessonBlockVideo        = "video"
	LessonBlockPresentation = "presentation"
	LessonBlockText         = "text"
	LessonBlockMaterials    = "materials"
	LessonBlockTest         = "test"

	LessonDefaultPassingScore = 70
)

// LessonBlockTypes — ruxsat etilgan bloklar, yangi darsdagi standart tartibda.
var LessonBlockTypes = []string{
	LessonBlockVideo,
	LessonBlockPresentation,
	LessonBlockText,
	LessonBlockMaterials,
	LessonBlockTest,
}

// region DB rows

type Course struct {
	Id          string     `json:"id" gorm:"column:id;primaryKey"`
	Title       string     `json:"title" gorm:"column:title"`
	Description string     `json:"description" gorm:"column:description"`
	Category    string     `json:"category" gorm:"column:category"`
	SortOrder   int        `json:"sort_order" gorm:"column:sort_order"`
	CoverUrl    *string    `json:"cover_url" gorm:"column:cover_url"`
	IsPublished bool       `json:"is_published" gorm:"column:is_published"`
	CreatedAt   *time.Time `json:"-" gorm:"column:created_at"`
	UpdatedAt   *time.Time `json:"-" gorm:"column:updated_at"`
}

func (Course) TableName() string { return "courses" }

type CourseModule struct {
	Id        string     `json:"id" gorm:"column:id;primaryKey"`
	CourseId  string     `json:"course_id" gorm:"column:course_id"`
	Title     string     `json:"title" gorm:"column:title"`
	SortOrder int        `json:"sort_order" gorm:"column:sort_order"`
	CreatedAt *time.Time `json:"-" gorm:"column:created_at"`
	UpdatedAt *time.Time `json:"-" gorm:"column:updated_at"`
}

func (CourseModule) TableName() string { return "course_modules" }

type Lesson struct {
	Id            string              `gorm:"column:id;primaryKey"`
	CourseId      string              `gorm:"column:course_id"`
	ModuleId      *string             `gorm:"column:module_id"`
	Title         string              `gorm:"column:title"`
	Description   string              `gorm:"column:description"`
	PassingScore  int                 `gorm:"column:passing_score"`
	IsRequired    bool                `gorm:"column:is_required"`
	ContentBlocks LessonContentBlocks `gorm:"column:content_blocks;type:jsonb"`
	Video         *LessonFile         `gorm:"column:video;type:jsonb"`
	Presentation  *LessonFile         `gorm:"column:presentation;type:jsonb"`
	Materials     LessonFiles         `gorm:"column:materials;type:jsonb"`
	TextContent   string              `gorm:"column:text_content"`
	SortOrder     int                 `gorm:"column:sort_order"`
	CreatedAt     *time.Time          `gorm:"column:created_at"`
	UpdatedAt     *time.Time          `gorm:"column:updated_at"`
}

func (Lesson) TableName() string { return "lessons" }

type LessonQuestion struct {
	Id        string     `gorm:"column:id;primaryKey"`
	LessonId  string     `gorm:"column:lesson_id"`
	Text      string     `gorm:"column:text"`
	SortOrder int        `gorm:"column:sort_order"`
	CreatedAt *time.Time `gorm:"column:created_at"`
	UpdatedAt *time.Time `gorm:"column:updated_at"`
}

func (LessonQuestion) TableName() string { return "lesson_questions" }

type LessonQuestionOption struct {
	Id         string     `gorm:"column:id;primaryKey"`
	QuestionId string     `gorm:"column:question_id"`
	Text       string     `gorm:"column:text"`
	IsCorrect  bool       `gorm:"column:is_correct"`
	SortOrder  int        `gorm:"column:sort_order"`
	CreatedAt  *time.Time `gorm:"column:created_at"`
	UpdatedAt  *time.Time `gorm:"column:updated_at"`
}

func (LessonQuestionOption) TableName() string { return "lesson_question_options" }

// region JSONB types

// LessonContentBlock — dars bloki; massiv tartibi o'quvchiga ko'rsatish tartibi.
type LessonContentBlock struct {
	Type      string `json:"type"`
	IsEnabled bool   `json:"is_enabled"`
}

type LessonContentBlocks []LessonContentBlock

func (b LessonContentBlocks) Value() (driver.Value, error) {
	if b == nil {
		b = LessonContentBlocks{}
	}
	return jsonbValue(b)
}

func (b *LessonContentBlocks) Scan(value any) error { return jsonbScan(value, b) }

// LessonFile — /v1/upload/file orqali yuklangan fayl.
type LessonFile struct {
	Url  string `json:"url"`
	Name string `json:"name"`
	Size int64  `json:"size"`
}

func (f LessonFile) Value() (driver.Value, error) { return jsonbValue(f) }

func (f *LessonFile) Scan(value any) error { return jsonbScan(value, f) }

type LessonFiles []LessonFile

func (f LessonFiles) Value() (driver.Value, error) {
	if f == nil {
		f = LessonFiles{}
	}
	return jsonbValue(f)
}

func (f *LessonFiles) Scan(value any) error { return jsonbScan(value, f) }

func jsonbValue(v any) (driver.Value, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return string(b), nil
}

func jsonbScan(value any, dst any) error {
	switch v := value.(type) {
	case nil:
		return nil
	case []byte:
		return json.Unmarshal(v, dst)
	case string:
		return json.Unmarshal([]byte(v), dst)
	default:
		return errors.New("jsonb: unsupported scan type")
	}
}

// region Responses

// CourseItem — GET /course/list elementi va POST/PUT /course javobi.
type CourseItem struct {
	Id           string  `json:"id" gorm:"column:id"`
	Title        string  `json:"title" gorm:"column:title"`
	Description  string  `json:"description" gorm:"column:description"`
	Category     string  `json:"category" gorm:"column:category"`
	SortOrder    int     `json:"sort_order" gorm:"column:sort_order"`
	CoverUrl     *string `json:"cover_url" gorm:"column:cover_url"`
	IsPublished  bool    `json:"is_published" gorm:"column:is_published"`
	LessonsCount int     `json:"lessons_count" gorm:"column:lessons_count"`
}

// CourseStats — o'quvchilar moduli hali yo'q, hozircha nollar.
type CourseStats struct {
	AssignedCount  int     `json:"assigned_count"`
	CompletedCount int     `json:"completed_count"`
	AvgScore       float64 `json:"avg_score"`
}

type LessonStats struct {
	ViewsCount int     `json:"views_count"`
	AvgScore   float64 `json:"avg_score"`
}

type CourseModuleItem struct {
	Id    string `json:"id"`
	Title string `json:"title"`
}

type CourseLessonItem struct {
	Id             string      `json:"id" gorm:"column:id"`
	ModuleId       *string     `json:"module_id" gorm:"column:module_id"`
	Title          string      `json:"title" gorm:"column:title"`
	PassingScore   int         `json:"passing_score" gorm:"column:passing_score"`
	QuestionsCount int         `json:"questions_count" gorm:"column:questions_count"`
	Stats          LessonStats `json:"stats" gorm:"-"`
}

// CourseDetail — GET /course/{id}.
type CourseDetail struct {
	CourseItem
	Stats   CourseStats        `json:"stats"`
	Modules []CourseModuleItem `json:"modules"`
	Lessons []CourseLessonItem `json:"lessons"`
}

type LessonQuestionOptionItem struct {
	Id        string `json:"id"`
	Text      string `json:"text"`
	IsCorrect bool   `json:"is_correct"`
}

type LessonQuestionItem struct {
	Id      string                     `json:"id"`
	Text    string                     `json:"text"`
	Options []LessonQuestionOptionItem `json:"options"`
}

// LessonDetail — GET /lesson/{id}.
type LessonDetail struct {
	Id            string               `json:"id"`
	CourseId      string               `json:"course_id"`
	CourseTitle   string               `json:"course_title"`
	ModuleId      *string              `json:"module_id"`
	Title         string               `json:"title"`
	Description   string               `json:"description"`
	PassingScore  int                  `json:"passing_score"`
	IsRequired    bool                 `json:"is_required"`
	ContentBlocks LessonContentBlocks  `json:"content_blocks"`
	Video         *LessonFile          `json:"video"`
	Presentation  *LessonFile          `json:"presentation"`
	Materials     LessonFiles          `json:"materials"`
	TextContent   string               `json:"text_content"`
	Questions     []LessonQuestionItem `json:"questions"`
}

// region Requests

// CourseRequest — POST /course va PUT /course/{id} (PUT butun obyektni almashtiradi).
type CourseRequest struct {
	Title       string  `json:"title" binding:"required"`
	Description string  `json:"description"`
	Category    string  `json:"category"`
	SortOrder   int     `json:"sort_order"`
	CoverUrl    *string `json:"cover_url"`
	IsPublished bool    `json:"is_published"`
}

type CourseModuleCreateRequest struct {
	CourseId string `json:"course_id" binding:"required"`
	Title    string `json:"title" binding:"required"`
}

type CourseModuleUpdateRequest struct {
	Title string `json:"title" binding:"required"`
}

type LessonCreateRequest struct {
	CourseId string  `json:"course_id" binding:"required"`
	ModuleId *string `json:"module_id"`
	Title    string  `json:"title" binding:"required"`
}

type LessonQuestionOptionInput struct {
	Id        string `json:"id"`
	Text      string `json:"text"`
	IsCorrect bool   `json:"is_correct"`
}

type LessonQuestionInput struct {
	Id      string                      `json:"id"`
	Text    string                      `json:"text"`
	Options []LessonQuestionOptionInput `json:"options"`
}

// LessonUpdateRequest — PUT /lesson/{id}: dars butunlay almashtiriladi.
// questions/options: id bor — yangilanadi, yo'q — yaratiladi, bazada bor-u
// body'da yo'q — o'chiriladi.
type LessonUpdateRequest struct {
	Id            string                `json:"id"`
	ModuleId      *string               `json:"module_id"`
	Title         string                `json:"title" binding:"required"`
	Description   string                `json:"description"`
	PassingScore  *int                  `json:"passing_score" binding:"required"`
	IsRequired    bool                  `json:"is_required"`
	ContentBlocks LessonContentBlocks   `json:"content_blocks"`
	Video         *LessonFile           `json:"video"`
	Presentation  *LessonFile           `json:"presentation"`
	Materials     LessonFiles           `json:"materials"`
	TextContent   string                `json:"text_content"`
	Questions     []LessonQuestionInput `json:"questions"`
}

// LessonReorderRequest — PUT /lesson/reorder: guruhdagi BARCHA darslar yangi tartibda.
type LessonReorderRequest struct {
	CourseId  string   `json:"course_id" binding:"required"`
	ModuleId  *string  `json:"module_id"`
	LessonIds []string `json:"lesson_ids" binding:"required"`
}

type CourseQueryParams struct {
	Limit  int `form:"limit"`
	Offset int `form:"offset"`
}
