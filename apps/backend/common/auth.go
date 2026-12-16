package common

import (
	"context"
	"errors"
)

var (
	// ErrLoginExpired 表示设备没有仍未过期的登录会话。
	ErrLoginExpired = errors.New("登录态已过期")
	// ErrInvalidCredentials 表示会话存在，但请求凭据与当前凭据不匹配。
	ErrInvalidCredentials = errors.New("未认证或凭据无效")
)

type LoginIdentity struct {
	DeviceID     string
	AllowControl bool
	LocalAgent   bool
	accessKey    string
}

// AccessKey 返回本次认证通过的凭据，用于退出时比对，私有字段不参与 JSON 序列化。
func (i LoginIdentity) AccessKey() string {
	return i.accessKey
}

type loginIdentityKey struct{}

func LoginFromContext(ctx context.Context) (LoginIdentity, bool) {
	identity, ok := ctx.Value(loginIdentityKey{}).(LoginIdentity)
	return identity, ok
}
