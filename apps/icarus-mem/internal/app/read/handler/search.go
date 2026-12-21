package handler

import (
	"time"

	"github.com/gin-gonic/gin"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/read/dto"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/read/service"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/response"
)

type SearchHandler struct {
	service *service.SearchService
}

func NewSearchHandler(svc *service.SearchService) *SearchHandler {
	return &SearchHandler{service: svc}
}

func (h *SearchHandler) RegisterRoutes(router gin.IRouter) {
	router.GET("/channels/:id/memories", response.Wrap(h.channelMemories))
	memories := router.Group("/memories")
	memories.POST("/recall/shallow", response.Wrap(h.shallowRecall))
	memories.POST("/search", response.Wrap(h.search))
}

func (h *SearchHandler) channelMemories(c *gin.Context) error {
	id, err := dto.ParseReadID("channel", c.Param("id"))
	if err != nil {
		return err
	}
	var filter dto.ChannelPage
	if err := c.ShouldBindQuery(&filter); err != nil {
		return dto.InvalidArgError("channel", nil, "query", "请检查分类、状态、层级和分页参数", "", err)
	}
	page, err := h.service.ChannelMemories(c.Request.Context(), id, filter)
	if err != nil {
		return err
	}
	response.Success(c, page)
	return nil
}

func (h *SearchHandler) shallowRecall(c *gin.Context) error {
	req, err := dto.DecodeShallowRecallRequest(c.Request.Body)
	if err != nil {
		return err
	}
	resp, err := h.service.ShallowRecall(c.Request.Context(), req, time.Now().UTC())
	if err != nil {
		return err
	}
	response.Success(c, resp)
	return nil
}

func (h *SearchHandler) search(c *gin.Context) error {
	req, err := dto.DecodeSearchRequest(c.Request.Body)
	if err != nil {
		return err
	}
	resp, err := h.service.Search(c.Request.Context(), req, time.Now().UTC())
	if err != nil {
		return err
	}
	response.Success(c, resp)
	return nil
}
