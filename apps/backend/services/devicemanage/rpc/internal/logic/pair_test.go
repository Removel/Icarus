package logic

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/Removel/Icarus/apps/backend/common"
	pb "github.com/Removel/Icarus/apps/backend/services/devicemanage/rpc/devicemanagepb"
	"github.com/Removel/Icarus/apps/backend/services/devicemanage/rpc/internal/model"
	"github.com/Removel/Icarus/apps/backend/services/devicemanage/rpc/internal/svc"

	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type deviceStore struct {
	svc.Devices
	mu       sync.Mutex
	saved    model.Device
	writeErr error
}

func (s *deviceStore) CreateDevice(_ context.Context, id, name string, paired bool) error {
	if s.writeErr != nil {
		return s.writeErr
	}
	s.saved = model.Device{DeviceID: id, DeviceName: name, ServicePaired: paired}
	return nil
}

func (s *deviceStore) PairExisting(_ context.Context, id string, consume func() error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.saved.DeviceID != id {
		return model.ErrDeviceNotFound
	}
	if s.saved.ServicePaired {
		return model.ErrAlreadyPaired
	}
	if err := consume(); err != nil {
		return err
	}
	if s.writeErr != nil {
		return s.writeErr
	}
	s.saved.ServicePaired = true
	return nil
}

func (s *deviceStore) Unpair(_ context.Context, id string) error {
	if s.saved.DeviceID != id {
		return model.ErrDeviceNotFound
	}
	s.saved.ServicePaired = false
	return nil
}

func fixture(t *testing.T) (*svc.ServiceContext, *deviceStore, *miniredis.Miniredis) {
	t.Helper()
	r := miniredis.RunT(t)
	client := common.NewRedis(common.RedisConfig{Addr: r.Addr()})
	t.Cleanup(func() { client.Close() })
	s := new(deviceStore)
	return &svc.ServiceContext{Devices: s, Pairs: model.NewPairs(client)}, s, r
}

func issue(t *testing.T, ctx *svc.ServiceContext) *pb.PairRequest {
	t.Helper()
	code, err := NewIssuePairCodeLogic(t.Context(), ctx).IssuePairCode(&pb.Empty{})
	if err != nil || code.GetPairCode() == "" || code.GetExpiresIn() != 300 {
		t.Fatal("签发失败", err)
	}
	return &pb.PairRequest{DeviceName: "家庭电脑", PairCode: code.PairCode}
}

func TestIssueSixDigitPairCode(t *testing.T) {
	ctx, _, cache := fixture(t)
	for range 2 {
		key := issue(t, ctx).PairCode
		if len(key) != 6 {
			t.Fatalf("配对码应为 6 位，实际长度 %d", len(key))
		}
		for _, digit := range key {
			if digit < '0' || digit > '9' {
				t.Fatal("配对码只能包含数字 0 到 9")
			}
		}
	}
	if len(cache.Keys()) != 2 {
		t.Fatal("签发新码不能覆盖仍然有效的配对码")
	}
}

