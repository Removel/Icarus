// Package db 使用 GORM 连接 PostgreSQL，不执行建表或迁移。
package db

import (
	"fmt"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

func openConfig(logLevel gormlogger.LogLevel) *gorm.Config {
	return &gorm.Config{
		Logger:         gormlogger.Default.LogMode(logLevel),
		TranslateError: true,
	}
}

// Open 使用 PostgreSQL 驱动建立连接，由 GORM 默认的自动 Ping 检查连通性。
func Open(dsn string, logLevel gormlogger.LogLevel) (*gorm.DB, error) {
	connection, err := gorm.Open(postgres.Open(dsn), openConfig(logLevel))
	if err != nil {
		// GORM 在自动 Ping 失败时仍可能返回已创建的连接池。
		if connection != nil {
			if pool, poolErr := connection.DB(); poolErr == nil {
				_ = pool.Close()
			}
		}
		return nil, fmt.Errorf("连接 PostgreSQL: %w", err)
	}
	return connection, nil
}
