package rule

import (
	"log"
	"strings"
	"testing"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestRulePostgresStatements(t *testing.T) {
	var sql strings.Builder
	db, err := gorm.Open(postgres.Open(""), &gorm.Config{
		DryRun: true, DisableAutomaticPing: true, SkipDefaultTransaction: true,
		Logger: logger.New(log.New(&sql, "", 0), logger.Config{LogLevel: logger.Info}),
	})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	m, err := Open(db, map[string]string{"mem": "http://localhost"})
	if err != nil {
		t.Fatal(err)
	}
	r := Rule{Action: "mem.list", Target: "mem", Method: "GET", Path: "/v1/items"}
	if err := m.Create(t.Context(), r); err != nil {
		t.Fatal(err)
	}
	if err := m.Delete(t.Context(), r.Action); err != nil {
		t.Fatal(err)
	}
	for _, fragment := range []string{`FROM "proxy_rule"`, `INSERT INTO "proxy_rule"`, `ON CONFLICT ("action") DO UPDATE`, `"enabled"="excluded"."enabled"`, `"updated_at"=now()`, `DELETE FROM "proxy_rule" WHERE action = 'mem.list'`} {
		if !strings.Contains(sql.String(), fragment) {
			t.Fatalf("缺少 %s：%s", fragment, sql.String())
		}
	}
}
