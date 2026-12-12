package model

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

const (
	loginTTL    = 30 * 24 * time.Hour
	renewWindow = 7 * 24 * time.Hour
	PairKeyTTL  = 5 * time.Minute
)

type Login struct {
	IdentityType string
	DeviceID     string
}

type LoginModel struct {
	client *redis.Client
}

func NewLoginModel(client *redis.Client) *LoginModel {
	return &LoginModel{client: client}
}

type loginSource struct{ kind, prefix string }

var (
	userLogins   = loginSource{"user", "auth:login:"}
	agentLogins  = loginSource{"agent", "auth:agent:"}
	loginSources = [...]loginSource{userLogins, agentLogins}
)

func (s loginSource) key(deviceID string) string {
	return s.prefix + strings.ToLower(deviceID)
}

func loginKey(identityType, deviceID string) (string, error) {
	for _, source := range loginSources {
		if source.kind == identityType {
			return source.key(deviceID), nil
		}
	}
	return "", errors.New("未知登录身份")
}

// SetLogin 同一设备重复登录时，一次 SET 同时替换密钥和有效期。
func (m *LoginModel) SetLogin(ctx context.Context, deviceID, accessKey string) error {
	return m.client.Set(ctx, userLogins.key(deviceID), accessKey, loginTTL).Err()
}

// 校验与续期必须原子执行，防止并发重新登录后，旧请求给新密钥续期。
var checkLogin = redis.NewScript(`
if redis.call('GET', KEYS[1]) == ARGV[1] then
    local ttl = redis.call('PTTL', KEYS[1])
    if ttl >= 0 and ttl <= tonumber(ARGV[2]) then
        redis.call('PEXPIRE', KEYS[1], ARGV[3])
    end
    return 'user'
end
if redis.call('GET', KEYS[2]) == ARGV[1] then return 'agent' end
return ''
`)

// CheckLogin 返回匹配的身份，空字符串表示凭据无效。Agent 登录态不滑动续期。
func (m *LoginModel) CheckLogin(ctx context.Context, deviceID, accessKey string) (string, error) {
	keys := []string{userLogins.key(deviceID), agentLogins.key(deviceID)}
	return checkLogin.Run(ctx, m.client, keys, accessKey, renewWindow.Milliseconds(), loginTTL.Milliseconds()).Text()
}

// 在同一次 Redis 操作中比对并删除，避免旧退出请求删除重新登录后的新凭据。
var deleteLogin = redis.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return 0 end
return redis.call('DEL', KEYS[1])
`)

func (m *LoginModel) DeleteLogin(ctx context.Context, identityType, deviceID, accessKey string) (bool, error) {
	key, err := loginKey(identityType, deviceID)
	if err != nil {
		return false, err
	}
	return deleteLogin.Run(ctx, m.client, []string{key}, accessKey).Bool()
}

// RevokeLogin 撤销指定身份在目标设备上的当前登录态。目标已下线也视为成功。
func (m *LoginModel) RevokeLogin(ctx context.Context, identityType, deviceID string) error {
	key, err := loginKey(identityType, deviceID)
	if err != nil {
		return err
	}
	return m.client.Del(ctx, key).Err()
}

// ListLogins 一轮扫描读取两类登录态的键名，排除配对密钥，不读取值或续期。
func (m *LoginModel) ListLogins(ctx context.Context) ([]Login, error) {
	var devices [len(loginSources)][]string
	it := m.client.Scan(ctx, 0, "auth:[la]*:*", 100).Iterator()
	for it.Next(ctx) {
		for i, source := range loginSources {
			id, ok := strings.CutPrefix(it.Val(), source.prefix)
			if !ok {
				continue
			}
			parsed, err := uuid.Parse(id)
			if err == nil && parsed.Version() == 4 && parsed.Variant() == uuid.RFC4122 && parsed.String() == id {
				devices[i] = append(devices[i], id)
			}
			break
		}
	}
	if err := it.Err(); err != nil {
		return nil, err
	}

	// SCAN 顺序不固定且可能重复。保持用户在前，组内按设备 ID 排序并去重。
	var logins []Login
	for i, ids := range devices {
		slices.Sort(ids)
		for _, id := range slices.Compact(ids) {
			logins = append(logins, Login{IdentityType: loginSources[i].kind, DeviceID: id})
		}
	}
	return logins, nil
}

func pairKey(key string) string { return "auth:pair:" + key }

func (m *LoginModel) SetPairKey(ctx context.Context, key string) error {
	return m.client.Set(ctx, pairKey(key), "1", PairKeyTTL).Err()
}

// 只在配对密钥有效时替换 Agent 登录态。写入和消费在 Redis 内一次完成。
var pairAgent = redis.NewScript(`
if redis.call('GET', KEYS[1]) ~= '1' then return 0 end
redis.call('SET', KEYS[2], ARGV[1])
redis.call('DEL', KEYS[1])
return 1
`)

func (m *LoginModel) PairAgent(ctx context.Context, key, deviceID, accessKey string) (bool, error) {
	keys := []string{pairKey(key), agentLogins.key(deviceID)}
	return pairAgent.Run(ctx, m.client, keys, accessKey).Bool()
}
