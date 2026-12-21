package v1

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/pharma-crm-backend/domain"
	"github.com/pharma-crm-backend/domain/constants"
)

type UploadHandler struct {
	*Handler
}

func (h *Handler) NewUploadHandler(r *gin.RouterGroup) {
	upload := &UploadHandler{h}
	upload.UploadRoutes(r)
}

func (h *UploadHandler) UploadRoutes(r *gin.RouterGroup) {
	upload := r.Group("/upload")
	{
		upload.POST("/file", h.Upload)
		upload.GET("/:filename", h.ServeFile)
		upload.GET("/excel/:xlsx", h.ServeExcelFile)
	}
}

const (
	uploadImageMaxSize    = int64(20 << 20)  // 20 MB
	uploadVideoMaxSize    = int64(1 << 30)   // 1 GB
	uploadDocumentMaxSize = int64(500 << 20) // 500 MB: taqdimot va materiallar
	// Token'siz so'rov body'si shu bilan cheklanadi (rasm + multipart sarlavhalari),
	// shunda autentifikatsiyasiz katta fayl diskka umuman yozilmaydi.
	uploadAnonymousBodyLimit = uploadImageMaxSize + (1 << 20)
)

var (
	uploadImageExts = map[string]bool{".jpg": true, ".jpeg": true, ".png": true}
	uploadVideoExts = map[string]bool{".mp4": true, ".webm": true, ".mov": true}
	// Brauzerda o'zida ochilishi mumkin bo'lgan turlar; qolgan hammasi
	// (materiallar: html, svg va h.k. ham) yuklab olish sifatida beriladi.
	uploadInlineExts = map[string]bool{
		".jpg": true, ".jpeg": true, ".png": true, ".gif": true, ".webp": true,
		".mp4": true, ".webm": true, ".mov": true, ".pdf": true,
	}
)

// Upload godoc
// @Summary Upload a file
// @Description Rasm (.jpg .jpeg .png, 20 MB gacha) — avvalgidek token'siz.
// @Description Обучение fayllari faqat SUPERADMIN token'i bilan: video (.mp4 .webm .mov, 1 GB gacha), taqdimot (.pdf .ppt .pptx) va materiallar (istalgan fayl), 500 MB gacha.
// @Description Javob data o'ramisiz: {"file_url", "file_name", "file_size"}.
// @Tags file upload
// @Security     BearerAuth
// @Accept multipart/form-data
// @Produce json
// @Param file formData file true "Fayl"
// @Success 200 {object} v1.Response
// @Failure 400 {object} v1.Response
// @Failure 401 {object} v1.Response
// @Failure 403 {object} v1.Response
// @Failure 413 {object} v1.Response
// @Failure 500 {object} v1.Response
// @Router /upload/file [post]
func (h *UploadHandler) Upload(c *gin.Context) {
	var (
		file domain.File
	)

	// Route public guruhda: token ixtiyoriy. Token'siz faqat rasm yuklanadi,
	// shuning uchun body fayl o'qilishidan OLDIN cheklanadi.
	isSuperAdmin := h.uploadTokenIsSuperAdmin(c)
	if !isSuperAdmin {
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, uploadAnonymousBodyLimit)
	}

	// Bind the file data
	err := c.ShouldBind(&file)
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			handleResponse(c, BadRequest, "File size exceeds the maximum limit of 20 MB")
			return
		}
		h.log.Error("Failed to bind file: ", err)
		handleResponse(c, BadRequest, "Failed to bind file")
		return
	}

	ext := strings.ToLower(filepath.Ext(file.File.Filename))

	switch {
	case uploadImageExts[ext]:
		if file.File.Size > uploadImageMaxSize {
			handleResponse(c, BadRequest, "File size exceeds the maximum limit of 20 MB")
			return
		}
	case !isSuperAdmin:
		// Rasm bo'lmagan fayllar faqat Обучение uchun (SUPERADMIN).
		handleResponse(c, UnprocessableEntity, "Invalid file type. Only .jpg, .jpeg, and .png files are allowed.")
		return
	case uploadVideoExts[ext]:
		if file.File.Size > uploadVideoMaxSize {
			handleResponse(c, BadRequest, "Video hajmi 1 GB dan oshmasligi kerak")
			return
		}
	default:
		if file.File.Size > uploadDocumentMaxSize {
			handleResponse(c, BadRequest, "Fayl hajmi 500 MB dan oshmasligi kerak")
			return
		}
	}

	// Generate a new filename using UUID
	newFilename := uuid.New().String() + ext

	// Define the save path (adjust the directory as needed)
	savePath := filepath.Join("./app/uploads", newFilename)

	// Save the file
	err = c.SaveUploadedFile(file.File, savePath)
	if err != nil {
		h.log.Warn("Failed to save file: %v", err.Error())
		handleResponse(c, InternalError, "Failed to save file")
		return
	}

	// Return the file URL in the response
	c.JSON(http.StatusOK, gin.H{
		"file_url":  newFilename,
		"file_name": newFilename,
		"file_size": file.File.Size,
	})
}

