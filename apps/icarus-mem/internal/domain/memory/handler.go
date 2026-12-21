package memory

import (
	"context"
	"errors"
	"fmt"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/response"
)

const codeMemoryNotFound = 200001

// MemoryHandler 通过构造函数注入 service，不直接访问数据库。
type writeRunner func(context.Context, func() []uuid.UUID, func() error) error

type MemoryHandler struct {
	service                         *MemoryService
	runCreate, runUpdate, runDelete writeRunner
}

// NewMemoryHandler 创建 HTTP 处理器；未配置数据库时允许 service 为 nil。
func NewMemoryHandler(service *MemoryService, runCreate, runUpdate, runDelete writeRunner) *MemoryHandler {
	return &MemoryHandler{service: service, runCreate: runCreate, runUpdate: runUpdate, runDelete: runDelete}
}

// RegisterRoutes 注册单条和批量 CRUD 路由。
func (h *MemoryHandler) RegisterRoutes(router gin.IRouter) {
	memories := router.Group("/memories")
	memories.POST("", h.create)
	memories.GET("", h.list)
	memories.GET("/:id", h.get)
	memories.PATCH("/:id", h.update)
	memories.DELETE("/:id", h.deleteOne)
	memories.DELETE("/:id/hard", h.hardDeleteOne)
	memories.DELETE("/batch/hard", h.batchHardDelete)
	memories.POST("/batch", h.batchCreate)
	memories.PATCH("/batch", h.batchUpdate)
	memories.DELETE("/batch", h.batchDelete)
}

func (h *MemoryHandler) create(c *gin.Context) {
	var request MemoryCreateRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		response.BindFailure(c, err, true)
		return
	}
	item, err := request.Model()
	if err != nil {
		response.Fail(c, response.CodeInvalidArgument, err.Error())
		return
	}
	if !h.ready(c) {
		return
	}
	if err := h.executeWrite(c, h.runCreate, func() []uuid.UUID { return []uuid.UUID{item.ID} }, func() error { return h.service.Create(c.Request.Context(), nil, item) }); err != nil {
		memoryFailure(c, err)
		return
	}
	response.Success(c, NewMemoryResponse(*item))
}

func (h *MemoryHandler) get(c *gin.Context) {
	var request MemoryIDRequest
	if err := c.ShouldBindUri(&request); err != nil {
		response.BindFailure(c, err, false)
		return
	}
	if !h.ready(c) {
		return
	}
	item, err := h.service.Get(c.Request.Context(), nil, uuid.MustParse(request.ID))
	if err != nil {
		memoryFailure(c, err)
		return
	}
	response.Success(c, NewMemoryResponse(*item))
}

func (h *MemoryHandler) list(c *gin.Context) {
	var request MemoryListRequest
	if err := c.ShouldBindQuery(&request); err != nil {
		response.BindFailure(c, err, false)
		return
	}
	if !h.ready(c) {
		return
	}
	var items []Memory
	var total int64
	var err error
	if len(request.IDs) > 0 {
		if request.Kind != "" || request.Status != "" || request.Tier != "" || request.Page != nil || request.Limit != nil {
			response.Fail(c, response.CodeInvalidArgument, "按 ids 查询时不能同时指定筛选或分页参数")
			return
		}
		ids, parseErr := parseIDs(request.IDs)
		if parseErr != nil {
			response.Fail(c, response.CodeInvalidArgument, parseErr.Error())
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
		items, total, err = h.service.List(c.Request.Context(), nil, request.Kind, request.Status, request.Tier, page, limit)
	}
	if err != nil {
		memoryFailure(c, err)
		return
	}
	response.Success(c, MemoryListResponse{Items: memoryResponses(items), Total: total})
}

func (h *MemoryHandler) update(c *gin.Context) {
	var id MemoryIDRequest
	if err := c.ShouldBindUri(&id); err != nil {
		response.BindFailure(c, err, false)
		return
	}
	var request MemoryUpdateRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		response.BindFailure(c, err, true)
		return
	}
	fields, err := request.Fields()
	if err != nil {
		response.Fail(c, response.CodeInvalidArgument, err.Error())
		return
	}
	if !h.ready(c) {
		return
	}
	if err := h.executeWrite(c, h.runUpdate, func() []uuid.UUID { return []uuid.UUID{uuid.MustParse(id.ID)} }, func() error { return h.service.Update(c.Request.Context(), nil, uuid.MustParse(id.ID), fields) }); err != nil {
		memoryFailure(c, err)
		return
	}
	response.Success(c, nil)
}

