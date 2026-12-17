package handler

import (
	"github.com/gin-gonic/gin"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/update/dto"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/update/service"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/response"
)

type ChannelUpdateHandler struct {
	service *service.ChannelUpdateService
}

func NewChannelUpdateHandler(svc *service.ChannelUpdateService) *ChannelUpdateHandler {
	return &ChannelUpdateHandler{service: svc}
}

func (h *ChannelUpdateHandler) RegisterRoutes(router gin.IRouter) {
	channels := router.Group("/channels")
	channels.PATCH("/:id", response.Wrap(h.updateOne))
	channels.PATCH("/batch", response.Wrap(h.updateBatch))
}

func (h *ChannelUpdateHandler) updateOne(c *gin.Context) error {
	id, err := dto.ParseUpdateID("channel", c.Param("id"))
	if err != nil {
		return err
	}
	plan, err := dto.DecodeChannelUpdate(id, c.Request.Body)
	if err != nil {
		return err
	}
	items, err := h.service.Update(c.Request.Context(), []dto.ChannelUpdatePlan{*plan})
	if err != nil {
		return err
	}
	response.Success(c, items[0])
	return nil
}

func (h *ChannelUpdateHandler) updateBatch(c *gin.Context) error {
	plans, err := dto.DecodeChannelBatchUpdate(c.Request.Body)
	if err != nil {
		return err
	}
	items, err := h.service.Update(c.Request.Context(), plans)
	if err != nil {
		return err
	}
	response.Success(c, dto.ChannelBatchUpdateResponse{Items: items})
	return nil
}
