package logic

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Removel/Icarus/apps/backend/common"
	pb "github.com/Removel/Icarus/apps/backend/services/agentmanage/rpc/agentmanagepb"
	"github.com/Removel/Icarus/apps/backend/services/agentmanage/rpc/internal/model"
	"github.com/Removel/Icarus/apps/backend/services/agentmanage/rpc/internal/svc"

	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type instanceStore struct {
	svc.Instances
	saved    model.Instance
	writeErr error
}

func (s *instanceStore) UpsertInstance(_ context.Context, inst model.Instance) error {
	if s.writeErr != nil {
		return s.writeErr
	}
	s.saved = inst
	return nil
}

func (s *instanceStore) Get(_ context.Context, id string) (*model.Instance, error) {
	if s.saved.DeviceID != id {
		return nil, model.ErrInstanceNotFound
	}
	return &s.saved, nil
}

func fixture(t *testing.T) (*svc.ServiceContext, *instanceStore, *miniredis.Miniredis) {
	t.Helper()
	r := miniredis.RunT(t)
	client := common.NewRedis(common.RedisConfig{Addr: r.Addr()})
	t.Cleanup(func() { client.Close() })
	s := new(instanceStore)
	return &svc.ServiceContext{Instances: s, Pairs: model.NewPairs(client), Allowed: map[string]bool{"http://agent:8000": true}}, s, r
}

func issue(t *testing.T, ctx *svc.ServiceContext) *pb.PairRequest {
	t.Helper()
	code, err := NewIssuePairKeyLogic(t.Context(), ctx).IssuePairKey(&pb.Empty{})
	if err != nil || code.GetPairKey() == "" || code.GetExpiresIn() != 300 {
		t.Fatal("签发失败", err)
	}
	return &pb.PairRequest{DeviceId: uuid.NewString(), Name: "家庭助手", Endpoint: "http://agent:8000", PairKey: code.PairKey}
}

func TestPairOnce(t *testing.T) {
	ctx, _, r := fixture(t)
	req := issue(t, ctx)
	l := NewPairLogic(t.Context(), ctx)
	req.Endpoint = "https://other"
	if _, err := l.Pair(req); status.Code(err) != codes.InvalidArgument {
		t.Fatal(err)
	}
	req.Endpoint = "http://agent:8000"
	results := make(chan error, 10)
	for range 10 {
		go func() { _, err := l.Pair(req); results <- err }()
	}
	ok := 0
	for range 10 {
		err := <-results
		if err == nil {
			ok++
		} else if status.Code(err) != codes.Unauthenticated {
			t.Fatal(err)
		}
	}
	if ok != 1 {
		t.Fatalf("成功次数 %d", ok)
	}
	req = issue(t, ctx)
	r.FastForward(5 * time.Minute)
	if _, err := l.Pair(req); status.Code(err) != codes.Unauthenticated {
		t.Fatal("过期配对码不应可用")
	}
}

func TestPairStorageFailure(t *testing.T) {
	ctx, s, _ := fixture(t)
	l := NewPairLogic(t.Context(), ctx)
	for _, tc := range []struct {
		failure error
		want    codes.Code
	}{
		{errors.New("写入失败"), codes.Internal},
		{errors.Join(errors.New("写入超时"), context.DeadlineExceeded), codes.DeadlineExceeded},
	} {
		req := issue(t, ctx)
		s.writeErr = tc.failure
		if _, err := l.Pair(req); status.Code(err) != tc.want {
			t.Fatalf("期望 %s，实际 %v", tc.want, err)
		}
		s.writeErr = nil
		if _, err := l.Pair(req); status.Code(err) != codes.Unauthenticated {
			t.Fatal("存储失败不能恢复配对码")
		}
	}
}

func TestVerifyAgent(t *testing.T) {
	ctx, s, _ := fixture(t)
	in := issue(t, ctx)
	pair := NewPairLogic(t.Context(), ctx)
	v := NewVerifyAgentLogic(t.Context(), ctx)
	first, err := pair.Pair(in)
	if err != nil || first.GetAgentKey() == "" || len(s.saved.AgentKeyHash) != 32 {
		t.Fatal("配对失败", err)
	}
	check := func(key string, want codes.Code) {
		t.Helper()
		_, err := v.VerifyAgent(&pb.VerifyRequest{DeviceId: in.DeviceId, AgentKey: key})
		if status.Code(err) != want {
			t.Fatalf("期望 %v 实际 %v", want, err)
		}
	}
	if _, err := v.VerifyAgent(&pb.VerifyRequest{DeviceId: uuid.NewString(), AgentKey: first.AgentKey}); status.Code(err) != codes.Unauthenticated {
		t.Fatal("未知实例应拒绝验证", err)
	}
	check(first.AgentKey, codes.OK)
	s.saved.Enabled = false
	check(first.AgentKey, codes.PermissionDenied)
	s.saved.Enabled = true
	in.PairKey = issue(t, ctx).PairKey
	second, err := pair.Pair(in)
	if err != nil {
		t.Fatal(err)
	}
	check(first.AgentKey, codes.Unauthenticated)
	check(second.AgentKey, codes.OK)
}
