// icarus-mem 是记忆服务的启动入口。
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/gin-gonic/gin"
	gormlogger "gorm.io/gorm/logger"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/channel"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/entity"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/event"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/knowledge"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/link"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/memory"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/rule"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/platform/config"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/platform/db"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "icarus-mem: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	configPath := flag.String("config", "", "YAML 配置文件路径")
	flag.Parse()

	// 先读取并校验配置，配置错误时不启动服务。
	cfg, err := config.Load(*configPath)
	if err != nil {
		return err
	}

	var (
		memoryService    *memory.MemoryService
		entityService    *entity.EntityService
		eventService     *event.EventService
		ruleService      *rule.RuleService
		knowledgeService *knowledge.KnowledgeService
		linkService      *link.LinkService
		channelService   *channel.ChannelService
	)
	// 配置了 DSN 才连接 PostgreSQL，并依次装配 repo 和 service。
	if cfg.Database.DSN != "" {
		level := gormlogger.Warn
		switch cfg.Log.Level {
		case "debug":
			level = gormlogger.Info
		case "error":
			level = gormlogger.Error
		}

		connection, err := db.Open(cfg.Database.DSN, level)
		if err != nil {
			return err
		}
		pool, err := connection.DB()
		if err != nil {
			return fmt.Errorf("获取数据库连接池: %w", err)
		}
		defer func() {
			if err := pool.Close(); err != nil {
				fmt.Fprintf(os.Stderr, "关闭数据库连接池: %v\n", err)
			}
		}()
		memoryService = memory.NewMemoryService(memory.NewMemoryRepository(connection))
		entityService = entity.NewEntityService(entity.NewEntityRepository(connection))
		eventService = event.NewEventService(event.NewEventRepository(connection))
		ruleService = rule.NewRuleService(rule.NewRuleRepository(connection))
		knowledgeService = knowledge.NewKnowledgeService(knowledge.NewKnowledgeRepository(connection))
		linkService = link.NewLinkService(link.NewLinkRepository(connection))
		channelService = channel.NewChannelService(channel.NewChannelRepository(connection))
	}

	// 使用 Gin 默认中间件，注册七张表的独立 CRUD 接口。
	router := gin.Default()
	if err := router.SetTrustedProxies(nil); err != nil {
		return fmt.Errorf("配置可信代理: %w", err)
	}
	memory.NewMemoryHandler(memoryService).RegisterRoutes(router)
	entity.NewEntityHandler(entityService).RegisterRoutes(router)
	event.NewEventHandler(eventService).RegisterRoutes(router)
	rule.NewRuleHandler(ruleService).RegisterRoutes(router)
	knowledge.NewKnowledgeHandler(knowledgeService).RegisterRoutes(router)
	link.NewLinkHandler(linkService).RegisterRoutes(router)
	channel.NewChannelHandler(channelService).RegisterRoutes(router)

	if err := router.Run(cfg.Addr()); err != nil {
		return fmt.Errorf("启动 HTTP 服务: %w", err)
	}
	return nil
}
