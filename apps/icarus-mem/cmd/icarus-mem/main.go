// icarus-mem 是记忆服务的启动入口。
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"github.com/FalkorDB/falkordb-go/v2"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/util"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
	embeddingclient "github.com/Removel/Icarus/apps/icarus-mem/internal/platform/embedding"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/platform/graphstore"
	"os"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"

	createhandler "github.com/Removel/Icarus/apps/icarus-mem/internal/app/create/handler"
	createservice "github.com/Removel/Icarus/apps/icarus-mem/internal/app/create/service"
	deletehandler "github.com/Removel/Icarus/apps/icarus-mem/internal/app/delete/handler"
	deleteservice "github.com/Removel/Icarus/apps/icarus-mem/internal/app/delete/service"
	readhandler "github.com/Removel/Icarus/apps/icarus-mem/internal/app/read/handler"
	readservice "github.com/Removel/Icarus/apps/icarus-mem/internal/app/read/service"
	updatehandler "github.com/Removel/Icarus/apps/icarus-mem/internal/app/update/handler"
	updateservice "github.com/Removel/Icarus/apps/icarus-mem/internal/app/update/service"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/channel"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/entity"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/event"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/knowledge"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/link"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/memory"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/rule"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/platform/config"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/platform/db"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/platform/docstore"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/response"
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

	var connection *gorm.DB
	// 配置了 DSN 才连接 PostgreSQL；事务由 app 用例编排。
	if cfg.Database.DSN != "" {
		level := gormlogger.Warn
		switch cfg.Log.Level {
		case "debug":
			level = gormlogger.Info
		case "error":
			level = gormlogger.Error
		}

		connection, err = db.Open(cfg.Database.DSN, level)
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
	}

	var docStore docstore.DocumentStore
	if strings.TrimSpace(cfg.Wiki.Dir) != "" {
		docStore, err = docstore.NewLocalGitStore(docstore.StoreConfig{
			RootDir: cfg.Wiki.Dir, MaxFileBytes: cfg.Wiki.MaxFileBytes,
			GitAuthorName: cfg.Wiki.GitAuthorName, GitAuthorEmail: cfg.Wiki.GitAuthorEmail,
		})
		if err != nil {
			return fmt.Errorf("初始化知识文档存储: %w", err)
		}
	}

	// 使用统一业务错误与 panic 恢复中间件，分别注册单表和业务编排路由。
	router := gin.New()
	router.Use(gin.Logger(), response.RecoveryMiddleware(), response.ErrorMiddleware())
	if err := router.SetTrustedProxies(nil); err != nil {
		return fmt.Errorf("配置可信代理: %w", err)
	}
	graph, err := openGraph(context.Background(), connection, cfg.FalkorDB)
	if err != nil {
		return err
	}
	var graphDependency graphWriter
	if graph != nil {
		defer graph.Close()
		graphDependency = graph
	}
	var embedder util.Embedder
	if cfg.Embedding.URL != "" {
		client, err := embeddingclient.NewClient(cfg.Embedding, nil)
		if err != nil {
			return err
		}
		embedder = client
	}
	registerRoutes(router, connection, docStore, graphDependency, cfg.FalkorDB.OperationTimeout, embedder)

	if err := router.Run(cfg.Addr()); err != nil {
		return fmt.Errorf("启动 HTTP 服务: %w", err)
	}
	return nil
}

type graphWriter interface {
	Exec(context.Context, string, map[string]any) (*falkordb.QueryResult, error)
}

