package servicemanagepb

import (
	"testing"

	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
)

func TestServiceManageContract(t *testing.T) {
	d, err := protoregistry.GlobalFiles.FindDescriptorByName("servicemanage.ServiceManage")
	if err != nil {
		t.Fatalf("找不到 ServiceManage 契约：%v", err)
	}
	methods := d.(protoreflect.ServiceDescriptor).Methods()
	for _, name := range []protoreflect.Name{
		"CreateService", "GetService", "ListServices", "UpdateService", "DeleteService", "ResetServiceKey",
		"ReportStatus", "Offline", "ListTools", "CallTool", "VerifyServiceKey", "ResolveProxy", "ResolveEventTarget",
	} {
		if methods.ByName(name) == nil {
			t.Fatalf("缺少 RPC：%s", name)
		}
	}
	fields := methods.ByName("UpdateService").Input().Fields()
	for _, name := range []protoreflect.Name{"service_name", "url", "allow_agent_control", "allow_user_control", "enabled"} {
		if f := fields.ByName(name); f == nil || !f.HasPresence() {
			t.Errorf("部分更新必须区分未传 %s 和显式零值", name)
		}
	}
	for _, name := range []protoreflect.Name{"ReportStatus", "Offline", "VerifyServiceKey"} {
		if methods.ByName(name).Input().Fields().ByName("service_id") != nil {
			t.Errorf("%s 不应接受调用者指定的服务身份", name)
		}
	}
}
