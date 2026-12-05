package handler

import (
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/delete/dto"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/delete/service"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/response"
)

type ChannelDeleteHandler struct {
	service *service.ChannelDeleteService
}

func NewChannelDeleteHandler(svc *service.ChannelDeleteService) *ChannelDeleteHandler {
	return &ChannelDeleteHandler{service: svc}
}

func (h *ChannelDeleteHandler) RegisterRoutes(router gin.IRouter) {
	channels := router.Group("/channels")
	channels.DELETE("/:id", response.Wrap(h.softDeleteOne))
	channels.DELETE("/batch", response.Wrap(h.softDeleteBatch))
	channels.DELETE("/:id/hard", response.Wrap(h.hardDeleteOne))
	channels.DELETE("/batch/hard", response.Wrap(h.hardDeleteBatch))
}

func (h *ChannelDeleteHandler) softDeleteOne(c *gin.Context) error {
	id, err := dto.ParseDeleteID("channel", c.Param("id"))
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

func (h *ChannelDeleteHandler) softDeleteBatch(c *gin.Context) error {
	ids, err := dto.DecodeDeleteBatchIDs("channel", c.Request.Body)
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

func (h *ChannelDeleteHandler) hardDeleteOne(c *gin.Context) error {
	id, err := dto.ParseDeleteID("channel", c.Param("id"))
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

func (h *ChannelDeleteHandler) hardDeleteBatch(c *gin.Context) error {
	ids, err := dto.DecodeDeleteBatchIDs("channel", c.Request.Body)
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
