package handler

import (
	"github.com/gin-gonic/gin"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/update/dto"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/update/service"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/response"
)

type LinkUpdateHandler struct {
	service *service.LinkUpdateService
}

func NewLinkUpdateHandler(svc *service.LinkUpdateService) *LinkUpdateHandler {
	return &LinkUpdateHandler{service: svc}
}

func (h *LinkUpdateHandler) RegisterRoutes(router gin.IRouter) {
	links := router.Group("/links")
	links.PATCH("/:id", response.Wrap(h.updateOne))
	links.PATCH("/batch", response.Wrap(h.updateBatch))
}

func (h *LinkUpdateHandler) updateOne(c *gin.Context) error {
	id, err := dto.ParseUpdateID("link", c.Param("id"))
	if err != nil {
		return err
	}
	plan, err := dto.DecodeLinkUpdate(id, c.Request.Body)
	if err != nil {
		return err
	}
	items, err := h.service.Update(c.Request.Context(), []dto.LinkUpdatePlan{*plan})
	if err != nil {
		return err
	}
	response.Success(c, items[0])
	return nil
}

func (h *LinkUpdateHandler) updateBatch(c *gin.Context) error {
	plans, err := dto.DecodeLinkBatchUpdate(c.Request.Body)
	if err != nil {
		return err
	}
	items, err := h.service.Update(c.Request.Context(), plans)
	if err != nil {
		return err
	}
	response.Success(c, dto.LinkBatchUpdateResponse{Items: items})
	return nil
}
