package dto

import (
	"encoding/json"
	"testing"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/memory"
)

func TestCreateMetadataValidation(t *testing.T) {
	zero, trust := float32(0), float32(1)
	request := memory.MemoryCreateRequest{Kind: "rule", Importance: &zero, SourceTrust: &trust, Source: "conversation", DecayDays: json.RawMessage("null")}
	if issues := validateCreateMetadata(request); len(issues) != 0 {
		t.Fatalf("显式零值和 null 应通过公共校验: %+v", issues)
	}
	request.Importance, request.DecayDays = nil, nil
	issues := validateCreateMetadata(request)
	if len(issues) != 2 || issues[0].ObjectType != "rule" || issues[0].Path != "importance" || issues[1].Path != "decay_days" {
		t.Fatalf("公共校验必须保留对象类型和漏传字段: %+v", issues)
	}
}
