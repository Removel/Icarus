package model

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/Removel/Icarus/apps/backend/common"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

const (
	loginTTL    = 30 * 24 * time.Hour
	renewWindow = 7 * 24 * time.Hour
	loginPrefix = "auth:login:"
)

type LoginModel struct {
	client *redis.Client
}

func NewLoginModel(client *redis.Client) *LoginModel {
	return &LoginModel{client: client}
}

func loginKey(deviceID string) string {
	return loginPrefix + strings.ToLower(deviceID)
}

func (m *LoginModel) SetLogin(ctx context.Context, deviceID, accessKey string) error {
	return m.client.Set(ctx, loginKey(deviceID), accessKey, loginTTL).Err()
}

// 将比对和续期放在同一次 Redis 操作中，避免给并发登录的新凭据续期。
var checkLogin = redis.NewScript(`
local current = redis.call('GET', KEYS[1])
if not current then return nil end
if current ~= ARGV[1] then return 0 end
local ttl = redis.call('PTTL', KEYS[1])
if ttl >= 0 and ttl <= tonumber(ARGV[2]) then
  redis.call('PEXPIRE', KEYS[1], ARGV[3])
end
return 1
`)

func (m *LoginModel) CheckLogin(ctx context.Context, deviceID, accessKey string) (bool, error) {
	valid, err := checkLogin.Run(ctx, m.client, []string{loginKey(deviceID)}, accessKey, renewWindow.Milliseconds(), loginTTL.Milliseconds()).Bool()
	if errors.Is(err, redis.Nil) {
		return false, common.ErrLoginExpired
	}
	return valid, err
}

// 旧退出请求不能删除重新登录后的新凭据。
var deleteLogin = redis.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return 0 end
return redis.call('DEL', KEYS[1])
`)

func (m *LoginModel) DeleteLogin(ctx context.Context, deviceID, accessKey string) (bool, error) {
	return deleteLogin.Run(ctx, m.client, []string{loginKey(deviceID)}, accessKey).Bool()
}

func (m *LoginModel) RevokeLogin(ctx context.Context, deviceID string) error {
	return m.client.Del(ctx, loginKey(deviceID)).Err()
}

// ListLogins 仅列出用户登录设备，不读取访问密钥或刷新 TTL。
func (m *LoginModel) ListLogins(ctx context.Context) ([]string, error) {
	var ids []string
	it := m.client.Scan(ctx, 0, loginPrefix+"*", 100).Iterator()
	for it.Next(ctx) {
		id := strings.TrimPrefix(it.Val(), loginPrefix)
		parsed, err := uuid.Parse(id)
		if err == nil && parsed.Version() == 4 && parsed.Variant() == uuid.RFC4122 && parsed.String() == id {
			ids = append(ids, id)
		}
	}
	if err := it.Err(); err != nil {
		return nil, err
	}
	slices.Sort(ids)
	return slices.Compact(ids), nil
}
