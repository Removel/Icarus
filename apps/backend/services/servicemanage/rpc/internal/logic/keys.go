package logic

import (
	"crypto/cipher"

	"github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/internal/credential"
	"github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/internal/model"
	pb "github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/servicemanagepb"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func issueKey(row *model.Service, kind pb.KeyType, keyCipher cipher.AEAD) (string, error) {
	var key string
	switch kind {
	case pb.KeyType_KEY_TYPE_SERVICE:
		key = credential.Generate(credential.ServicePrefix)
		row.ServiceKeyHash = credential.Hash(key)
	case pb.KeyType_KEY_TYPE_USER:
		if !row.AllowUserControl && row.UserKeyHash == nil {
			return "", status.Error(codes.FailedPrecondition, "尚未开通用户控制权限")
		}
		if keyCipher == nil {
			return "", status.Error(codes.FailedPrecondition, "未配置 User Key 加密密钥")
		}
		key = credential.Generate(credential.UserPrefix)
		row.UserKeyHash = new(credential.Hash(key))
		// 在服务 ID 前绑定用途，防止同一服务的两种密文互换。
		row.UserKeyEncrypted = keyCipher.Seal(nil, nil, []byte(key), []byte("user:"+row.ServiceID))
	case pb.KeyType_KEY_TYPE_AGENT:
		if !row.AllowAgentControl && len(row.AgentKeyEncrypted) == 0 {
			return "", status.Error(codes.FailedPrecondition, "尚未开通 Agent 控制权限")
		}
		if keyCipher == nil {
			return "", status.Error(codes.FailedPrecondition, "未配置 Agent Key 加密密钥")
		}
		key = credential.Generate(credential.AgentPrefix)
		row.AgentKeyEncrypted = keyCipher.Seal(nil, nil, []byte(key), []byte(row.ServiceID))
	default:
		return "", status.Error(codes.InvalidArgument, "凭据类型无效")
	}
	return key, nil
}

// 关闭权限保留已有凭据，再次开启时不重新发放。
func issueMissingKeys(row *model.Service, keyCipher cipher.AEAD) (*pb.ServiceKeys, error) {
	keys := &pb.ServiceKeys{}
	var err error
	if row.ServiceKeyHash == "" {
		keys.ServiceKey, err = issueKey(row, pb.KeyType_KEY_TYPE_SERVICE, keyCipher)
		if err != nil {
			return nil, err
		}
	}
	if row.AllowUserControl && row.UserKeyHash == nil {
		keys.UserKey, err = issueKey(row, pb.KeyType_KEY_TYPE_USER, keyCipher)
		if err != nil {
			return nil, err
		}
	}
	if row.AllowAgentControl && len(row.AgentKeyEncrypted) == 0 {
		keys.AgentKey, err = issueKey(row, pb.KeyType_KEY_TYPE_AGENT, keyCipher)
		if err != nil {
			return nil, err
		}
	}
	if keys.ServiceKey == "" && keys.UserKey == "" && keys.AgentKey == "" {
		return nil, nil
	}
	return keys, nil
}
