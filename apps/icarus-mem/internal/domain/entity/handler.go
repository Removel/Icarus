package entity

import (
	"context"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/response"
)

// EntityHandler 只处理 HTTP 参数与响应，所有数据操作通过注入的 service。
type writeRunner func(context.Context, func() []uuid.UUID, func() error) error

type EntityHandler struct {
	service                         *EntityService
	runCreate, runUpdate, runDelete writeRunner
}

func NewEntityHandler(service *EntityService, runCreate, runUpdate, runDelete writeRunner) *EntityHandler {
	return &EntityHandler{service: service, runCreate: runCreate, runUpdate: runUpdate, runDelete: runDelete}
}

// RegisterRoutes 注册单表单条及批量 CRUD；编排接口可直接调用 service 并传入事务。
func (h *EntityHandler) RegisterRoutes(router gin.IRouter) {
	group := router.Group("/entities")
	group.POST("", h.create)
	group.GET("", h.list)
	group.GET("/:id", h.get)
	group.PATCH("/:id", h.update)
	group.DELETE("/:id", h.deleteOne)
	group.POST("/batch", h.batchCreate)
	group.PATCH("/batch", h.batchUpdate)
	group.DELETE("/batch", h.batchDelete)
}

func (h *EntityHandler) ready(c *gin.Context) bool {
	if h.service == nil {
		response.Fail(c, 900002, "未配置数据服务")
		return false
	}
	return true
}

func (h *EntityHandler) create(c *gin.Context) {
	var request EntityCreateRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		response.BindFailure(c, err, true)
		return
	}
	item, err := request.Model()
	if err != nil {
		response.ServiceFailure(c, err, 100004)
		return
	}
	if !h.ready(c) {
		return
	}
	if err := h.executeWrite(c, h.runCreate, func() []uuid.UUID { return []uuid.UUID{item.MemoryID} }, func() error { return h.service.Create(c.Request.Context(), nil, item) }); err != nil {
		response.ServiceFailure(c, err, 100004)
		return
	}
	response.Success(c, NewEntityResponse(*item))
}

func (h *EntityHandler) get(c *gin.Context) {
	var request EntityIDRequest
	if err := c.ShouldBindUri(&request); err != nil {
		response.BindFailure(c, err, false)
		return
	}
	if !h.ready(c) {
		return
	}
	item, err := h.service.Get(c.Request.Context(), nil, uuid.MustParse(request.ID))
	if err != nil {
		response.ServiceFailure(c, err, 100004)
		return
	}
	response.Success(c, NewEntityResponse(*item))
}

func (h *EntityHandler) list(c *gin.Context) {
	var request EntityListRequest
	if err := c.ShouldBindQuery(&request); err != nil {
		response.BindFailure(c, err, false)
		return
	}
	if !h.ready(c) {
		return
	}
	var items []Entity
	var total int64
	var err error
	if len(request.IDs) > 0 {
		if request.Page != nil || request.Limit != nil {
			response.Fail(c, response.CodeInvalidArgument, "ids 与分页参数不能混用")
			return
		}
		ids, parseErr := parseIDs(request.IDs)
		if parseErr != nil {
			response.ServiceFailure(c, parseErr, 100004)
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
		items, total, err = h.service.List(c.Request.Context(), nil, page, limit)
	}
	if err != nil {
		response.ServiceFailure(c, err, 100004)
		return
	}
	response.Success(c, EntityListResponse{Items: entityResponses(items), Total: total})
}

func (h *EntityHandler) update(c *gin.Context) {
	var id EntityIDRequest
	if err := c.ShouldBindUri(&id); err != nil {
		response.BindFailure(c, err, false)
		return
	}
	var request EntityUpdateRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		response.BindFailure(c, err, true)
		return
	}
	fields, err := request.Fields()
	if err != nil {
		response.ServiceFailure(c, err, 100004)
		return
	}
	if !h.ready(c) {
		return
	}
	if err := h.executeWrite(c, h.runUpdate, func() []uuid.UUID { return []uuid.UUID{uuid.MustParse(id.ID)} }, func() error { return h.service.Update(c.Request.Context(), nil, uuid.MustParse(id.ID), fields) }); err != nil {
		response.ServiceFailure(c, err, 100004)
		return
	}
	response.Success(c, nil)
}

func (h *EntityHandler) deleteOne(c *gin.Context) {
	var request EntityIDRequest
	if err := c.ShouldBindUri(&request); err != nil {
		response.BindFailure(c, err, false)
		return
	}
	if !h.ready(c) {
		return
	}
	if err := h.executeWrite(c, h.runDelete, func() []uuid.UUID { return []uuid.UUID{uuid.MustParse(request.ID)} }, func() error { return h.service.Delete(c.Request.Context(), nil, uuid.MustParse(request.ID)) }); err != nil {
		response.ServiceFailure(c, err, 100004)
		return
	}
	response.Success(c, nil)
}

func (h *EntityHandler) batchCreate(c *gin.Context) {
	var request EntityBatchCreateRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		response.BindFailure(c, err, true)
		return
	}
	items := make([]Entity, 0, len(request.Items))
	for _, entry := range request.Items {
		item, err := entry.Model()
		if err != nil {
			response.ServiceFailure(c, err, 100004)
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
	response.Success(c, EntityBatchCreateResponse{Items: entityResponses(items)})
}

func (h *EntityHandler) batchUpdate(c *gin.Context) {
	var request EntityBatchUpdateRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		response.BindFailure(c, err, true)
		return
	}
	updates := make(map[uuid.UUID]map[string]any, len(request.Items))
	for _, item := range request.Items {
		fields, err := item.EntityUpdateRequest.Fields()
		if err != nil {
			response.ServiceFailure(c, err, 100004)
			return
		}
		id := uuid.MustParse(item.ID)
		if id == uuid.Nil {
			response.Fail(c, response.CodeInvalidArgument, "ID 不能是空 UUID")
			return
		}
		if _, exists := updates[id]; exists {
			response.Fail(c, response.CodeInvalidArgument, "批量更新包含重复 ID")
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

func (h *EntityHandler) batchDelete(c *gin.Context) {
	var request EntityBatchDeleteRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		response.BindFailure(c, err, true)
		return
	}
	ids, err := parseIDs(request.IDs)
	if err != nil {
		response.ServiceFailure(c, err, 100004)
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

func (h *EntityHandler) executeWrite(c *gin.Context, run writeRunner, ids func() []uuid.UUID, write func() error) error {
	if run == nil {
		return apperr.New(apperr.CodeServiceUnavailable, "未配置图写编排", nil)
	}
	return run(c.Request.Context(), ids, write)
}
