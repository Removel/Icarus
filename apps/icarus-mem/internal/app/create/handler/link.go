package handler

import (
	"bytes"
	"encoding/json"

	"github.com/gin-gonic/gin"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/create/dto"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/create/service"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/response"
)

type LinkCreateHandler struct{ service *service.LinkCreateService }

func NewLinkCreateHandler(service *service.LinkCreateService) *LinkCreateHandler {
	return &LinkCreateHandler{service: service}
}

func (h *LinkCreateHandler) RegisterRoutes(router gin.IRouter) {
	links := router.Group("/links")
	links.POST("", response.Wrap(h.create))
	links.POST("/batch", response.Wrap(h.createBatch))
}

func (h *LinkCreateHandler) create(c *gin.Context) error {
	var request dto.LinkCreateRequest
	if err := bindCreateRequestErr(c, &request, "link"); err != nil {
		return err
	}
	result, err := h.service.CreateLink(c.Request.Context(), request)
	if err != nil {
		return err
	}
	response.Success(c, result)
	return nil
}

func (h *LinkCreateHandler) createBatch(c *gin.Context) error {
	var request struct {
		Items []json.RawMessage `json:"items"`
	}
	if err := bindCreateRequestErr(c, &request, "link"); err != nil {
		return err
	}
	requests := make([]dto.LinkCreateRequest, len(request.Items))
	for i, raw := range request.Items {
		if err := decodeCreateRequest(bytes.NewReader(raw), &requests[i]); err != nil {
			idx := i
			return decodeCreateErr(err, &idx, "link")
		}
	}
	items, err := h.service.CreateLinkBatch(c.Request.Context(), requests)
	if err != nil {
		return err
	}
	response.Success(c, dto.LinkCreateBatchResponse{Items: items})
	return nil
}
