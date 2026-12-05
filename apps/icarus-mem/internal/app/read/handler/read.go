// Package handler 提供面向记忆聚合读取、正文获取、浅召回与深搜索的 HTTP 接口。
package handler

import (
	"strconv"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/read/dto"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/read/service"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/response"
)

type ReadHandler struct {
	service *service.ReadService
}

func NewReadHandler(svc *service.ReadService) *ReadHandler {
	return &ReadHandler{service: svc}
}

func (h *ReadHandler) RegisterRoutes(router gin.IRouter) {
	router.POST("/memories/batch-get", response.Wrap(h.batchGet))
	router.GET("/knowledge/:id/content", response.Wrap(h.knowledgeContent))
}

func (h *ReadHandler) batchGet(c *gin.Context) error {
	req, err := dto.DecodeBatchGetRequest(c.Request.Body)
	if err != nil {
		return err
	}
	resp, err := h.service.BatchGet(c.Request.Context(), req)
	if err != nil {
		return err
	}
	response.Success(c, resp)
	return nil
}

func (h *ReadHandler) knowledgeContent(c *gin.Context) error {
	id, err := dto.ParseReadID("knowledge", c.Param("id"))
	if err != nil {
		return err
	}
	includeArchived := false
	if raw := c.Query("include_archived"); raw != "" {
		v, parseErr := strconv.ParseBool(raw)
		if parseErr != nil {
			return dto.InvalidArgError("knowledge", nil, "include_archived", "include_archived 必须是布尔值 (true/false)", "", gorm.ErrInvalidData)
		}
		includeArchived = v
	}
	resp, err := h.service.GetKnowledgeContent(c.Request.Context(), id, includeArchived)
	if err != nil {
		return err
	}
	response.Success(c, resp)
	return nil
}
