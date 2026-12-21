package handler

import (
	"errors"
	"fmt"
	"io"
	"math"
	"mime"
	"net/http"
	"os"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/create/dto"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/create/service"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/response"
)

type RecordKnowledgeHandler struct {
	service *service.RecordKnowledgeService
}

func NewRecordKnowledgeHandler(service *service.RecordKnowledgeService) *RecordKnowledgeHandler {
	return &RecordKnowledgeHandler{service: service}
}

func (h *RecordKnowledgeHandler) RegisterRoutes(router gin.IRouter) {
	router.POST("/records/knowledge", response.Wrap(h.create))
}

func (h *RecordKnowledgeHandler) create(c *gin.Context) error {
	if err := h.service.Available(); err != nil {
		return err
	}
	const metadataLimit = 1 << 20
	const multipartOverhead = 64 << 10
	maxFileBytes := h.service.MaxFileBytes()
	if maxFileBytes <= 0 {
		return knowledgeDecodeError(apperr.CodeDocumentStoreError, "metadata", apperr.ErrDocumentStore)
	}
	maxBodyBytes := int64(math.MaxInt64)
	if maxFileBytes <= (math.MaxInt64-metadataLimit-multipartOverhead)/int64(dto.MaxKnowledgeUploadItems) {
		maxBodyBytes = int64(dto.MaxKnowledgeUploadItems)*maxFileBytes + metadataLimit + multipartOverhead
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxBodyBytes)

	mediaType, _, err := mime.ParseMediaType(c.GetHeader("Content-Type"))
	if err != nil || mediaType != "multipart/form-data" {
		return knowledgeDecodeError(apperr.CodeInvalidRequestBody, "", errors.New("请求必须使用 multipart/form-data"))
	}
	form, err := c.Request.MultipartReader()
	if err != nil {
		return knowledgeDecodeError(apperr.CodeInvalidRequestBody, "", err)
	}

	var req *dto.RecordKnowledgeRequest
	hasMetadata := false
	files := make(map[string]service.UploadedKnowledgeFile)
	tempFiles := make([]*os.File, 0)
	defer func() {
		for _, f := range tempFiles {
			_ = f.Close()
			_ = os.Remove(f.Name())
		}
	}()

	for {
		part, partErr := form.NextPart()
		if errors.Is(partErr, io.EOF) {
			break
		}
		if partErr != nil {
			return knowledgeDecodeError(apperr.CodeInvalidRequestBody, "", partErr)
		}
		name := part.FormName()
		if strings.TrimSpace(name) == "" {
			return knowledgeDecodeError(apperr.CodeInvalidRequestBody, "", errors.New("存在空的表单字段名"))
		}
		if name == "metadata" {
			if hasMetadata {
				return knowledgeDecodeError(apperr.CodeInvalidRequestBody, "metadata", errors.New("metadata 字段重复"))
			}
			hasMetadata = true
			data, readErr := io.ReadAll(io.LimitReader(part, metadataLimit+1))
			if readErr != nil {
				return knowledgeDecodeError(apperr.CodeInvalidRequestBody, "metadata", readErr)
			}
			if len(data) > metadataLimit {
				return knowledgeDecodeError(apperr.CodeInvalidArgument, "metadata", apperr.ErrDocumentTooLarge)
			}
			decoded, decodeErr := dto.DecodeRecordKnowledgeRequest(data)
			if decodeErr != nil {
				return decodeErr
			}
			req = decoded
			continue
		}

		if _, dup := files[name]; dup {
			return knowledgeDecodeError(apperr.CodeInvalidRequestBody, name, fmt.Errorf("表单字段 %s 重复", name))
		}
		if len(files) >= dto.MaxKnowledgeUploadItems {
			return &apperr.Error{
				Code: apperr.CodeInvalidArgument, Message: "参数错误", Cause: apperr.ErrDocumentTooLarge,
				Details: &dto.CreateError{
					Stage: "decode", Outcome: "not_applied", Cause: apperr.ErrDocumentTooLarge,
					Issues: []dto.CreateIssue{{
						ObjectType: "knowledge", Path: "",
						Reason:     fmt.Sprintf("单次请求最多上传 %d 个文件", dto.MaxKnowledgeUploadItems),
						Suggestion: fmt.Sprintf("将文件数控制在 1..%d 之间", dto.MaxKnowledgeUploadItems),
					}},
				},
			}
		}

		filename := part.FileName()
		if strings.TrimSpace(filename) == "" {
			return knowledgeDecodeError(apperr.CodeMissingArgument, name, errors.New("缺少上传文件名"))
		}
		tmpFile, tmpErr := os.CreateTemp("", "icarus-mem-upload-*")
		if tmpErr != nil {
			return knowledgeDecodeError(apperr.CodeDocumentStoreError, name, tmpErr)
		}
		tempFiles = append(tempFiles, tmpFile)
		if copyErr := copyKnowledgeUploadField(tmpFile, part, maxFileBytes, name); copyErr != nil {
			return copyErr
		}
		if _, seekErr := tmpFile.Seek(0, io.SeekStart); seekErr != nil {
			return knowledgeDecodeError(apperr.CodeDocumentStoreError, name, seekErr)
		}
		files[name] = service.UploadedKnowledgeFile{
			FieldName: name,
			Filename:  filename,
			Content:   tmpFile,
		}
	}

	if !hasMetadata {
		return knowledgeDecodeError(apperr.CodeMissingArgument, "metadata", errors.New("缺少必要表单字段 metadata"))
	}

	result, err := h.service.CreateKnowledgeRecords(c.Request.Context(), *req, files)
	if err != nil {
		return err
	}
	response.Success(c, result)
	return nil
}
