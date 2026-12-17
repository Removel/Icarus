package handler

import (
	"encoding/json"

	pb "github.com/Removel/Icarus/apps/backend/services/servicemanage/rpc/servicemanagepb"
)

// HTTP 响应显式保留 false 状态，避免 Protobuf 的 omitempty 将其省略。
type serviceView struct {
	ServiceID         string `json:"service_id"`
	ServiceName       string `json:"service_name"`
	URL               string `json:"url"`
	AllowAgentControl bool   `json:"allow_agent_control"`
	AllowUserControl  bool   `json:"allow_user_control"`
	Enabled           bool   `json:"enabled"`
	Online            bool   `json:"online"`
	CreatedAt         string `json:"created_at"`
	UpdatedAt         string `json:"updated_at"`
}

func view(s *pb.Service) serviceView {
	return serviceView{
		ServiceID: s.ServiceId, ServiceName: s.ServiceName, URL: s.Url,
		AllowAgentControl: s.AllowAgentControl, AllowUserControl: s.AllowUserControl,
		Enabled: s.Enabled, Online: s.Online, CreatedAt: s.CreatedAt, UpdatedAt: s.UpdatedAt,
	}
}

type registration struct {
	Service serviceView     `json:"service"`
	Keys    *pb.ServiceKeys `json:"keys,omitempty"`
}

type capability struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters"`
}
