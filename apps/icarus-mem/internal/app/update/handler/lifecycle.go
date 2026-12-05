package handler

import (
	"time"

	"github.com/gin-gonic/gin"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/update/dto"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/update/service"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/response"
)

type LifecycleHandler struct {
	service *service.LifecycleService
}

func NewLifecycleHandler(svc *service.LifecycleService) *LifecycleHandler {
	return &LifecycleHandler{service: svc}
}

func (h *LifecycleHandler) RegisterRoutes(router gin.IRouter) {
	memories := router.Group("/memories")
	memories.POST("/usage", response.Wrap(h.usage))
	memories.POST("/maintain", response.Wrap(h.maintain))
}

func (h *LifecycleHandler) usage(c *gin.Context) error {
	ids, err := dto.DecodeUsageFeedback(c.Request.Body)
	if err != nil {
		return err
	}
	resp, err := h.service.RecordUsage(c.Request.Context(), ids, time.Now().UTC())
	if err != nil {
		return err
	}
	response.Success(c, resp)
	return nil
}

func (h *LifecycleHandler) maintain(c *gin.Context) error {
	req, err := dto.DecodeMaintainRequest(c.Request.Body)
	if err != nil {
		return err
	}
	resp, err := h.service.Maintain(c.Request.Context(), req, time.Now().UTC())
	if err != nil {
		return err
	}
	response.Success(c, resp)
	return nil
}
