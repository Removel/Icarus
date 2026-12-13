package logic

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"

	"github.com/Removel/Icarus/apps/backend/services/agentmanage/rpc/agentmanagepb"
	"github.com/Removel/Icarus/apps/backend/services/agentmanage/rpc/internal/svc"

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

func (l *PairLogic) Pair(in *agentmanagepb.PairRequest) (*agentmanagepb.PairResult, error) {
	record, err := instance(in.DeviceId, in.Name, in.Endpoint, l.svcCtx.Allowed)
	if err != nil {
		return nil, err
	}
	ok, err := l.svcCtx.Pairs.ConsumePairKey(l.ctx, in.PairKey)
	if err != nil {
		return nil, storageError(err)
	}
	if !ok {
		return nil, status.Error(codes.Unauthenticated, "配对码无效或已过期")
	}
	var secret [32]byte
	rand.Read(secret[:])
	key := base64.RawURLEncoding.EncodeToString(secret[:])
	sum := sha256.Sum256([]byte(key))
	record.AgentKeyHash = sum[:]
	if err = l.svcCtx.Instances.UpsertInstance(l.ctx, record); err != nil {
		return nil, storageError(err)
	}
	return &agentmanagepb.PairResult{AgentKey: key}, nil
}
