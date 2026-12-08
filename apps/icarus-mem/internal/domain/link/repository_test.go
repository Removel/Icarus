package link

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestLinkRepositoryBatchGuards(t *testing.T) {
	if err := NewLinkRepository(nil).UpdateBatch(context.Background(), nil, nil); err == nil {
		t.Fatal("应拒绝空批量更新")
	}
}

func TestLinkRepositoryHardDelete(t *testing.T) {
	tx, err := gorm.Open(postgres.Open("host=127.0.0.1 port=1 dbname=test"), &gorm.Config{
		DryRun: true, DisableAutomaticPing: true, SkipDefaultTransaction: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	var sql string
	if err := tx.Callback().Delete().After("gorm:delete").Register("test:capture", func(db *gorm.DB) {
		sql = db.Statement.SQL.String()
		db.RowsAffected = 1
	}); err != nil {
		t.Fatal(err)
	}
	repo := NewLinkRepository(nil)
	id := uuid.MustParse("01900000-0000-7000-8000-000000000001")
	ctx := context.Background()
	if err := repo.HardDelete(ctx, tx, id); err != nil || !strings.HasPrefix(sql, `DELETE FROM "link" WHERE id = $1`) {
		t.Fatalf("单条硬删除没有使用传入连接或 DELETE: %s, %v", sql, err)
	}
	if err := repo.HardDeleteBatch(ctx, tx, []uuid.UUID{id}); err != nil || !strings.HasPrefix(sql, `DELETE FROM "link" WHERE id IN ($1)`) {
		t.Fatalf("批量硬删除不正确: %s, %v", sql, err)
	}
	if err := repo.HardDeleteBatch(ctx, tx, nil); !errors.Is(err, gorm.ErrEmptySlice) {
		t.Fatalf("必须拒绝空批量硬删除: %v", err)
	}
}

func TestLinkRepositoryFindActiveDuplicates(t *testing.T) {
	tx, err := gorm.Open(postgres.Open("host=127.0.0.1 port=1 dbname=test"), &gorm.Config{
		DryRun: true, DisableAutomaticPing: true, SkipDefaultTransaction: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	var sql string
	var vars []any
	if err := tx.Callback().Query().After("gorm:query").Register("test:capture", func(db *gorm.DB) {
		sql = db.Statement.SQL.String()
		vars = append([]any(nil), db.Statement.Vars...)
	}); err != nil {
		t.Fatal(err)
	}

	repo := NewLinkRepository(nil)
	ctx := context.Background()

	if items, err := repo.FindActiveDuplicates(ctx, tx, nil); err != nil || len(items) != 0 {
		t.Fatalf("空列表期望空切片: items=%v err=%v", items, err)
	}
	if _, err := repo.FindActiveDuplicates(ctx, tx, []LinkKey{{FromKind: "bad"}}); !errors.Is(err, gorm.ErrInvalidData) {
		t.Fatalf("非法 LinkKey 必须拒绝: %v", err)
	}
	tooMany := make([]LinkKey, 101)
	id1 := uuid.MustParse("01900000-0000-7000-8000-000000000001")
	id2 := uuid.MustParse("01900000-0000-7000-8000-000000000002")
	for i := range tooMany {
		tooMany[i] = LinkKey{FromKind: "memory", FromRef: id1, ToKind: "channel", ToRef: id2, Category: "membership"}
	}
	if _, err := repo.FindActiveDuplicates(ctx, tx, tooMany); !errors.Is(err, gorm.ErrInvalidData) {
		t.Fatalf("超过 100 条必须拒绝: %v", err)
	}

	keys := []LinkKey{
		{FromKind: "memory", FromRef: id1, ToKind: "channel", ToRef: id2, Category: "membership"},
		{FromKind: "memory", FromRef: id2, ToKind: "memory", ToRef: id1, Category: "related"},
	}
	if _, err := repo.FindActiveDuplicates(ctx, tx, keys); err != nil {
		t.Fatalf("FindActiveDuplicates 失败: %v", err)
	}
	if !strings.Contains(sql, "status = $") || !strings.Contains(sql, "from_kind = $") || len(vars) != 11 {
		t.Fatalf("FindActiveDuplicates SQL 异常: sql=%s vars=%v", sql, vars)
	}
}

func TestLinkRepositoryGetBatchAndIncidentForUpdate(t *testing.T) {
	tx, err := gorm.Open(postgres.Open("host=127.0.0.1 port=1 dbname=test"), &gorm.Config{
		DryRun: true, DisableAutomaticPing: true, SkipDefaultTransaction: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	var sql string
	var vars []any
	if err := tx.Callback().Query().After("gorm:query").Register("test:capture", func(db *gorm.DB) {
		sql = db.Statement.SQL.String()
		vars = append([]any(nil), db.Statement.Vars...)
	}); err != nil {
		t.Fatal(err)
	}

	svc := NewLinkService(NewLinkRepository(tx))
	ctx := context.Background()

	if items, err := svc.GetBatchForUpdate(ctx, tx, nil); err != nil || len(items) != 0 {
		t.Fatalf("GetBatchForUpdate 空列表期望空切片: items=%v err=%v", items, err)
	}
	if _, err := svc.GetBatchForUpdate(ctx, tx, []uuid.UUID{uuid.Nil}); !errors.Is(err, gorm.ErrInvalidData) {
		t.Fatalf("GetBatchForUpdate Nil UUID 必须拒绝: %v", err)
	}
	tooMany := make([]uuid.UUID, 101)
	for i := range tooMany {
		tooMany[i] = uuid.Must(uuid.NewV7())
	}
	if _, err := svc.GetBatchForUpdate(ctx, tx, tooMany); !errors.Is(err, gorm.ErrInvalidData) {
		t.Fatalf("GetBatchForUpdate 超过 100 条必须拒绝: %v", err)
	}

	id2 := uuid.MustParse("01900000-0000-7000-8000-000000000002")
	id1 := uuid.MustParse("01900000-0000-7000-8000-000000000001")
	if _, err := svc.GetBatchForUpdate(ctx, tx, []uuid.UUID{id2, id1, id2}); err != nil {
		t.Fatalf("GetBatchForUpdate 失败: %v", err)
	}
	if !strings.Contains(sql, "FOR UPDATE") || !strings.Contains(sql, "ORDER BY id ASC") || strings.Contains(sql, "status") || len(vars) != 2 || vars[0] != id1 || vars[1] != id2 {
		t.Fatalf("GetBatchForUpdate SQL 异常: sql=%s vars=%v", sql, vars)
	}

	if items, err := svc.FindIncidentForUpdate(ctx, tx, "memory", nil, false); err != nil || len(items) != 0 {
		t.Fatalf("FindIncidentForUpdate 空端点期望空切片: items=%v err=%v", items, err)
	}
	if _, err := svc.FindIncidentForUpdate(ctx, tx, "bad", []uuid.UUID{id1}, false); !errors.Is(err, gorm.ErrInvalidData) {
		t.Fatalf("FindIncidentForUpdate 非法 kind 必须拒绝: %v", err)
	}
	if _, err := svc.FindIncidentForUpdate(ctx, tx, "memory", []uuid.UUID{uuid.Nil}, false); !errors.Is(err, gorm.ErrInvalidData) {
		t.Fatalf("FindIncidentForUpdate Nil UUID 必须拒绝: %v", err)
	}

	sql = ""
	if _, err := svc.FindIncidentForUpdate(ctx, tx, "memory", []uuid.UUID{id2, id1, id2}, false); err != nil {
		t.Fatalf("FindIncidentForUpdate(includeDeleted=false) 失败: %v", err)
	}
	if !strings.Contains(sql, "FOR UPDATE") || !strings.Contains(sql, "ORDER BY id ASC") || !strings.Contains(sql, "status <> $") ||
		!strings.Contains(sql, "from_kind = $") || !strings.Contains(sql, "to_kind = $") {
		t.Fatalf("FindIncidentForUpdate(includeDeleted=false) SQL 异常: sql=%s vars=%v", sql, vars)
	}

	sql = ""
	if _, err := svc.FindIncidentForUpdate(ctx, tx, "channel", []uuid.UUID{id1}, true); err != nil {
		t.Fatalf("FindIncidentForUpdate(includeDeleted=true) 失败: %v", err)
	}
	if !strings.Contains(sql, "FOR UPDATE") || strings.Contains(sql, "status") {
		t.Fatalf("FindIncidentForUpdate(includeDeleted=true) 不应过滤 status: sql=%s", sql)
	}

	many := make([]uuid.UUID, 150)
	for i := range many {
		many[i] = uuid.Must(uuid.NewV7())
	}
	if _, err := svc.FindIncidentForUpdate(ctx, tx, "memory", many, true); err != nil {
		t.Fatalf("FindIncidentForUpdate 超过 100 个端点不应被拒绝: %v", err)
	}
}

func TestLinkRepositoryFindActiveIncident(t *testing.T) {
	tx, err := gorm.Open(postgres.Open("host=127.0.0.1 port=1 dbname=test"), &gorm.Config{
		DryRun: true, DisableAutomaticPing: true, SkipDefaultTransaction: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	var sql string
	if err := tx.Callback().Query().After("gorm:query").Register("test:capture", func(db *gorm.DB) {
		sql = db.Statement.SQL.String()
	}); err != nil {
		t.Fatal(err)
	}

	svc := NewLinkService(NewLinkRepository(tx))
	ctx := context.Background()
	id1 := uuid.MustParse("01900000-0000-7000-8000-000000000001")

	if items, err := svc.FindActiveIncident(ctx, nil, "memory", nil, nil, "both"); err != nil || len(items) != 0 {
		t.Fatalf("空列表期望空切片: %v %v", items, err)
	}
	if _, err := svc.FindActiveIncident(ctx, nil, "memory", []uuid.UUID{id1}, []string{"bad"}, "both"); !errors.Is(err, gorm.ErrInvalidData) {
		t.Fatalf("非法 category 必须拒绝: %v", err)
	}
	if _, err := svc.FindActiveIncident(ctx, nil, "memory", []uuid.UUID{id1}, []string{"evolution"}, "out"); err != nil {
		t.Fatalf("FindActiveIncident out 失败: %v", err)
	}
	if !strings.Contains(sql, "from_kind = $") || strings.Contains(sql, "to_kind = $") || !strings.Contains(sql, "category IN") || strings.Contains(sql, "FOR UPDATE") {
		t.Fatalf("FindActiveIncident out SQL 异常: sql=%s", sql)
	}

	sql = ""
	if _, err := svc.FindActiveIncident(ctx, nil, "channel", []uuid.UUID{id1}, []string{"membership"}, "in"); err != nil {
		t.Fatalf("FindActiveIncident in 失败: %v", err)
	}
	if !strings.Contains(sql, "to_kind = $") || strings.Contains(sql, "from_kind = $") {
		t.Fatalf("FindActiveIncident in SQL 异常: sql=%s", sql)
	}
}

func TestGetBatchAnyStatus(t *testing.T) {
	db, err := gorm.Open(postgres.Open("host=127.0.0.1 port=1 dbname=test"), &gorm.Config{DryRun: true, DisableAutomaticPing: true})
	if err != nil {
		t.Fatal(err)
	}
	var query string
	db.Callback().Query().After("gorm:query").Register("test:graph_read", func(tx *gorm.DB) { query = tx.Statement.SQL.String() })
	svc := NewLinkService(NewLinkRepository(db))
	if _, err := svc.GetBatchAnyStatus(context.Background(), nil, []uuid.UUID{uuid.Must(uuid.NewV7())}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(query, "id IN") || strings.Contains(query, "status") || strings.Contains(query, "FOR UPDATE") {
		t.Fatalf("图读回不得过滤状态或加锁: %s", query)
	}
	query = ""
	if rows, err := svc.GetBatchAnyStatus(context.Background(), nil, nil); err != nil || len(rows) != 0 || query != "" {
		t.Fatalf("空集合不得扫描: %v %v %s", rows, err, query)
	}
}
