// Code scaffolded by goctl. Safe to edit.
// goctl 1.11.0

package logic

import (
	"context"

	"github.com/Removel/Icarus/apps/backend/common"
	"github.com/Removel/Icarus/apps/backend/services/devicemanage/api/internal/svc"
	"github.com/Removel/Icarus/apps/backend/services/devicemanage/api/internal/types"
	dm "github.com/Removel/Icarus/apps/backend/services/devicemanage/rpc/devicemanage"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type PairLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewPairLogic(ctx context.Context, svcCtx *svc.ServiceContext) *PairLogic {
	return &PairLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *PairLogic) Pair(req *types.PairRequest) (*types.PairResponse, error) {
	ctx := common.ServiceContext(l.ctx, l.svcCtx.ManagerKey)
	res, err := l.svcCtx.Manager.Pair(ctx, &dm.PairRequest{
		DeviceId:   req.DeviceID,
		DeviceName: req.DeviceName,
		PairCode:   req.PairCode,
	})
	if status.Code(err) == codes.Unauthenticated && !common.IsServiceAuthError(err) {
		return &types.PairResponse{Meta: types.Meta{Code: 100006, Message: "配对码无效或已过期"}}, nil
	}
	if err != nil {
		return &types.PairResponse{Meta: meta(err)}, nil
	}
	return &types.PairResponse{Meta: meta(nil), Data: &types.PairResult{DeviceID: res.DeviceId}}, nil
}
