package eventpb

import (
	"testing"

	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
)

func TestEventContract(t *testing.T) {
	d, err := protoregistry.GlobalFiles.FindDescriptorByName("event.Event")
	if err != nil {
		t.Fatalf("找不到 Event RPC 契约：%v", err)
	}
	methods := d.(protoreflect.ServiceDescriptor).Methods()
	for _, tc := range []struct{ method, input, output protoreflect.Name }{
		{"ReportEvent", "ReportEventRequest", "ReportEventResponse"},
		{"GetEvent", "EventRequest", "EventDetail"},
		{"ListEvents", "ListEventsRequest", "EventList"},
		{"ReportResult", "EventResult", "Empty"},
	} {
		m := methods.ByName(tc.method)
		if m == nil || m.Input().Name() != tc.input || m.Output().Name() != tc.output {
			t.Fatalf("%s 的请求或返回类型不符合约定", tc.method)
		}
	}
	report := methods.ByName("ReportEvent").Input().Fields()
	for _, name := range []protoreflect.Name{"event_id", "service_id", "source", "identity_type", "allowed_actions", "workspace_path", "channel_id"} {
		if report.ByName(name) != nil {
			t.Errorf("上报方不得指定 %s", name)
		}
	}
	for _, name := range []protoreflect.Name{"kind", "workspace_key", "session_id", "submission_id", "resources", "request_options"} {
		if report.ByName(name) == nil {
			t.Errorf("聊天上报缺少 %s", name)
		}
	}
	result := methods.ByName("ReportResult").Input()
	if outcome := result.Fields().ByName("outcome"); outcome == nil || !outcome.HasPresence() {
		t.Fatal("处理中或阻塞时需要允许 outcome 缺省")
	}
	if field := methods.ByName("GetEvent").Output().Fields().ByName("result"); field == nil || field.Message() != result {
		t.Fatal("详情应复用 Agent 回调的 EventResult")
	}
}