func openGraph(ctx context.Context, connection *gorm.DB, cfg config.FalkorDB) (*graphstore.Client, error) {
	if connection == nil {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(ctx, cfg.OperationTimeout)
	defer cancel()
	client, err := graphstore.Open(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("初始化图存储失败: %w", err)
	}
	for _, label := range []string{"Memory", "Channel"} {
		if err := client.EnsureIndex(ctx, label, "id"); err != nil && !errors.Is(err, apperr.ErrGraphConflict) {
			client.Close()
			return nil, fmt.Errorf("初始化图索引失败: %w", err)
		}
	}
	return client, nil
}

// registerRoutes 在组合入口装配依赖，两个前缀只在此处设置，不保留旧根路径别名。
func registerRoutes(router gin.IRouter, connection *gorm.DB, docStore docstore.DocumentStore, graph graphWriter, graphTimeout time.Duration, embedder util.Embedder) {
	var (
		memoryService          *memory.MemoryService
		entityService          *entity.EntityService
		eventService           *event.EventService
		ruleService            *rule.RuleService
		knowledgeService       *knowledge.KnowledgeService
		linkService            *link.LinkService
		channelService         *channel.ChannelService
		eventCreateService     *createservice.EventCreateService
		ruleCreateService      *createservice.RuleCreateService
		entityCreateService    *createservice.EntityCreateService
		channelCreateService   *createservice.ChannelCreateService
		linkCreateService      *createservice.LinkCreateService
		recordCreateService    *createservice.RecordCreateService
		memoryDeleteService    *deleteservice.MemoryDeleteService
		channelDeleteService   *deleteservice.ChannelDeleteService
		linkDeleteService      *deleteservice.LinkDeleteService
		memoryUpdateService    *updateservice.MemoryUpdateService
		knowledgeUpdateService *updateservice.KnowledgeUpdateService
		channelUpdateService   *updateservice.ChannelUpdateService
		linkUpdateService      *updateservice.LinkUpdateService
		lifecycleUpdateService *updateservice.LifecycleService
		readService            *readservice.ReadService
		searchService          *readservice.SearchService
		graphReadService       *readservice.GraphReadService
	)
	if connection != nil {
		memoryService = memory.NewMemoryService(memory.NewMemoryRepository(connection))
		entityService = entity.NewEntityService(entity.NewEntityRepository(connection))
		eventService = event.NewEventService(event.NewEventRepository(connection))
		ruleService = rule.NewRuleService(rule.NewRuleRepository(connection))
		knowledgeService = knowledge.NewKnowledgeService(knowledge.NewKnowledgeRepository(connection))
		linkService = link.NewLinkService(link.NewLinkRepository(connection))
		channelService = channel.NewChannelService(channel.NewChannelRepository(connection))
		eventCreateService = createservice.NewEventCreateService(connection, memoryService, eventService, graph, graphTimeout, embedder)
		ruleCreateService = createservice.NewRuleCreateService(connection, memoryService, ruleService, graph, graphTimeout, embedder)
		entityCreateService = createservice.NewEntityCreateService(connection, memoryService, entityService, graph, graphTimeout, embedder)
		channelCreateService = createservice.NewChannelCreateService(connection, channelService, graph, graphTimeout)
		linkCreateService = createservice.NewLinkCreateService(connection, memoryService, channelService, linkService, graph, graphTimeout)
		recordCreateService = createservice.NewRecordCreateService(connection, memoryService, channelService, eventService, ruleService, entityService, linkService, graph, graphTimeout, embedder)
		channelDeleteService = deleteservice.NewChannelDeleteService(connection, channelService, linkService, graph, graphTimeout)
		linkDeleteService = deleteservice.NewLinkDeleteService(connection, linkService, graph, graphTimeout)
		memoryUpdateService = updateservice.NewMemoryUpdateService(connection, memoryService, eventService, ruleService, entityService, graph, graphTimeout, embedder)
		channelUpdateService = updateservice.NewChannelUpdateService(connection, channelService, graph, graphTimeout)
		linkUpdateService = updateservice.NewLinkUpdateService(connection, memoryService, channelService, linkService, graph, graphTimeout)
		lifecycleUpdateService = updateservice.NewLifecycleService(connection, memoryService, updateservice.DefaultLifecyclePolicy(), graph, graphTimeout)
		searchService = readservice.NewSearchService(connection, memoryService, channelService, eventService, ruleService, entityService, knowledgeService, linkService, embedder)
		graphReadService = readservice.NewGraphReadService(connection, memoryService, channelService, eventService, ruleService, entityService, knowledgeService, linkService)
	}
	knowledgeCreateService := createservice.NewKnowledgeCreateService(connection, memoryService, knowledgeService, docStore, graph, graphTimeout, embedder)
	recordKnowledgeService := createservice.NewRecordKnowledgeService(connection, memoryService, channelService, knowledgeService, linkService, docStore, graph, graphTimeout, embedder)
	memoryDeleteService = deleteservice.NewMemoryDeleteService(connection, memoryService, eventService, ruleService, entityService, knowledgeService, linkService, docStore, graph, graphTimeout)
	knowledgeUpdateService = updateservice.NewKnowledgeUpdateService(connection, memoryService, knowledgeService, docStore, graph, graphTimeout, embedder)
	readService = readservice.NewReadService(connection, memoryService, eventService, ruleService, entityService, knowledgeService, linkService, docStore)
	domainRoutes := router.Group("/api/domain")
	memory.NewMemoryHandler(memoryService, recordCreateService.RunDomainMemoryCreate, memoryUpdateService.RunDomainMemoryWrite, memoryDeleteService.RunDomainMemoryWrite).RegisterRoutes(domainRoutes)
	entity.NewEntityHandler(entityService, entityCreateService.RunDomainWrite, memoryUpdateService.RunDomainEntityWrite, memoryDeleteService.RunDomainEntityWrite).RegisterRoutes(domainRoutes)
	event.NewEventHandler(eventService, eventCreateService.RunDomainWrite, memoryUpdateService.RunDomainEventWrite, memoryDeleteService.RunDomainEventWrite).RegisterRoutes(domainRoutes)
	rule.NewRuleHandler(ruleService, ruleCreateService.RunDomainWrite, memoryUpdateService.RunDomainRuleWrite, memoryDeleteService.RunDomainRuleWrite).RegisterRoutes(domainRoutes)
	knowledge.NewKnowledgeHandler(knowledgeService, knowledgeCreateService.RunDomainWrite, knowledgeUpdateService.RunDomainWrite, memoryDeleteService.RunDomainKnowledgeWrite).RegisterRoutes(domainRoutes)
	link.NewLinkHandler(linkService, linkCreateService.RunDomainWrite, linkUpdateService.RunDomainWrite, linkDeleteService.RunDomainWrite).RegisterRoutes(domainRoutes)
	channel.NewChannelHandler(channelService, channelCreateService.RunDomainWrite, channelUpdateService.RunDomainWrite, channelDeleteService.RunDomainWrite).RegisterRoutes(domainRoutes)
	appRoutes := router.Group("/api/app")
	createhandler.NewEventCreateHandler(eventCreateService).RegisterRoutes(appRoutes)
	createhandler.NewRuleCreateHandler(ruleCreateService).RegisterRoutes(appRoutes)
	createhandler.NewEntityCreateHandler(entityCreateService).RegisterRoutes(appRoutes)
	createhandler.NewKnowledgeCreateHandler(knowledgeCreateService).RegisterRoutes(appRoutes)
	createhandler.NewChannelCreateHandler(channelCreateService).RegisterRoutes(appRoutes)
	createhandler.NewLinkCreateHandler(linkCreateService).RegisterRoutes(appRoutes)
	createhandler.NewRecordCreateHandler(recordCreateService).RegisterRoutes(appRoutes)
	createhandler.NewRecordKnowledgeHandler(recordKnowledgeService).RegisterRoutes(appRoutes)
	deletehandler.NewMemoryDeleteHandler(memoryDeleteService).RegisterRoutes(appRoutes)
	deletehandler.NewChannelDeleteHandler(channelDeleteService).RegisterRoutes(appRoutes)
	deletehandler.NewLinkDeleteHandler(linkDeleteService).RegisterRoutes(appRoutes)
	updatehandler.NewMemoryUpdateHandler(memoryUpdateService).RegisterRoutes(appRoutes)
	updatehandler.NewKnowledgeUpdateHandler(knowledgeUpdateService).RegisterRoutes(appRoutes)
	updatehandler.NewChannelUpdateHandler(channelUpdateService).RegisterRoutes(appRoutes)
	updatehandler.NewLinkUpdateHandler(linkUpdateService).RegisterRoutes(appRoutes)
	updatehandler.NewLifecycleHandler(lifecycleUpdateService).RegisterRoutes(appRoutes)
	readhandler.NewReadHandler(readService).RegisterRoutes(appRoutes)
	readhandler.NewSearchHandler(searchService).RegisterRoutes(appRoutes)
	readhandler.NewGraphReadHandler(graphReadService).RegisterRoutes(appRoutes)
}
