package logic

import (
	"strings"
	"unicode/utf8"

	"github.com/Removel/Icarus/apps/backend/common"
	"github.com/Removel/Icarus/apps/backend/services/agentmanage/rpc/internal/config"
	"github.com/Removel/Icarus/apps/backend/services/agentmanage/rpc/internal/model"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

var validate = common.NewValidator()

func deviceID(raw string) (string, error) {
	if validate.Var(raw, "uuid4_rfc4122") != nil {
		return "", status.Error(codes.InvalidArgument, "实例 ID 无效")
	}
	return strings.ToLower(raw), nil
}

func instance(raw, name, endpoint string, allowed map[string]bool) (model.Instance, error) {
	id, err := deviceID(raw)
	if err != nil {
		return model.Instance{}, err
	}
	name = strings.TrimSpace(name)
	root := config.Root(endpoint)
	if name == "" || utf8.RuneCountInString(name) > 128 || strings.ContainsRune(name, 0) || root == "" || !allowed[root] {
		return model.Instance{}, status.Error(codes.InvalidArgument, "实例名称或地址无效")
	}
	return model.Instance{DeviceID: id, Name: name, Endpoint: root, Enabled: true}, nil
}
