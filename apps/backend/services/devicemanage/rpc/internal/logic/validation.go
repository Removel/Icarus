package logic

import (
	"encoding/hex"
	"strings"
	"unicode/utf8"

	"github.com/Removel/Icarus/apps/backend/common"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

var validate = common.NewValidator()

func deviceID(raw string) (string, error) {
	if validate.Var(raw, "uuid4_rfc4122") != nil {
		return "", status.Error(codes.InvalidArgument, "设备 ID 无效")
	}
	return strings.ToLower(raw), nil
}

func deviceName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" || utf8.RuneCountInString(name) > 128 || strings.ContainsRune(name, 0) {
		return "", status.Error(codes.InvalidArgument, "设备名称无效")
	}
	return name, nil
}

func initialName(raw string) (string, error) {
	if raw == "" {
		return "未命名设备", nil
	}
	return deviceName(raw)
}

func sessionHash(raw string) error {
	decoded, err := hex.DecodeString(raw)
	if err != nil || len(decoded) != 32 {
		return status.Error(codes.InvalidArgument, "访问凭据摘要无效")
	}
	return nil
}
