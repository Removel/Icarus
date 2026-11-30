package handler

import (
	"bytes"
	"encoding/json"

	"github.com/gin-gonic/gin"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/create/dto"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/create/service"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/response"
)

type EntityCreateHandler struct{ service *service.EntityCreateService }

func NewEntityCreateHandler(service *service.EntityCreateService) *EntityCreateHandler {
	return &EntityCreateHandler{service: service}
}

func (h *EntityCreateHandler) RegisterRoutes(router gin.IRouter) {
	entities := router.Group("/entities")
	entities.POST("", h.create)
	entities.POST("/batch", h.createBatch)
}

func (h *EntityCreateHandler) create(c *gin.Context) {
	var request dto.EntityCreateRequest
	if !bindCreateRequest(c, &request, "entity") {
		return
	}
	result, err := h.service.CreateEntity(c.Request.Context(), request)
	if err != nil {
		createFailure(c, err)
		return
	}
	response.Success(c, result)
}

func (h *EntityCreateHandler) createBatch(c *gin.Context) {
	var request struct {
		Items []json.RawMessage `json:"items"`
	}
	if !bindCreateRequest(c, &request, "entity") {
		return
	}
	requests := make([]dto.EntityCreateRequest, len(request.Items))
	for i, raw := range request.Items {
		if err := decodeCreateRequest(bytes.NewReader(raw), &requests[i]); err != nil {
			createDecodeFailure(c, err, &i, "entity")
			return
		}
	}
	items, err := h.service.CreateEntityBatch(c.Request.Context(), requests)
	if err != nil {
		createFailure(c, err)
		return
	}
	response.Success(c, dto.EntityCreateBatchResponse{Items: items})
}
