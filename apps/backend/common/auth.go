package common

import (
	"context"
	"errors"
)

// ErrLoginExpired 表示设备已无登录记录，区别于记录存在但凭据不匹配。
var ErrLoginExpired = errors.New("登录态已过期")

type LoginIdentity struct {
	DeviceID  string
	accessKey string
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