func TestPairOnce(t *testing.T) {
	ctx, _, r := fixture(t)
	req := issue(t, ctx)
	l := NewPairLogic(t.Context(), ctx)
	req.DeviceId = "bad"
	if _, err := l.Pair(req); status.Code(err) != codes.InvalidArgument {
		t.Fatal(err)
	}
	req.DeviceId = ""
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

func TestAlreadyPairedKeepsPairCode(t *testing.T) {
	ctx, store, cache := fixture(t)
	id := uuid.NewString()
	store.saved = model.Device{DeviceID: id, DeviceName: "家庭电脑", ServicePaired: true}
	original := store.saved
	req := issue(t, ctx)
	req.DeviceId = id
	cache.FastForward(time.Minute)
	l := NewPairLogic(t.Context(), ctx)
	if _, err := l.Pair(&pb.PairRequest{DeviceId: id, PairCode: "invalid"}); status.Code(err) != codes.Unauthenticated {
		t.Fatalf("无效配对码仍应拒绝：%v", err)
	}
	out, err := l.Pair(req)
	if out != nil || status.Code(err) != codes.AlreadyExists || status.Convert(err).Message() != "设备已配对" {
		t.Fatalf("重复配对应被拒绝：%v %v", out, err)
	}
	keys := cache.Keys()
	if store.saved != original || len(keys) != 1 || cache.TTL(keys[0]) != 4*time.Minute {
		t.Fatal("重复配对不得修改设备或改变配对码有效期")
	}
	if _, err := NewUnpairDeviceLogic(t.Context(), ctx).UnpairDevice(&pb.DeviceRequest{DeviceId: id}); err != nil {
		t.Fatal(err)
	}
	if res, err := l.Pair(req); err != nil || res.GetDeviceId() != id {
		t.Fatalf("解绑后应能使用保留的配对码：%v", err)
	}
	if len(cache.Keys()) != 0 {
		t.Fatal("配对成功后应消费配对码")
	}
}

func TestConcurrentPairSameDevice(t *testing.T) {
	ctx, store, cache := fixture(t)
	id := uuid.NewString()
	store.saved = model.Device{DeviceID: id}
	l := NewPairLogic(t.Context(), ctx)
	start := make(chan struct{})
	results := make(chan error, 2)
	for range 2 {
		req := issue(t, ctx)
		req.DeviceId = id
		go func() {
			<-start
			_, err := l.Pair(req)
			results <- err
		}()
	}
	close(start)
	counts := map[codes.Code]int{}
	for range 2 {
		counts[status.Code(<-results)]++
	}
	if counts[codes.OK] != 1 || counts[codes.AlreadyExists] != 1 || len(cache.Keys()) != 1 {
		t.Fatalf("并发配对同一设备只能消费一个码：%v，剩余 %d 个码", counts, len(cache.Keys()))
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

func TestPairWithoutEndpoint(t *testing.T) {
	ctx, store, _ := fixture(t)
	req := issue(t, ctx)
	l := NewPairLogic(t.Context(), ctx)
	res, err := l.Pair(req)
	if err != nil || uuid.Validate(res.GetDeviceId()) != nil || store.saved.DeviceID != res.DeviceId || !store.saved.ServicePaired || store.saved.DeviceName != "家庭电脑" {
		t.Fatalf("设备首次配对失败：%v %v", res, err)
	}
	if _, err := NewUnpairDeviceLogic(t.Context(), ctx).UnpairDevice(&pb.DeviceRequest{DeviceId: res.DeviceId}); err != nil || store.saved.ServicePaired {
		t.Fatalf("解除配对失败：%v", err)
	}
	req = issue(t, ctx)
	req.DeviceName, req.DeviceId = "不应改名", res.DeviceId
	again, err := l.Pair(req)
	if err != nil || again.GetDeviceId() != res.DeviceId || store.saved.DeviceName != "家庭电脑" || !store.saved.ServicePaired {
		t.Fatalf("旧 ID 应保持原名和 ID：%v %v", again, err)
	}
	req = issue(t, ctx)
	req.DeviceId = uuid.NewString()
	if _, err := l.Pair(req); status.Code(err) != codes.NotFound {
		t.Fatalf("未知 ID 不应补建设备：%v", err)
	}
}

// 在第二个请求通过预检后，让第一个请求先消费同一码并完成配对。
type concurrentPairStore struct {
	svc.Devices
	finishFirst func() error
}

func (s concurrentPairStore) PairExisting(ctx context.Context, id string, consume func() error) error {
	if err := s.finishFirst(); err != nil {
		return err
	}
	return s.Devices.PairExisting(ctx, id, consume)
}

func TestConcurrentSamePairCode(t *testing.T) {
	ctx, store, _ := fixture(t)
	req := issue(t, ctx)
	req.DeviceId = uuid.NewString()
	store.saved.DeviceID = req.DeviceId
	first := NewPairLogic(t.Context(), ctx)
	devices := concurrentPairStore{
		Devices: store,
		finishFirst: func() error {
			_, err := first.Pair(req)
			return err
		},
	}
	second := NewPairLogic(t.Context(), &svc.ServiceContext{Pairs: ctx.Pairs, Devices: devices})
	_, err := second.Pair(req)
	if status.Code(err) != codes.Unauthenticated || status.Convert(err).Message() != "配对码无效或已过期" {
		t.Fatalf("同一码已被消费，应提示失效：%v", err)
	}
}