func (h *MemoryHandler) deleteOne(c *gin.Context) {
	var request MemoryIDRequest
	if err := c.ShouldBindUri(&request); err != nil {
		response.BindFailure(c, err, false)
		return
	}
	if !h.ready(c) {
		return
	}
	if err := h.executeWrite(c, h.runDelete, func() []uuid.UUID { return []uuid.UUID{uuid.MustParse(request.ID)} }, func() error { return h.service.Delete(c.Request.Context(), nil, uuid.MustParse(request.ID)) }); err != nil {
		memoryFailure(c, err)
		return
	}
	response.Success(c, nil)
}

func (h *MemoryHandler) batchCreate(c *gin.Context) {
	var request MemoryBatchCreateRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		response.BindFailure(c, err, true)
		return
	}
	items := make([]Memory, 0, len(request.Items))
	for i, input := range request.Items {
		item, err := input.Model()
		if err != nil {
			response.Fail(c, response.CodeInvalidArgument, fmt.Sprintf("items[%d]: %s", i, err))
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
		memoryFailure(c, err)
		return
	}
	response.Success(c, memoryResponses(items))
}

func (h *MemoryHandler) batchUpdate(c *gin.Context) {
	var request MemoryBatchUpdateRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		response.BindFailure(c, err, true)
		return
	}
	updates := make(map[uuid.UUID]map[string]any, len(request.Items))
	for i, item := range request.Items {
		fields, err := item.MemoryUpdateRequest.Fields()
		if err != nil {
			response.Fail(c, response.CodeInvalidArgument, fmt.Sprintf("items[%d]: %s", i, err))
			return
		}
		id := uuid.MustParse(item.ID)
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
		memoryFailure(c, err)
		return
	}
	response.Success(c, nil)
}

func (h *MemoryHandler) batchDelete(c *gin.Context) {
	var request MemoryBatchDeleteRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		response.BindFailure(c, err, true)
		return
	}
	ids, err := parseIDs(request.IDs)
	if err != nil {
		response.Fail(c, response.CodeInvalidArgument, err.Error())
		return
	}
	if !h.ready(c) {
		return
	}
	if err := h.executeWrite(c, h.runDelete, func() []uuid.UUID { return ids }, func() error { return h.service.DeleteBatch(c.Request.Context(), nil, ids) }); err != nil {
		memoryFailure(c, err)
		return
	}
	response.Success(c, nil)
}

func (h *MemoryHandler) hardDeleteOne(c *gin.Context) {
	var request MemoryIDRequest
	if err := c.ShouldBindUri(&request); err != nil {
		response.BindFailure(c, err, false)
		return
	}
	id := uuid.MustParse(request.ID)
	if id == uuid.Nil {
		response.Fail(c, response.CodeInvalidArgument, "ID 不能是空 UUID")
		return
	}
	if !h.ready(c) {
		return
	}
	if err := h.executeWrite(c, h.runDelete, func() []uuid.UUID { return []uuid.UUID{id} }, func() error { return h.service.HardDelete(c.Request.Context(), nil, id) }); err != nil {
		memoryFailure(c, err)
		return
	}
	response.Success(c, nil)
}

func (h *MemoryHandler) batchHardDelete(c *gin.Context) {
	var request MemoryBatchDeleteRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		response.BindFailure(c, err, true)
		return
	}
	ids, err := parseIDs(request.IDs)
	if err != nil {
		response.Fail(c, response.CodeInvalidArgument, err.Error())
		return
	}
	if !h.ready(c) {
		return
	}
	if err := h.executeWrite(c, h.runDelete, func() []uuid.UUID { return ids }, func() error { return h.service.HardDeleteBatch(c.Request.Context(), nil, ids) }); err != nil {
		memoryFailure(c, err)
		return
	}
	response.Success(c, nil)
}

func (h *MemoryHandler) ready(c *gin.Context) bool {
	if h.service == nil {
		response.Fail(c, response.CodeServiceUnavailable, "未配置记忆数据库连接")
		return false
	}
	return true
}

func memoryFailure(c *gin.Context, err error) {
	response.ServiceFailure(c, err, codeMemoryNotFound)
}

func parseIDs(values []string) ([]uuid.UUID, error) {
	ids := make([]uuid.UUID, 0, len(values))
	seen := make(map[uuid.UUID]bool, len(values))
	for _, value := range values {
		id, err := uuid.Parse(value)
		if err != nil || id == uuid.Nil || seen[id] {
			return nil, errors.New("ids 必须是有效且不重复的非空 UUID")
		}
		seen[id] = true
		ids = append(ids, id)
	}
	return ids, nil
}

func (h *MemoryHandler) executeWrite(c *gin.Context, run writeRunner, ids func() []uuid.UUID, write func() error) error {
	if run == nil {
		return apperr.New(apperr.CodeServiceUnavailable, "未配置图写编排", nil)
	}
	return run(c.Request.Context(), ids, write)
}
