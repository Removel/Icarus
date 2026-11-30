package handler

import (
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/create/dto"
)

func TestCreateFailureDetails(t *testing.T) {
	writer := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(writer)
	createFailure(ctx, &dto.CreateError{
		Stage: "write_rule", Outcome: "rolled_back", Cause: errors.New("private database details"),
		Issues: []dto.CreateIssue{{ObjectType: "rule", Path: "items[1]", Reason: "副表写入失败"}},
	})
	var result struct {
		Code  int             `json:"code"`
		Data  any             `json:"data"`
		Error dto.CreateError `json:"error"`
	}
	if err := json.Unmarshal(writer.Body.Bytes(), &result); err != nil || writer.Code != 200 || result.Code != 900004 || result.Data != nil || result.Error.Stage != "write_rule" || len(result.Error.Issues) != 1 || result.Error.Issues[0].ObjectType != "rule" || strings.Contains(writer.Body.String(), "private database details") {
		t.Fatalf("公共错误响应必须保留安全详情、隐藏内部原因: %s, %v", writer.Body, err)
	}
}
