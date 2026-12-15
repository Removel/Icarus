package logic

import (
	"context"

	"github.com/Removel/Icarus/apps/backend/services/access/api/internal/svc"
	"github.com/Removel/Icarus/apps/backend/services/access/api/internal/types"
	"github.com/Removel/Icarus/apps/backend/services/access/rpc/access"
)

type ListLoginsLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewListLoginsLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ListLoginsLogic {
	return &ListLoginsLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *ListLoginsLogic) ListLogins() (*types.LoginListResponse, error) {
	res, err := l.svcCtx.Access.ListLogins(l.ctx, &access.ListLoginsRequest{})
	if err != nil {
		return nil, err
	}
	resp := &types.LoginListResponse{ResponseMeta: types.ResponseMeta{Code: res.Code, Message: res.Message}}
	if res.Code != 0 {
		return resp, nil
	}
	items := res.GetData().GetItems()
	resp.Data = &types.LoginList{Items: make([]types.LoginInfo, len(items))}
	for i, item := range items {
		resp.Data.Items[i] = types.LoginInfo{
			DeviceID: item.DeviceId, IsCurrent: item.IsCurrent,
			AllowControl: item.AllowControl, LocalAgent: item.LocalAgent,
		}
	}
	return resp, nil
}
