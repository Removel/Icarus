package model

import (
	"context"
	"crypto/sha256"
	"encoding/hex"

	"github.com/Removel/Icarus/apps/backend/common"
	"github.com/Removel/Icarus/apps/backend/services/devicemanage/rpc/devicemanage"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type SessionModel struct {
	manager    devicemanage.DeviceManage
	serviceKey string
}

func NewSessionModel(manager devicemanage.DeviceManage, serviceKey string) *SessionModel {
	return &SessionModel{manager: manager, serviceKey: serviceKey}
}

func AccessKeyHash(accessKey string) string {
	sum := sha256.Sum256([]byte(accessKey))
	return hex.EncodeToString(sum[:])
}

func (m *SessionModel) OpenSession(ctx context.Context, deviceID, name string, localAgent bool, accessKey string) (*devicemanage.Session, error) {
	return m.manager.OpenSession(common.ServiceContext(ctx, m.serviceKey), &devicemanage.OpenSessionRequest{
		DeviceId: deviceID, DeviceName: name, LocalAgent: localAgent, AccessKeyHash: AccessKeyHash(accessKey),
	})
}

func (m *SessionModel) CheckLogin(ctx context.Context, deviceID, accessKey string) (common.LoginIdentity, error) {
	session, err := m.manager.CheckSession(common.ServiceContext(ctx, m.serviceKey), &devicemanage.CheckSessionRequest{
		DeviceId: deviceID, AccessKeyHash: AccessKeyHash(accessKey),
	})
	if status.Code(err) == codes.Unauthenticated {
		if status.Convert(err).Message() == common.ErrLoginExpired.Error() {
			return common.LoginIdentity{}, common.ErrLoginExpired
		}
		return common.LoginIdentity{}, common.ErrInvalidCredentials
	}
	if err != nil {
		return common.LoginIdentity{}, err
	}
	return common.LoginIdentity{
		DeviceID: session.DeviceId, AllowControl: session.AllowControl, LocalAgent: session.LocalAgent,
	}, nil
}

func (m *SessionModel) CloseSession(ctx context.Context, deviceID, accessKey string) (bool, error) {
	res, err := m.manager.CloseSession(common.ServiceContext(ctx, m.serviceKey), &devicemanage.CloseSessionRequest{
		DeviceId: deviceID, AccessKeyHash: AccessKeyHash(accessKey),
	})
	return res.GetClosed(), err
}

func (m *SessionModel) RevokeSession(ctx context.Context, deviceID string) error {
	_, err := m.manager.RevokeSession(common.ServiceContext(ctx, m.serviceKey), &devicemanage.DeviceRequest{DeviceId: deviceID})
	return err
}

func (m *SessionModel) ListSessions(ctx context.Context) ([]*devicemanage.Session, error) {
	res, err := m.manager.ListSessions(common.ServiceContext(ctx, m.serviceKey), &devicemanage.Empty{})
	if err != nil {
		return nil, err
	}
	return res.GetItems(), nil
}
