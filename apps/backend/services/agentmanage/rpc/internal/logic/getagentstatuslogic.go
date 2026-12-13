package logic

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/Removel/Icarus/apps/backend/services/agentmanage/rpc/agentmanagepb"
	"github.com/Removel/Icarus/apps/backend/services/agentmanage/rpc/internal/svc"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type GetAgentStatusLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewGetAgentStatusLogic(ctx context.Context, svcCtx *svc.ServiceContext) *GetAgentStatusLogic {
	return &GetAgentStatusLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *GetAgentStatusLogic) GetAgentStatus(in *agentmanagepb.AgentRequest) (*agentmanagepb.AgentStatus, error) {
	i, err := lookup(l.ctx, l.svcCtx, in.DeviceId)
	if err != nil {
		return nil, err
	}
	if !l.svcCtx.Allowed[i.Endpoint] {
		return nil, status.Error(codes.PermissionDenied, "未获准查询该地址")
	}
	ctx, cancel := context.WithTimeout(l.ctx, 2*time.Second)
	defer cancel()
	return probeStatus(ctx, i.Endpoint), nil
}

func probeStatus(ctx context.Context, endpoint string) *agentmanagepb.AgentStatus {
	out := &agentmanagepb.AgentStatus{Runtime: "unknown", WorkState: "unknown"}
	for _, path := range []string{"/status", "/health"} {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint+path, nil)
		if err != nil {
			return out
		}
		// 只做一次 HTTP 交换，不解析或跟随 Location。即使重定向地址无效，收到响应也表示可达。
		resp, err := http.DefaultTransport.RoundTrip(req)
		if err != nil {
			return out
		}
		out.Reachable = true
		if resp.StatusCode == http.StatusNotFound && path == "/status" {
			resp.Body.Close()
			continue
		}
		if resp.StatusCode == http.StatusOK {
			readStatus(resp.Body, path == "/health", out)
		}
		resp.Body.Close()
		break
	}
	return out
}

func readStatus(body io.Reader, healthOnly bool, out *agentmanagepb.AgentStatus) {
	const maxBytes = 64 << 10
	var sample struct {
		Status   string `json:"status"`
		Active   *int32 `json:"active_tasks"`
		Queued   *int32 `json:"queued_tasks"`
		Sessions *int32 `json:"active_sessions"`
		Version  string `json:"version"`
		Platform string `json:"platform"`
	}
	data, err := io.ReadAll(io.LimitReader(body, maxBytes+1))
	if err != nil || len(data) > maxBytes || !uniqueFields(data) || json.Unmarshal(data, &sample) != nil {
		return
	}
	if sample.Status == "ready" || sample.Status == "stopped" {
		out.Runtime = sample.Status
	}
	if healthOnly {
		return
	}
	for _, n := range []*int32{sample.Active, sample.Queued, sample.Sessions} {
		if n != nil && *n < 0 {
			return
		}
	}
	out.ActiveTasks, out.QueuedTasks, out.ActiveSessions = sample.Active, sample.Queued, sample.Sessions
	out.Version, out.Platform = sample.Version, sample.Platform
	out.WorkState = workState(out)
}

func workState(s *agentmanagepb.AgentStatus) string {
	switch {
	case s.Runtime != "ready" || s.ActiveTasks == nil:
		return "unknown"
	case *s.ActiveTasks > 0:
		return "busy"
	case s.QueuedTasks == nil:
		return "unknown"
	case *s.QueuedTasks > 0:
		return "queued"
	default:
		return "idle"
	}
}

// encoding/json 默认把同名字段按最后一个值处理，冲突的计数不能据此判为空闲。
func uniqueFields(data []byte) bool {
	d := json.NewDecoder(bytes.NewReader(data))
	first, err := d.Token()
	if err != nil || first != json.Delim('{') {
		return false
	}
	seen := make(map[string]bool)
	for d.More() {
		field, err := d.Token()
		if err != nil {
			return false
		}
		key, ok := field.(string)
		if !ok {
			return false
		}
		key = strings.ToLower(key)
		if seen[key] {
			return false
		}
		seen[key] = true
		var value json.RawMessage
		if d.Decode(&value) != nil {
			return false
		}
	}
	return true
}
