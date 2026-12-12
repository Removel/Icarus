package model

import (
	"log"
	"strings"
	"testing"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// 不连接数据库，检查 PostgreSQL 方言生成的表名、查询条件和冲突策略。
func TestIdentityPostgresStatements(t *testing.T) {
	var sql strings.Builder
	db, err := gorm.Open(postgres.Open(""), &gorm.Config{
		DryRun:                 true,
		DisableAutomaticPing:   true,
		SkipDefaultTransaction: true,
		Logger:                 logger.New(log.New(&sql, "", 0), logger.Config{LogLevel: logger.Info}),
	})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	identities := NewIdentityModel(db)
	if err := identities.InitIdentity(t.Context(), "alice", "test-hash"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(sql.String(), `INSERT INTO "identity"`) || !strings.Contains(sql.String(), `ON CONFLICT ("identity_type") DO NOTHING`) {
		t.Fatalf("初始化不应覆盖已有用户：%s", sql.String())
	}

	sql.Reset()
	if _, err := identities.FindUserByUsername(t.Context(), "alice"); err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{`FROM "identity"`, `"identity_type" = 'user'`, `"username" = 'alice'`} {
		if !strings.Contains(sql.String(), part) {
			t.Fatalf("查询缺少 %s：%s", part, sql.String())
		}
	}
}