// uploadTokenIsSuperAdmin — Authorization header'dagi token yaroqli va egasi
// SUPERADMIN'mi. Token yo'q yoki yaroqsiz bo'lsa false (rasm yuklash token'siz
// ishlashda davom etadi).
func (h *UploadHandler) uploadTokenIsSuperAdmin(c *gin.Context) bool {
	tokenString := strings.TrimPrefix(c.GetHeader("Authorization"), "Bearer ")
	if tokenString == "" {
		return false
	}
	claims, err := h.JwtHandler.ExtractClaims(tokenString, h.cfg.Secret.SecretKey)
	if err != nil {
		return false
	}
	role, _ := claims["role"].(string)
	return role == constants.RoleSuperAdmin
}

// ServeFile godoc
// @Summary Serve a file
// @Description Serve a file by its filename
// @Tags file upload
// @Produce octet/stream
// @Param filename path string true "File name"
// @Success 200 {file} file "File content"
// @Router /upload/{filename} [get]
func (h *UploadHandler) ServeFile(c *gin.Context) {
	// Get the filename from the query or route parameter
	filename := c.Param("filename")
	if filename == "" {
		h.log.Warn("Filename not provided: %v", filename)
		handleResponse(c, BadRequest, "Filename not provided")
		return
	}

	// Construct the full file path
	filePath := filepath.Join("./app/uploads", filename)

	// Check if the file exists
	if _, err := os.Stat(filePath); os.IsNotExist(err) {
		h.log.Warn("File not found: %v", err.Error())
		handleResponse(c, NotFound, "File not found")
		return
	}

	// Materiallar istalgan turda bo'lishi mumkin (html, svg...). Ular saytimiz
	// domenida sahifa bo'lib ochilmasligi uchun faqat rasm/video/pdf inline
	// beriladi, qolgani yuklab olinadi. <img>/<video> bu header'ga qaramaydi.
	c.Header("X-Content-Type-Options", "nosniff")
	if !uploadInlineExts[strings.ToLower(filepath.Ext(filename))] {
		c.Header("Content-Disposition", "attachment")
	}

	// Serve the file (http.ServeFile: Range qo'llanadi — videoni o'tkazib ko'rish mumkin)
	c.File(filePath)
}

// ServeFile godoc
// @Summary Serve a file
// @Description Serve a file by its filename
// @Tags file upload
// @Produce octet/stream
// @Param xlsx path string true "File name"
// @Success 200 {file} file "File content"
// @Router /upload/excel/{xlsx} [get]
func (h *UploadHandler) ServeExcelFile(c *gin.Context) {
	xlsx := c.Param("xlsx")
	if xlsx == "" {
		h.log.Warn("Filename not provided: %v", xlsx)
		handleResponse(c, BadRequest, "Filename not provided")
		return
	}

	filePath := filepath.Join("./uploads", xlsx)

	file, err := os.Open(filePath)
	if err != nil {
		if os.IsNotExist(err) {
			h.log.Warn("File not found: %v", err.Error())
			handleResponse(c, NotFound, "File not found")
			return
		}
		h.log.Error("Error opening file: %v", err)
		handleResponse(c, InternalError, "Could not open file")
		return
	}
	defer file.Close()

	// Set the headers
	c.Header("Content-Description", "File Transfer")
	c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=%s", xlsx))
	c.Header("Content-Type", "application/octet-stream")

	// Stream the file to the client
	if _, err := io.Copy(c.Writer, file); err != nil {
		h.log.Error("Error writing file to response: %v", err)
		handleResponse(c, InternalError, "Could not send file")
		return
	}

	// Remove the file after sending
	if err := os.Remove(filePath); err != nil {
		h.log.Error("Error deleting file after send: %v", err)
	}
}
