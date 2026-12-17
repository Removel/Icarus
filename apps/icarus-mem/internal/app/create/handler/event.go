package handler

import (
	"bytes"
	"encoding/json"

	"github.com/gin-gonic/gin"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/create/dto"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/create/service"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/response"
)

type EventCreateHandler struct{ service *service.EventCreateService }

func NewEventCreateHandler(service *service.EventCreateService) *EventCreateHandler {
	return &EventCreateHandler{service: service}
}

func (h *EventCreateHandler) RegisterRoutes(router gin.IRouter) {
	events := router.Group("/events")
	events.POST("", h.create)
	events.POST("/batch", h.createBatch)
}

func (h *EventCreateHandler) create(c *gin.Context) {
	var request dto.EventCreateRequest
	if !bindCreateRequest(c, &request, "event") {
		return
	}
	result, err := h.service.CreateEvent(c.Request.Context(), request)
	if err != nil {
		createFailure(c, err)
		return
	}
	response.Success(c, result)
}

func (h *EventCreateHandler) createBatch(c *gin.Context) {
	// 先保留各条目的原始 JSON，再逐条严格解码，避免标准库丢失数组索引。
	var request struct {
		Items []json.RawMessage `json:"items"`
	}
	if !bindCreateRequest(c, &request, "event") {
		return
	}
	requests := make([]dto.EventCreateRequest, len(request.Items))
	for i, raw := range request.Items {
		if err := decodeCreateRequest(bytes.NewReader(raw), &requests[i]); err != nil {
			createDecodeFailure(c, err, &i, "event")
			return
		}
	}
	items, err := h.service.CreateEventBatch(c.Request.Context(), requests)
	if err != nil {
		createFailure(c, err)
		return
	}
	response.Success(c, dto.EventCreateBatchResponse{Items: items})
}
