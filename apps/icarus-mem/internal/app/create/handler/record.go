package handler

import (
	"github.com/gin-gonic/gin"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/create/dto"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/create/service"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/response"
)

type RecordCreateHandler struct {
	service *service.RecordCreateService
}

func NewRecordCreateHandler(service *service.RecordCreateService) *RecordCreateHandler {
	return &RecordCreateHandler{service: service}
}

func (h *RecordCreateHandler) RegisterRoutes(router gin.IRouter) {
	router.POST("/records", response.Wrap(h.create))
}

func (h *RecordCreateHandler) create(c *gin.Context) error {
	req, err := dto.DecodeRecordCreateRequest(c.Request.Body)
	if err != nil {
		return err
	}
	result, err := h.service.CreateRecords(c.Request.Context(), *req)
	if err != nil {
		return err
	}
	response.Success(c, result)
	return nil
}
