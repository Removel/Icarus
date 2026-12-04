package handler

import (
	"bytes"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"

	"github.com/gin-gonic/gin"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/create/dto"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/create/service"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/response"
)

type KnowledgeCreateHandler struct {
	service *service.KnowledgeCreateService
}

func NewKnowledgeCreateHandler(service *service.KnowledgeCreateService) *KnowledgeCreateHandler {
	return &KnowledgeCreateHandler{service: service}
}

func (h *KnowledgeCreateHandler) RegisterRoutes(router gin.IRouter) {
	knowledge := router.Group("/knowledge")
	knowledge.POST("", response.Wrap(h.create))
}

func (h *KnowledgeCreateHandler) create(c *gin.Context) error {
	if err := h.service.Available(); err != nil {
		return err
	}
	const metadataLimit = 1 << 20
	maxFileBytes := h.service.MaxFileBytes()
	if maxFileBytes <= 0 {
		return knowledgeDecodeError(apperr.CodeDocumentStoreError, "file", apperr.ErrDocumentStore)
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxFileBytes+metadataLimit)
	mediaType, _, err := mime.ParseMediaType(c.GetHeader("Content-Type"))
	if err != nil || mediaType != "multipart/form-data" {
		return knowledgeDecodeError(apperr.CodeInvalidRequestBody, "", errors.New("请求必须使用 multipart/form-data"))
	}
	form, err := c.Request.MultipartReader()
	if err != nil {
		return knowledgeDecodeError(apperr.CodeInvalidRequestBody, "", err)
	}

	var request dto.KnowledgeCreateRequest
	var file *os.File
	var filename string
	seen := make(map[string]bool, 2)
	defer func() {
		if file != nil {
			_ = file.Close()
			_ = os.Remove(file.Name())
		}
	}()
	for {
		part, err := form.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return knowledgeDecodeError(apperr.CodeInvalidRequestBody, "", err)
		}
		name := part.FormName()
		if (name != "metadata" && name != "file") || seen[name] {
			return knowledgeDecodeError(apperr.CodeInvalidRequestBody, name, errors.New("存在未知或重复的表单字段"))
		}
		seen[name] = true
		if name == "metadata" {
			data, err := io.ReadAll(io.LimitReader(part, metadataLimit+1))
			if err != nil {
				return knowledgeDecodeError(apperr.CodeInvalidRequestBody, name, err)
			}
			if len(data) > metadataLimit {
				return knowledgeDecodeError(apperr.CodeInvalidArgument, name, apperr.ErrDocumentTooLarge)
			}
			if err := decodeCreateRequest(bytes.NewReader(data), &request); err != nil {
				code := apperr.CodeInvalidRequestBody
				if errors.Is(err, io.EOF) {
					code = apperr.CodeMissingArgument
				}
				return knowledgeDecodeError(code, name, err)
			}
			continue
		}

		filename = part.FileName()
		if filename == "" {
			return knowledgeDecodeError(apperr.CodeMissingArgument, name, errors.New("缺少上传文件名"))
		}
		// 两种 part 顺序都先暂存，完整校验表单后才允许服务产生副作用。
		file, err = os.CreateTemp("", "icarus-mem-upload-*")
		if err != nil {
			return knowledgeDecodeError(apperr.CodeDocumentStoreError, name, err)
		}
		if err := copyKnowledgeUpload(file, part, maxFileBytes); err != nil {
			return err
		}
	}
	for _, name := range []string{"metadata", "file"} {
		if !seen[name] {
			return knowledgeDecodeError(apperr.CodeMissingArgument, name, errors.New("缺少必要表单字段"))
		}
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return knowledgeDecodeError(apperr.CodeDocumentStoreError, "file", err)
	}
	result, err := h.service.CreateKnowledge(c.Request.Context(), request, filename, file)
	if err != nil {
		return err
	}
	response.Success(c, result)
	return nil
}
