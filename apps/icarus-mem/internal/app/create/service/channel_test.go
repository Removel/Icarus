package service

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/create/dto"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/channel"
)

func TestChannelCreateServiceWrites(t *testing.T) {
	for _, batch := range []bool{false, true} {
		db, tx := createTestDB(t)
		svc := NewChannelCreateService(db, channel.NewChannelService(channel.NewChannelRepository(nil)), new(testGraphWriter), 5000000000)

		var createCount int
		if err := db.Callback().Create().After("gorm:create").Register("test:channel_create", func(db *gorm.DB) {
			if db.Statement.ConnPool != tx {
				t.Fatal("必须使用同一事务")
			}
			createCount++
		}); err != nil {
			t.Fatal(err)
		}

		if !batch {
			res, err := svc.CreateChannel(context.Background(), dto.ChannelCreateRequest{Name: "项目A", Description: "讨论A"})
			if err != nil {
				t.Fatalf("CreateChannel 失败: %v", err)
			}
			if res.Channel.ID.Version() != 7 || res.Channel.Name != "项目A" || res.Channel.Status != "active" {
				t.Fatalf("响应异常: %+v", res)
			}
		} else {
			items, err := svc.CreateChannelBatch(context.Background(), []dto.ChannelCreateRequest{
				{Name: "项目A", Description: "讨论A"},
				{Name: "项目B", Description: "讨论B"},
			})
			if err != nil {
				t.Fatalf("CreateChannelBatch 失败: %v", err)
			}
			if len(items) != 2 || items[0].Channel.ID == items[1].Channel.ID {
				t.Fatalf("批量创建结果异常: %+v", items)
			}
		}
		if createCount == 0 || tx.begins != 1 || tx.commits != 1 || tx.rollbacks != 0 {
			t.Fatalf("事务生命周期异常: writes=%d tx=%+v", createCount, tx)
		}
	}
}

func TestChannelCreateServiceGuardsAndConflicts(t *testing.T) {
	// 缺少依赖
	if _, err := NewChannelCreateService(nil, nil, new(testGraphWriter), 5000000000).CreateChannel(context.Background(), dto.ChannelCreateRequest{Name: "a", Description: "b"}); err == nil {
		t.Fatal("nil 依赖必须报错")
	} else if code, _, _, _ := apperr.Resolve(err, apperr.CodeResourceNotFound); code != apperr.CodeServiceUnavailable {
		t.Fatalf("期望 900002，实际 %d", code)
	}

	// 批量长度校验
	db, tx := createTestDB(t)
	svc := NewChannelCreateService(db, channel.NewChannelService(channel.NewChannelRepository(nil)), new(testGraphWriter), 5000000000)
	if _, err := svc.CreateChannelBatch(context.Background(), nil); err == nil || tx.begins != 0 {
		t.Fatalf("空批量不能开事务: %v", err)
	}
	tooMany := make([]dto.ChannelCreateRequest, 101)
	if _, err := svc.CreateChannelBatch(context.Background(), tooMany); err == nil || tx.begins != 0 {
		t.Fatalf("超限批量不能开事务: %v", err)
	}

	// 批内同名冲突必须在开启事务前拒绝
	_, err := svc.CreateChannelBatch(context.Background(), []dto.ChannelCreateRequest{
		{Name: "相同名称", Description: "1"},
		{Name: " 相同名称 ", Description: "2"},
	})
	code, _, details, _ := apperr.Resolve(err, apperr.CodeResourceNotFound)
	failure, ok := details.(*dto.CreateError)
	if code != apperr.CodeResourceConflict || !ok || failure.Stage != "validate" || failure.Outcome != "not_applied" ||
		len(failure.Issues) == 0 || failure.Issues[0].Path != "items[1].name" || tx.begins != 0 {
		t.Fatalf("批内同名应直接报 100005 且不开事务: code=%d details=%#v tx=%+v err=%v", code, details, tx, err)
	}

	// 事务内活跃同名查重命中 -> 100005 并回滚
	db, tx = createTestDB(t)
	svc = NewChannelCreateService(db, channel.NewChannelService(channel.NewChannelRepository(nil)), new(testGraphWriter), 5000000000)
	if err := db.Callback().Query().After("gorm:query").Register("test:dup_channel", func(db *gorm.DB) {
		if dest, ok := db.Statement.Dest.(*[]channel.Channel); ok {
			*dest = []channel.Channel{{ID: uuid.Must(uuid.NewV7()), Name: "已存在主题", Status: "active"}}
		}
	}); err != nil {
		t.Fatal(err)
	}
	_, err = svc.CreateChannelBatch(context.Background(), []dto.ChannelCreateRequest{
		{Name: "新主题", Description: "1"},
		{Name: "已存在主题", Description: "2"},
	})
	code, _, details, _ = apperr.Resolve(err, apperr.CodeResourceNotFound)
	failure, ok = details.(*dto.CreateError)
	if code != apperr.CodeResourceConflict || !ok || failure.Issues[0].Path != "items[1].name" || tx.rollbacks != 1 || tx.commits != 0 {
		t.Fatalf("库内活跃同名应返回 100005 并回滚: code=%d details=%#v tx=%+v err=%v", code, details, tx, err)
	}

	// 数据库唯一约束兜底 -> 100005
	db, tx = createTestDB(t)
	svc = NewChannelCreateService(db, channel.NewChannelService(channel.NewChannelRepository(nil)), new(testGraphWriter), 5000000000)
	if err := db.Callback().Create().Before("gorm:create").Register("test:unique_err", func(db *gorm.DB) {
		if strings.Contains(db.Statement.Table, "channel") {
			_ = db.AddError(gorm.ErrDuplicatedKey)
		}
	}); err != nil {
		t.Fatal(err)
	}
	_, err = svc.CreateChannel(context.Background(), dto.ChannelCreateRequest{Name: "并发主题", Description: "desc"})
	code, _, details, _ = apperr.Resolve(err, apperr.CodeResourceNotFound)
	failure, ok = details.(*dto.CreateError)
	if code != apperr.CodeResourceConflict || !ok || failure.Outcome != "rolled_back" || tx.rollbacks != 1 {
		t.Fatalf("DB 唯一约束冲突应兜底返回 100005 并回滚: code=%d details=%#v tx=%+v err=%v", code, details, tx, err)
	}

	// 真实 PostgreSQL 23505 驱动错误兜底 -> 100005
	db, tx = createTestDB(t)
	svc = NewChannelCreateService(db, channel.NewChannelService(channel.NewChannelRepository(nil)), new(testGraphWriter), 5000000000)
	if err := db.Callback().Create().Before("gorm:create").Register("test:pg_23505", func(db *gorm.DB) {
		if strings.Contains(db.Statement.Table, "channel") {
			_ = db.AddError(&pgconn.PgError{Code: "23505", Message: "duplicate key value violates unique constraint"})
		}
	}); err != nil {
		t.Fatal(err)
	}
	_, err = svc.CreateChannel(context.Background(), dto.ChannelCreateRequest{Name: "并发主题2", Description: "desc"})
	code, _, details, _ = apperr.Resolve(err, apperr.CodeResourceNotFound)
	failure, ok = details.(*dto.CreateError)
	if code != apperr.CodeResourceConflict || !ok || failure.Outcome != "rolled_back" || tx.rollbacks != 1 {
		t.Fatalf("PostgreSQL 23505 唯一约束冲突应映射 100005: code=%d details=%#v tx=%+v err=%v", code, details, tx, err)
	}
}
