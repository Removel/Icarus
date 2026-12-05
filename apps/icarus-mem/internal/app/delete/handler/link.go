package handler

import (
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/delete/dto"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/delete/service"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/response"
)

type LinkDeleteHandler struct {
	service *service.LinkDeleteService
}

func NewLinkDeleteHandler(svc *service.LinkDeleteService) *LinkDeleteHandler {
	return &LinkDeleteHandler{service: svc}
}

func (h *LinkDeleteHandler) RegisterRoutes(router gin.IRouter) {
	links := router.Group("/links")
	links.DELETE("/:id", response.Wrap(h.softDeleteOne))
	links.DELETE("/batch", response.Wrap(h.softDeleteBatch))
	links.DELETE("/:id/hard", response.Wrap(h.hardDeleteOne))
	links.DELETE("/batch/hard", response.Wrap(h.hardDeleteBatch))
}

func (h *LinkDeleteHandler) softDeleteOne(c *gin.Context) error {
	id, err := dto.ParseDeleteID("link", c.Param("id"))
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

func (h *LinkDeleteHandler) softDeleteBatch(c *gin.Context) error {
	ids, err := dto.DecodeDeleteBatchIDs("link", c.Request.Body)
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

func (h *LinkDeleteHandler) hardDeleteOne(c *gin.Context) error {
	id, err := dto.ParseDeleteID("link", c.Param("id"))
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

func (h *LinkDeleteHandler) hardDeleteBatch(c *gin.Context) error {
	ids, err := dto.DecodeDeleteBatchIDs("link", c.Request.Body)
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
