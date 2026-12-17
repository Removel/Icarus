package handler

import (
	"bytes"
	"encoding/json"

	"github.com/gin-gonic/gin"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/create/dto"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/create/service"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/response"
)

type RuleCreateHandler struct{ service *service.RuleCreateService }

func NewRuleCreateHandler(service *service.RuleCreateService) *RuleCreateHandler {
	return &RuleCreateHandler{service: service}
}

func (h *RuleCreateHandler) RegisterRoutes(router gin.IRouter) {
	rules := router.Group("/rules")
	rules.POST("", h.create)
	rules.POST("/batch", h.createBatch)
}

func (h *RuleCreateHandler) create(c *gin.Context) {
	var request dto.RuleCreateRequest
	if !bindCreateRequest(c, &request, "rule") {
		return
	}
	result, err := h.service.CreateRule(c.Request.Context(), request)
	if err != nil {
		createFailure(c, err)
		return
	}
	response.Success(c, result)
}

func (h *RuleCreateHandler) createBatch(c *gin.Context) {
	var request struct {
		Items []json.RawMessage `json:"items"`
	}
	if !bindCreateRequest(c, &request, "rule") {
		return
	}
	requests := make([]dto.RuleCreateRequest, len(request.Items))
	for i, raw := range request.Items {
		if err := decodeCreateRequest(bytes.NewReader(raw), &requests[i]); err != nil {
			createDecodeFailure(c, err, &i, "rule")
			return
		}
	}
	items, err := h.service.CreateRuleBatch(c.Request.Context(), requests)
	if err != nil {
		createFailure(c, err)
		return
	}
	response.Success(c, dto.RuleCreateBatchResponse{Items: items})
}
