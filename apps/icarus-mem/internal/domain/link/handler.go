package link

import (
	"context"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/response"
)

// LinkHandler 仅绑定请求、调用 service 并转换响应，不拥有事务。
type writeRunner func(context.Context, func() []uuid.UUID, func() error) error

type LinkHandler struct {
	service                         *LinkService
	runCreate, runUpdate, runDelete writeRunner
}

func NewLinkHandler(service *LinkService, runCreate, runUpdate, runDelete writeRunner) *LinkHandler {
	return &LinkHandler{service: service, runCreate: runCreate, runUpdate: runUpdate, runDelete: runDelete}
}

// RegisterRoutes 注册单条和批量 CRUD，批量请求上限均为 100 条。
func (h *LinkHandler) RegisterRoutes(router gin.IRouter) {
	group := router.Group("/links")
	group.POST("", h.create)
	group.GET("", h.list)
	group.POST("/batch", h.batchCreate)
	group.PATCH("/batch", h.batchUpdate)
	group.DELETE("/batch", h.batchDelete)
	group.GET("/:id", h.get)
	group.PATCH("/:id", h.update)
	group.DELETE("/:id", h.deleteOne)
	group.DELETE("/:id/hard", h.hardDeleteOne)
	group.DELETE("/batch/hard", h.batchHardDelete)
}

func (h *LinkHandler) create(c *gin.Context) {
	var request LinkCreateRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		response.BindFailure(c, err, true)
		return
	}
	item, err := request.Model()
	if err != nil {
		response.Fail(c, response.CodeInvalidArgument, "参数错误")
		return
	}
	if !h.ready(c) {
		return
	}
	if err := h.executeWrite(c, h.runCreate, func() []uuid.UUID { return []uuid.UUID{item.ID} }, func() error { return h.service.Create(c.Request.Context(), nil, item) }); err != nil {
		response.ServiceFailure(c, err, 100004)
		return
	}
	response.Success(c, NewLinkResponse(*item))
}

func (h *LinkHandler) get(c *gin.Context) {
	var request LinkIDRequest
	if err := c.ShouldBindUri(&request); err != nil {
		response.BindFailure(c, err, false)
		return
	}
	id, err := parseID(request.ID)
	if err != nil {
		response.Fail(c, response.CodeInvalidArgument, "参数错误")
		return
	}
	if !h.ready(c) {
		return
	}
	item, err := h.service.Get(c.Request.Context(), nil, id)
	if err != nil {
		response.ServiceFailure(c, err, 100004)
		return
	}
	response.Success(c, NewLinkResponse(*item))
}

func (h *LinkHandler) list(c *gin.Context) {
	var request LinkListRequest
	if err := c.ShouldBindQuery(&request); err != nil {
		response.BindFailure(c, err, false)
		return
	}
	var items []Link
	var total int64
	var err error
	if len(request.IDs) > 0 {
		if request.Status != "" || request.Page != nil || request.Limit != nil {
			response.Fail(c, response.CodeInvalidArgument, "按 ids 查询时不能同时指定筛选或分页")
			return
		}
		ids, parseErr := parseIDs(request.IDs)
		if parseErr != nil {
			response.Fail(c, response.CodeInvalidArgument, "ids 必须是非空且不重复的 UUID")
			return
		}
		if !h.ready(c) {
			return
		}
		items, err = h.service.GetBatch(c.Request.Context(), nil, ids)
		total = int64(len(items))
	} else {
		page, limit := 1, 20
		if request.Page != nil {
			page = *request.Page
		}
		if request.Limit != nil {
			limit = *request.Limit
		}
		if !h.ready(c) {
			return
		}
		items, total, err = h.service.List(c.Request.Context(), nil, request.Status, page, limit)
	}
	if err != nil {
		response.ServiceFailure(c, err, 100004)
		return
	}
	if items == nil {
		items = make([]Link, 0)
	}
	response.Success(c, LinkListResponse{Items: linkResponses(items), Total: total})
}

func (h *LinkHandler) update(c *gin.Context) {
	var idRequest LinkIDRequest
	if err := c.ShouldBindUri(&idRequest); err != nil {
		response.BindFailure(c, err, false)
		return
	}
	id, err := parseID(idRequest.ID)
	if err != nil {
		response.Fail(c, response.CodeInvalidArgument, "参数错误")
		return
	}
	var request LinkUpdateRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		response.BindFailure(c, err, true)
		return
	}
	fields, err := request.Fields()
	if err != nil {
		response.Fail(c, response.CodeInvalidArgument, "至少提供一个合法的可更新字段")
		return
	}
	if !h.ready(c) {
		return
	}
	if err := h.executeWrite(c, h.runUpdate, func() []uuid.UUID { return []uuid.UUID{id} }, func() error { return h.service.Update(c.Request.Context(), nil, id, fields) }); err != nil {
		response.ServiceFailure(c, err, 100004)
		return
	}
	response.Success(c, nil)
}

func (h *LinkHandler) deleteOne(c *gin.Context) {
	var request LinkIDRequest
	if err := c.ShouldBindUri(&request); err != nil {
		response.BindFailure(c, err, false)
		return
	}
	id, err := parseID(request.ID)
	if err != nil {
		response.Fail(c, response.CodeInvalidArgument, "参数错误")
		return
	}
	if !h.ready(c) {
		return
	}
	if err := h.executeWrite(c, h.runDelete, func() []uuid.UUID { return []uuid.UUID{id} }, func() error { return h.service.Delete(c.Request.Context(), nil, id) }); err != nil {
		response.ServiceFailure(c, err, 100004)
		return
	}
	response.Success(c, nil)
}

