package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"

	"example.com/my-service/events"
	"example.com/my-service/handlers"
	"example.com/my-service/tools"
	"github.com/Removel/Icarus/sdk/go/service"
)

func main() {
	path := flag.String("f", "config.yaml", "配置文件路径，.env 从同一目录读取")
	report := flag.String("report", "", "仅上报一条观测事件并退出")
	flag.Parse()
	cfg, err := loadConfig(*path)
	if err != nil {
		log.Fatal(err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, cfg, *report); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context, cfg service.Config, report string) error {
	app, err := newApp(cfg)
	if err != nil {
		return err
	}
	if report != "" {
		id, err := events.Report(ctx, app, report)
		if err != nil {
			return err
		}
		fmt.Println(id)
		return nil
	}
	return app.Run(ctx)
}

// 示例按服务已配置的凭据启用。实际业务可以要求特定能力始终存在。
func newApp(cfg service.Config) (*service.Service, error) {
	app, err := service.New(cfg)
	if err != nil {
		return nil, err
	}
	if cfg.AgentKey != "" {
		if err := tools.Register(app); err != nil {
			return nil, err
		}
	}
	if cfg.UserKey != "" {
		if err := handlers.Register(app); err != nil {
			return nil, err
		}
	}
	return app, nil
}
