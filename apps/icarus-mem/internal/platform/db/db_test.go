package db

import (
	"testing"

	gormlogger "gorm.io/gorm/logger"
)

func TestOpenConfigEnablesTranslateError(t *testing.T) {
	cfg := openConfig(gormlogger.Warn)
	if !cfg.TranslateError {
		t.Fatal("PostgreSQL GORM 配置必须启用 TranslateError，以便将 23505/23503 翻译为 gorm 冲突哨兵")
	}
}
