// Package testutil 为后端集成测试提供隔离的 PostgreSQL schema。
package testutil

import (
	"os"
	"strings"
	"testing"

	"github.com/Removel/Icarus/apps/backend/common"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// Postgres 在独立事务中应用指定迁移，测试结束时连同 schema 一起回滚。
func Postgres(t *testing.T, migration string) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("ICARUS_BACKEND_TEST_PG_DSN")
	if dsn == "" {
		t.Skip("仅使用显式指定的隔离 PostgreSQL 测试库")
	}
	sql, err := os.ReadFile(migration)
	if err != nil {
		t.Fatal(err)
	}
	db, err := common.OpenPostgres(dsn, "")
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pool.Close() })
	tx := db.Begin()
	if tx.Error != nil {
		t.Fatal(tx.Error)
	}
	t.Cleanup(func() { tx.Rollback() })
	schema := "test_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	for _, statement := range []string{"CREATE SCHEMA " + schema, "SET LOCAL search_path TO " + schema, string(sql)} {
		if err := tx.Exec(statement).Error; err != nil {
			t.Fatal(err)
		}
	}
	return tx
}
