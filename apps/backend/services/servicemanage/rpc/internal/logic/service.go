package logic

import (
	"context"
	"errors"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/internal/model"
	pb "github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/servicemanagepb"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"gorm.io/gorm"
)

func serviceID(raw string) (string, error) {
	id, err := uuid.Parse(raw)
	if err != nil || len(raw) != 36 || id == uuid.Nil {
		return "", status.Error(codes.InvalidArgument, "服务 ID 无效")
	}
	return id.String(), nil
}

func serviceURL(raw string) *string {
	value := strings.TrimSpace(raw)
	if value == "" {
		return nil
	}
	return &value
}

var routeName = regexp.MustCompile(`^[a-z0-9_-]{1,128}$`)

func validServiceName(name string) bool {
	return name != "services" && name != "healthz" && routeName.MatchString(name)
}

func validateService(row *model.Service) error {
	row.ServiceName = strings.TrimSpace(row.ServiceName)
	if !validServiceName(row.ServiceName) {
		return status.Error(codes.InvalidArgument, "服务名需为 1 至 128 位小写字母、数字、连字符或下划线，且不能使用保留名称")
	}
	if row.URL == nil {
		if row.AllowAgentControl {
			return status.Error(codes.InvalidArgument, "允许 Agent 操作时必须提供服务地址")
		}
		return nil
	}
	u, err := url.Parse(*row.URL)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil || strings.ContainsAny(*row.URL, "?#") {
		return status.Error(codes.InvalidArgument, "请提供不含凭据、查询参数或片段的 HTTP(S) 服务地址")
	}
	return nil
}

// 代理与事件投递共用地址和心跳检查，各自决定操作权限。
func checkTarget(ctx context.Context, states *model.StatusStore, target *model.Service) error {
	if target.URL == nil || validateService(target) != nil {
		return status.Error(codes.FailedPrecondition, "目标服务未配置有效地址")
	}
	online, err := states.Online(ctx, target.ServiceID)
	if err != nil {
		return serviceError(err)
	}
	if !online {
		return status.Error(codes.FailedPrecondition, "目标服务离线")
	}
	return nil
}

func serviceView(row *model.Service, online bool) *pb.Service {
	view := &pb.Service{
		ServiceId: row.ServiceID, ServiceName: row.ServiceName,
		AllowAgentControl: row.AllowAgentControl, AllowUserControl: row.AllowUserControl,
		Enabled: row.Enabled, Online: row.Enabled && online,
		CreatedAt: row.CreatedAt.UTC().Format(time.RFC3339Nano),
		UpdatedAt: row.UpdatedAt.UTC().Format(time.RFC3339Nano),
	}
	if row.URL != nil {
		view.Url = *row.URL
	}
	return view
}

func serviceError(err error) error {
	switch {
	case errors.Is(err, gorm.ErrDuplicatedKey):
		return status.Error(codes.AlreadyExists, "服务名称或凭据已存在")
	case errors.Is(err, gorm.ErrRecordNotFound):
		return status.Error(codes.NotFound, "服务不存在")
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return status.FromContextError(err).Err()
	case status.Code(err) == codes.InvalidArgument, status.Code(err) == codes.FailedPrecondition:
		return err
	default:
		return status.Error(codes.Unavailable, "服务数据暂不可用")
	}
}
