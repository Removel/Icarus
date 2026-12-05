// Package handler 提供面向记忆、主题和关系的删除 HTTP 接口。
package handler

import (
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/delete/dto"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/delete/service"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/response"
)

type MemoryDeleteHandler struct {
	service *service.MemoryDeleteService
}

func NewMemoryDeleteHandler(svc *service.MemoryDeleteService) *MemoryDeleteHandler {
	return &MemoryDeleteHandler{service: svc}
}

func (h *MemoryDeleteHandler) RegisterRoutes(router gin.IRouter) {
	memories := router.Group("/memories")
	memories.DELETE("/:id", response.Wrap(h.softDeleteOne))
	memories.DELETE("/batch", response.Wrap(h.softDeleteBatch))
	memories.DELETE("/:id/hard", response.Wrap(h.hardDeleteOne))
	memories.DELETE("/batch/hard", response.Wrap(h.hardDeleteBatch))
}

func (h *MemoryDeleteHandler) softDeleteOne(c *gin.Context) error {
	id, err := dto.ParseDeleteID("memory", c.Param("id"))
	if err != nil {
		return err
	}
	resp, err := h.service.SoftDelete(c.Request.Context(), []uuid.UUID{id})
	if err != nil {
		return err
	}
	response.Success(c, resp)
	return nil
}

func (h *MemoryDeleteHandler) softDeleteBatch(c *gin.Context) error {
	ids, err := dto.DecodeDeleteBatchIDs("memory", c.Request.Body)
	if err != nil {
		return err
	}
	resp, err := h.service.SoftDelete(c.Request.Context(), ids)
	if err != nil {
		return err
	}
	response.Success(c, resp)
	return nil
}

func (h *MemoryDeleteHandler) hardDeleteOne(c *gin.Context) error {
	id, err := dto.ParseDeleteID("memory", c.Param("id"))
	if err != nil {
		return err
	}
	resp, err := h.service.HardDelete(c.Request.Context(), []uuid.UUID{id})
	if err != nil {
		return err
	}
	response.Success(c, resp)
	return nil
}

func (h *MemoryDeleteHandler) hardDeleteBatch(c *gin.Context) error {
	ids, err := dto.DecodeDeleteBatchIDs("memory", c.Request.Body)
	if err != nil {
		return err
	}
	resp, err := h.service.HardDelete(c.Request.Context(), ids)
	if err != nil {
		return err
	}
	response.Success(c, resp)
	return nil
}
