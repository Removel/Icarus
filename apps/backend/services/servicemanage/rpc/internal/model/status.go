package model

import (
	"context"
	"encoding/json"
	"time"

	pb "github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/servicemanagepb"

	"github.com/redis/go-redis/v9"
)

type Status struct {
	LastHeartbeatAt time.Time        `json:"last_heartbeat_at"`
	Capabilities    []*pb.Capability `json:"capabilities"`
}

type StatusStore struct {
	client *redis.Client
	ttl    time.Duration
}

func NewStatusStore(client *redis.Client, ttl time.Duration) *StatusStore {
	return &StatusStore{client: client, ttl: ttl}
}

func statusKey(id string) string { return "service:{" + id + "}:status" }

func (s *StatusStore) Report(ctx context.Context, id string, capabilities []*pb.Capability) error {
	if capabilities == nil {
		capabilities = []*pb.Capability{}
	}
	data, err := json.Marshal(Status{LastHeartbeatAt: time.Now().UTC(), Capabilities: capabilities})
	if err != nil {
		return err
	}
	return s.client.Set(ctx, statusKey(id), data, s.ttl).Err()
}

// Get 返回 nil 表示离线；Redis 故障不视为离线。
func (s *StatusStore) Get(ctx context.Context, id string) (*Status, error) {
	states, err := s.List(ctx, []string{id})
	return states[id], err
}

// List 只返回当前在线的服务。
func (s *StatusStore) List(ctx context.Context, ids []string) (map[string]*Status, error) {
	states := make(map[string]*Status, len(ids))
	if len(ids) == 0 {
		return states, nil
	}
	keys := make([]string, len(ids))
	for i, id := range ids {
		keys[i] = statusKey(id)
	}
	values, err := s.client.MGet(ctx, keys...).Result()
	if err != nil {
		return nil, err
	}
	for i, value := range values {
		if value == nil {
			continue
		}
		var state Status
		if err := json.Unmarshal([]byte(value.(string)), &state); err != nil {
			return nil, err
		}
		states[ids[i]] = &state
	}
	return states, nil
}

// Online 只检查心跳是否有效，不加载工具声明。
func (s *StatusStore) Online(ctx context.Context, id string) (bool, error) {
	count, err := s.client.Exists(ctx, statusKey(id)).Result()
	return count > 0, err
}

func (s *StatusStore) Offline(ctx context.Context, id string) error {
	return s.client.Del(ctx, statusKey(id)).Err()
}
