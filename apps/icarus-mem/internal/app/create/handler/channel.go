package handler

import (
	"bytes"
	"encoding/json"

	"github.com/gin-gonic/gin"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/create/dto"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/create/service"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/response"
)

type ChannelCreateHandler struct{ service *service.ChannelCreateService }

func NewChannelCreateHandler(service *service.ChannelCreateService) *ChannelCreateHandler {
	return &ChannelCreateHandler{service: service}
}

func (h *ChannelCreateHandler) RegisterRoutes(router gin.IRouter) {
	channels := router.Group("/channels")
	channels.POST("", response.Wrap(h.create))
	channels.POST("/batch", response.Wrap(h.createBatch))
}

func (h *ChannelCreateHandler) create(c *gin.Context) error {
	var request dto.ChannelCreateRequest
	if err := bindCreateRequestErr(c, &request, "channel"); err != nil {
		return err
	}
	result, err := h.service.CreateChannel(c.Request.Context(), request)
	if err != nil {
		return err
	}
	response.Success(c, result)
	return nil
}

func (h *ChannelCreateHandler) createBatch(c *gin.Context) error {
	var request struct {
		Items []json.RawMessage `json:"items"`
	}
	if err := bindCreateRequestErr(c, &request, "channel"); err != nil {
		return err
	}
	requests := make([]dto.ChannelCreateRequest, len(request.Items))
	for i, raw := range request.Items {
		if err := decodeCreateRequest(bytes.NewReader(raw), &requests[i]); err != nil {
			idx := i
			return decodeCreateErr(err, &idx, "channel")
		}
	}
	items, err := h.service.CreateChannelBatch(c.Request.Context(), requests)
	if err != nil {
		return err
	}
	response.Success(c, dto.ChannelCreateBatchResponse{Items: items})
	return nil
}
