package handler

import (
	"bytes"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"

	"github.com/gin-gonic/gin"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/update/dto"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/update/service"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/response"
)

type KnowledgeUpdateHandler struct {
	service *service.KnowledgeUpdateService
}

func NewKnowledgeUpdateHandler(svc *service.KnowledgeUpdateService) *KnowledgeUpdateHandler {
	return &KnowledgeUpdateHandler{service: svc}
}

func (h *KnowledgeUpdateHandler) RegisterRoutes(router gin.IRouter) {
	knowledge := router.Group("/knowledge")
	knowledge.PATCH("/:id", response.Wrap(h.updateOne))
	knowledge.PATCH("/batch", response.Wrap(h.updateBatch))
}

func (h *KnowledgeUpdateHandler) updateOne(c *gin.Context) error {
	id, err := dto.ParseUpdateID("knowledge", c.Param("id"))
	if err != nil {
		return err
	}

	contentType := c.GetHeader("Content-Type")
	mediaType, _, _ := mime.ParseMediaType(contentType)
	if mediaType != "multipart/form-data" {
		plan, err := dto.DecodeKnowledgeUpdate(id, c.Request.Body, false)
		if err != nil {
			return err
		}
		res, err := h.service.UpdateOne(c.Request.Context(), *plan, nil)
		if err != nil {
			return err
		}
		response.Success(c, res)
		return nil
	}

	const metadataLimit = 1 << 20
	maxFileBytes := h.service.MaxFileBytes()
	bodyLimit := int64(metadataLimit)
	if maxFileBytes > 0 {
		bodyLimit = maxFileBytes + metadataLimit
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, bodyLimit)
	form, err := c.Request.MultipartReader()
	if err != nil {
		return knowledgeDecodeError(apperr.CodeInvalidRequestBody, "", err)
	}

	var metaData []byte
	var hasMeta bool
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
			metaData = data
			hasMeta = true
			continue
		}

		if maxFileBytes <= 0 {
			return apperr.WithDetails(
				apperr.New(apperr.CodeServiceUnavailable, "未配置数据服务", nil),
				&dto.UpdateError{
					Stage: "begin", Outcome: "not_applied",
					Issues: []dto.UpdateIssue{{ObjectType: "knowledge", Path: "file", Reason: "未配置文档存储服务"}},
				},
			)
		}
		filename = part.FileName()
		if filename == "" {
			return knowledgeDecodeError(apperr.CodeMissingArgument, name, errors.New("缺少上传文件名"))
		}
		file, err = os.CreateTemp("", "icarus-mem-update-*")
		if err != nil {
			return knowledgeDecodeError(apperr.CodeDocumentStoreError, name, err)
		}
		if err := copyKnowledgeUpload(file, part, maxFileBytes); err != nil {
			return err
		}
		if _, err := file.Seek(0, io.SeekStart); err != nil {
			return knowledgeDecodeError(apperr.CodeDocumentStoreError, name, err)
		}
	}

	var metaReader io.Reader
	if hasMeta {
		metaReader = bytes.NewReader(metaData)
	}
	plan, err := dto.DecodeKnowledgeUpdate(id, metaReader, file != nil)
	if err != nil {
		return err
	}
	var uploaded *service.UploadedKnowledgeFile
	if file != nil {
		uploaded = &service.UploadedKnowledgeFile{Filename: filename, Content: file}
	}
	res, err := h.service.UpdateOne(c.Request.Context(), *plan, uploaded)
	if err != nil {
		return err
	}
	response.Success(c, res)
	return nil
}

func (h *KnowledgeUpdateHandler) updateBatch(c *gin.Context) error {
	plans, err := dto.DecodeKnowledgeBatchUpdate(c.Request.Body)
	if err != nil {
		return err
	}
	items, err := h.service.UpdateBatch(c.Request.Context(), plans)
	if err != nil {
		return err
	}
	response.Success(c, dto.KnowledgeBatchUpdateResponse{Items: items})
	return nil
}
