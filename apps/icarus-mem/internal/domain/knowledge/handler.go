package knowledge

import (
	"context"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/response"
)

// KnowledgeHandler 仅绑定请求、调用 service 并转换响应，不拥有事务。
type writeRunner func(context.Context, func() []uuid.UUID, func() error) error

type KnowledgeHandler struct {
	service                         *KnowledgeService
	runCreate, runUpdate, runDelete writeRunner
}

func NewKnowledgeHandler(service *KnowledgeService, runCreate, runUpdate, runDelete writeRunner) *KnowledgeHandler {
	return &KnowledgeHandler{service: service, runCreate: runCreate, runUpdate: runUpdate, runDelete: runDelete}
}

// RegisterRoutes 注册单条和批量 CRUD，批量请求上限均为 100 条。
func (h *KnowledgeHandler) RegisterRoutes(router gin.IRouter) {
	group := router.Group("/knowledge")
	group.POST("", h.create)
	group.GET("", h.list)
	group.POST("/batch", h.batchCreate)
	group.PATCH("/batch", h.batchUpdate)
	group.DELETE("/batch", h.batchDelete)
	group.GET("/:id", h.get)
	group.PATCH("/:id", h.update)
	group.DELETE("/:id", h.deleteOne)
}

func (h *KnowledgeHandler) create(c *gin.Context) {
	var request KnowledgeCreateRequest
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
	if err := h.executeWrite(c, h.runCreate, func() []uuid.UUID { return []uuid.UUID{item.MemoryID} }, func() error { return h.service.Create(c.Request.Context(), nil, item) }); err != nil {
		response.ServiceFailure(c, err, 100004)
		return
	}
	response.Success(c, NewKnowledgeResponse(*item))
}

func (h *KnowledgeHandler) get(c *gin.Context) {
	var request KnowledgeIDRequest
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
	response.Success(c, NewKnowledgeResponse(*item))
}

func (h *KnowledgeHandler) list(c *gin.Context) {
	var request KnowledgeListRequest
	if err := c.ShouldBindQuery(&request); err != nil {
		response.BindFailure(c, err, false)
		return
	}
	var items []Knowledge
	var total int64
	var err error
	if len(request.IDs) > 0 {
		if request.Page != nil || request.Limit != nil {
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
		items, total, err = h.service.List(c.Request.Context(), nil, page, limit)
	}
	if err != nil {
		response.ServiceFailure(c, err, 100004)
		return
	}
	if items == nil {
		items = make([]Knowledge, 0)
	}
	response.Success(c, KnowledgeListResponse{Items: knowledgeResponses(items), Total: total})
}

func (h *KnowledgeHandler) update(c *gin.Context) {
	var idRequest KnowledgeIDRequest
	if err := c.ShouldBindUri(&idRequest); err != nil {
		response.BindFailure(c, err, false)
		return
	}
	id, err := parseID(idRequest.ID)
	if err != nil {
		response.Fail(c, response.CodeInvalidArgument, "参数错误")
		return
	}
	var request KnowledgeUpdateRequest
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

func (h *KnowledgeHandler) deleteOne(c *gin.Context) {
	var request KnowledgeIDRequest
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

func (h *KnowledgeHandler) batchCreate(c *gin.Context) {
	var request KnowledgeBatchCreateRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		response.BindFailure(c, err, true)
		return
	}
	items := make([]Knowledge, 0, len(request.Items))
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
			out[i] = item.MemoryID
		}
		return out
	}, func() error { return h.service.CreateBatch(c.Request.Context(), nil, items) }); err != nil {
		response.ServiceFailure(c, err, 100004)
		return
	}
	response.Success(c, KnowledgeListResponse{Items: knowledgeResponses(items), Total: int64(len(items))})
}

func (h *KnowledgeHandler) batchUpdate(c *gin.Context) {
	var request KnowledgeBatchUpdateRequest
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
		fields, err := input.KnowledgeUpdateRequest.Fields()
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

func (h *KnowledgeHandler) batchDelete(c *gin.Context) {
	var request KnowledgeBatchDeleteRequest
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

func (h *KnowledgeHandler) ready(c *gin.Context) bool {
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

func (h *KnowledgeHandler) executeWrite(c *gin.Context, run writeRunner, ids func() []uuid.UUID, write func() error) error {
	if run == nil {
		return apperr.New(apperr.CodeServiceUnavailable, "未配置图写编排", nil)
	}
	return run(c.Request.Context(), ids, write)
}
