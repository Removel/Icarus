package handler

import (
	"github.com/gin-gonic/gin"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/update/dto"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/update/service"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/response"
)

type MemoryUpdateHandler struct {
	service *service.MemoryUpdateService
}

func NewMemoryUpdateHandler(svc *service.MemoryUpdateService) *MemoryUpdateHandler {
	return &MemoryUpdateHandler{service: svc}
}

func (h *MemoryUpdateHandler) RegisterRoutes(router gin.IRouter) {
	events := router.Group("/events")
	events.PATCH("/:id", response.Wrap(h.updateEvent))
	events.PATCH("/batch", response.Wrap(h.updateEventBatch))

	rules := router.Group("/rules")
	rules.PATCH("/:id", response.Wrap(h.updateRule))
	rules.PATCH("/batch", response.Wrap(h.updateRuleBatch))

	entities := router.Group("/entities")
	entities.PATCH("/:id", response.Wrap(h.updateEntity))
	entities.PATCH("/batch", response.Wrap(h.updateEntityBatch))
}

func (h *MemoryUpdateHandler) updateEvent(c *gin.Context) error {
	id, err := dto.ParseUpdateID("event", c.Param("id"))
	if err != nil {
		return err
	}
	plan, err := dto.DecodeEventUpdate(id, c.Request.Body)
	if err != nil {
		return err
	}
	items, err := h.service.UpdateEvents(c.Request.Context(), []dto.EventUpdatePlan{*plan})
	if err != nil {
		return err
	}
	response.Success(c, items[0])
	return nil
}

func (h *MemoryUpdateHandler) updateEventBatch(c *gin.Context) error {
	plans, err := dto.DecodeEventBatchUpdate(c.Request.Body)
	if err != nil {
		return err
	}
	items, err := h.service.UpdateEvents(c.Request.Context(), plans)
	if err != nil {
		return err
	}
	response.Success(c, dto.EventBatchUpdateResponse{Items: items})
	return nil
}

func (h *MemoryUpdateHandler) updateRule(c *gin.Context) error {
	id, err := dto.ParseUpdateID("rule", c.Param("id"))
	if err != nil {
		return err
	}
	plan, err := dto.DecodeRuleUpdate(id, c.Request.Body)
	if err != nil {
		return err
	}
	items, err := h.service.UpdateRules(c.Request.Context(), []dto.RuleUpdatePlan{*plan})
	if err != nil {
		return err
	}
	response.Success(c, items[0])
	return nil
}

func (h *MemoryUpdateHandler) updateRuleBatch(c *gin.Context) error {
	plans, err := dto.DecodeRuleBatchUpdate(c.Request.Body)
	if err != nil {
		return err
	}
	items, err := h.service.UpdateRules(c.Request.Context(), plans)
	if err != nil {
		return err
	}
	response.Success(c, dto.RuleBatchUpdateResponse{Items: items})
	return nil
}

func (h *MemoryUpdateHandler) updateEntity(c *gin.Context) error {
	id, err := dto.ParseUpdateID("entity", c.Param("id"))
	if err != nil {
		return err
	}
	plan, err := dto.DecodeEntityUpdate(id, c.Request.Body)
	if err != nil {
		return err
	}
	items, err := h.service.UpdateEntities(c.Request.Context(), []dto.EntityUpdatePlan{*plan})
	if err != nil {
		return err
	}
	response.Success(c, items[0])
	return nil
}

func (h *MemoryUpdateHandler) updateEntityBatch(c *gin.Context) error {
	plans, err := dto.DecodeEntityBatchUpdate(c.Request.Body)
	if err != nil {
		return err
	}
	items, err := h.service.UpdateEntities(c.Request.Context(), plans)
	if err != nil {
		return err
	}
	response.Success(c, dto.EntityBatchUpdateResponse{Items: items})
	return nil
}