func (h *LinkHandler) batchCreate(c *gin.Context) {
	var request LinkBatchCreateRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		response.BindFailure(c, err, true)
		return
	}
	items := make([]Link, 0, len(request.Items))
	for _, input := range request.Items {
		item, err := input.Model()
		if err != nil {
			response.Fail(c, response.CodeInvalidArgument, "批量创建参数错误")
			return
		}
		items = append(items, *item)
	}
	if !h.ready(c) {
		return
	}
	if err := h.executeWrite(c, h.runCreate, func() []uuid.UUID {
		out := make([]uuid.UUID, len(items))
		for i, item := range items {
			out[i] = item.ID
		}
		return out
	}, func() error { return h.service.CreateBatch(c.Request.Context(), nil, items) }); err != nil {
		response.ServiceFailure(c, err, 100004)
		return
	}
	response.Success(c, LinkListResponse{Items: linkResponses(items), Total: int64(len(items))})
}

func (h *LinkHandler) batchUpdate(c *gin.Context) {
	var request LinkBatchUpdateRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		response.BindFailure(c, err, true)
		return
	}
	updates := make(map[uuid.UUID]map[string]any, len(request.Items))
	for _, input := range request.Items {
		id, err := parseID(input.ID)
		if err != nil {
			response.Fail(c, response.CodeInvalidArgument, "参数错误")
			return
		}
		if _, exists := updates[id]; exists {
			response.Fail(c, response.CodeInvalidArgument, "批量更新包含重复 ID")
			return
		}
		fields, err := input.LinkUpdateRequest.Fields()
		if err != nil {
			response.Fail(c, response.CodeInvalidArgument, "每条更新必须提供合法的可更新字段")
			return
		}
		updates[id] = fields
	}
	if !h.ready(c) {
		return
	}
	if err := h.executeWrite(c, h.runUpdate, func() []uuid.UUID {
		out := make([]uuid.UUID, 0, len(updates))
		for id := range updates {
			out = append(out, id)
		}
		return out
	}, func() error { return h.service.UpdateBatch(c.Request.Context(), nil, updates) }); err != nil {
		response.ServiceFailure(c, err, 100004)
		return
	}
	response.Success(c, nil)
}

func (h *LinkHandler) batchDelete(c *gin.Context) {
	var request LinkBatchDeleteRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		response.BindFailure(c, err, true)
		return
	}
	ids, err := parseIDs(request.IDs)
	if err != nil {
		response.Fail(c, response.CodeInvalidArgument, "ids 必须是非空且不重复的 UUID")
		return
	}
	if !h.ready(c) {
		return
	}
	if err := h.executeWrite(c, h.runDelete, func() []uuid.UUID { return ids }, func() error { return h.service.DeleteBatch(c.Request.Context(), nil, ids) }); err != nil {
		response.ServiceFailure(c, err, 100004)
		return
	}
	response.Success(c, nil)
}

func (h *LinkHandler) hardDeleteOne(c *gin.Context) {
	var request LinkIDRequest
	if err := c.ShouldBindUri(&request); err != nil {
		response.BindFailure(c, err, false)
		return
	}
	id, err := parseID(request.ID)
	if err != nil {
		response.Fail(c, response.CodeInvalidArgument, "参数错误")
		return
	}
	if !h.ready(c) {
		return
	}
	if err := h.executeWrite(c, h.runDelete, func() []uuid.UUID { return []uuid.UUID{id} }, func() error { return h.service.HardDelete(c.Request.Context(), nil, id) }); err != nil {
		response.ServiceFailure(c, err, 100004)
		return
	}
	response.Success(c, nil)
}

func (h *LinkHandler) batchHardDelete(c *gin.Context) {
	var request LinkBatchDeleteRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		response.BindFailure(c, err, true)
		return
	}
	ids, err := parseIDs(request.IDs)
	if err != nil {
		response.Fail(c, response.CodeInvalidArgument, "ids 必须是非空且不重复的 UUID")
		return
	}
	if !h.ready(c) {
		return
	}
	if err := h.executeWrite(c, h.runDelete, func() []uuid.UUID { return ids }, func() error { return h.service.HardDeleteBatch(c.Request.Context(), nil, ids) }); err != nil {
		response.ServiceFailure(c, err, 100004)
		return
	}
	response.Success(c, nil)
}

func (h *LinkHandler) ready(c *gin.Context) bool {
	if h.service == nil {
		response.Fail(c, 900002, "未配置数据服务")
		return false
	}
	return true
}

func parseID(value string) (uuid.UUID, error) {
	id, err := uuid.Parse(value)
	if err != nil || id == uuid.Nil {
		return uuid.Nil, gorm.ErrInvalidData
	}
	return id, nil
}

func parseIDs(values []string) ([]uuid.UUID, error) {
	ids := make([]uuid.UUID, 0, len(values))
	for _, value := range values {
		id, err := parseID(value)
		if err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := validateIDs(ids); err != nil {
		return nil, err
	}
	return ids, nil
}

func (h *LinkHandler) executeWrite(c *gin.Context, run writeRunner, ids func() []uuid.UUID, write func() error) error {
	if run == nil {
		return apperr.New(apperr.CodeServiceUnavailable, "未配置图写编排", nil)
	}
	return run(c.Request.Context(), ids, write)
}
