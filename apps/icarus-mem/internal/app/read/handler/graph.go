package handler

import (
	"github.com/gin-gonic/gin"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/read/dto"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/read/service"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/response"
)

type GraphReadHandler struct {
	service *service.GraphReadService
}

func NewGraphReadHandler(svc *service.GraphReadService) *GraphReadHandler {
	return &GraphReadHandler{service: svc}
}

func (h *GraphReadHandler) RegisterRoutes(router gin.IRouter) {
	memories := router.Group("/memories")
	memories.POST("/search/evolution", response.Wrap(h.evolution))
	memories.POST("/search/links", response.Wrap(h.links))
}

func (h *GraphReadHandler) evolution(c *gin.Context) error {
	req, err := dto.DecodeEvolutionSearchRequest(c.Request.Body)
	if err != nil {
		return err
	}
	resp, err := h.service.SearchEvolution(c.Request.Context(), req)
	if err != nil {
		return err
	}
	response.Success(c, resp)
	return nil
}

func (h *GraphReadHandler) links(c *gin.Context) error {
	req, err := dto.DecodeLinkSearchRequest(c.Request.Body)
	if err != nil {
		return err
	}
	resp, err := h.service.SearchLinks(c.Request.Context(), req)
	if err != nil {
		return err
	}
	response.Success(c, resp)
	return nil
}
