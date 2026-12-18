package main

import (
	"context"
	"testing"

	pb "github.com/Removel/Icarus/apps/backend/services/event/rpc/eventpb"
)

func (s eventRPC) ReportEvent(ctx context.Context, in *pb.ReportEventRequest) (*pb.ReportEventResponse, error) {
	if in.Kind == "chat" {
		s.checkAuth(ctx, "uk_webui")
		if in.GetSessionId() != "session-1" || in.GetSubmissionId() != "first" || in.GetWorkspaceKey() != "workspace-1" ||
			len(in.Resources) != 1 || in.Resources[0].ResourceId != "webui/1.png" || in.RequestOptions == nil || in.RequestOptions.WebSearch == nil || in.RequestOptions.GetWebSearch() {
			s.t.Error("聊天会话、图片或显式关闭搜索的选项丢失")
		}
		return &pb.ReportEventResponse{EventId: eventID}, nil
	}
	s.checkAuth(ctx, "sk_source")
	if in.Content != "告警" || in.Sender != "传感器" || in.Metadata["room"] != "A" || in.UserId != nil || in.OccurredAt != nil || in.Priority != "" {
		s.t.Error("事件正文、元数据或缺省字段传递错误")
	}
	return &pb.ReportEventResponse{EventId: eventID}, nil
}

func (s eventRPC) ReportResult(ctx context.Context, in *pb.EventResult) (*pb.Empty, error) {
	s.checkAuth(ctx, "sk_agent")
	if in.EventId != eventID || in.Status != "waiting_approval" || in.GetOutcome() != "needs_user" || in.ApprovalRequest.GetRequestId() != "req" || in.Error != nil {
		s.t.Error("回调信息或审批请求未完整传递")
	}
	return &pb.Empty{}, nil
}

func TestEventWriteHTTP(t *testing.T) {
	h := routes(t)
	chat := `{"kind":"chat","content":"","sender":"webui","session_id":"session-1","workspace_key":"workspace-1","submission_id":"first","resources":[{"resource_id":"webui/1.png","media_type":"image/png"}],"request_options":{"web_search":false}}`
	request(t, h, "POST", "/events", chat, 0, "uk_webui")
	out := request(t, h, "POST", "/events", `{"sender":"传感器","content":"告警","metadata":{"room":"A"}}`, 0, "sk_source").(map[string]any)
	if out["event_id"] != eventID || len(out) != 1 {
		t.Fatal("上报只返回入队确认 ID")
	}
	body := `{"event_id":"` + eventID + `","status":"waiting_approval","outcome":"needs_user","summary":"等待审批","approval_request":{"request_id":"req","event_id":"` + eventID + `","action":"send_reply"},"error":null}`
	if request(t, h, "POST", "/events/result", body, 0, "sk_agent") != nil {
		t.Fatal("回调成功应返回 data:null")
	}
}
