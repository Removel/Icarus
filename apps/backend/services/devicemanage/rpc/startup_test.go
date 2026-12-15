package main

import (
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	pb "github.com/Removel/Icarus/apps/backend/services/devicemanage/rpc/devicemanagepb"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	health "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/status"
)

func TestDeviceManageStartup(t *testing.T) {
	// 在子进程中运行真实入口，避免 zRPC 的进程级信号处理影响测试进程。
	if os.Getenv("TEST_DEVICEMANAGE_SUBPROCESS") == "1" {
		main()
		return
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	path := filepath.Join(t.TempDir(), "devicemanage.yaml")
	cfg := "Name: devicemanage.test\nListenOn: " + addr + "\nDevServer:\n  Enabled: false\nPostgresDSN: host=127.0.0.1 dbname=icarus_test\nPairRedis:\n  Addr: 127.0.0.1:6379\n"
	if err := os.WriteFile(path, []byte(cfg), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestDeviceManageStartup$", "-f", path)
	cmd.Env = append(os.Environ(), "TEST_DEVICEMANAGE_SUBPROCESS=1", "ICARUS_BACKEND_MANAGER_KEY=test-manager", "ICARUS_BACKEND_ACCESS_RPC_KEY=test-access")
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		cmd.Process.Signal(syscall.SIGTERM)
		if err := cmd.Wait(); err != nil {
			t.Errorf("服务退出异常: %v", err)
		}
	}()
	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	healthClient := health.NewHealthClient(conn)
	res, err := healthClient.Check(ctx, &health.HealthCheckRequest{}, grpc.WaitForReady(true))
	if err != nil || res.GetStatus() != health.HealthCheckResponse_SERVING {
		t.Errorf("标准健康检查失败：%v %v", res, err)
	}
	if _, err := healthClient.List(ctx, &health.HealthListRequest{}); err != nil {
		t.Errorf("列出健康状态失败：%v", err)
	}
	// 用公开的方法路径调用，避免客户端和服务端同时生成错误的服务名而测试仍通过。
	err = conn.Invoke(ctx, "/devicemanage.DeviceManage/ListDevices", &pb.Empty{}, &pb.DeviceList{}, grpc.WaitForReady(true))
	if status.Code(err) != codes.Unauthenticated {
		t.Fatalf("匿名管理请求应拒绝：%v", err)
	}
}
