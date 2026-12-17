package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/FalkorDB/falkordb-go/v2"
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

type testGraphWriter struct{}

func (*testGraphWriter) Exec(context.Context, string, map[string]any) (*falkordb.QueryResult, error) {
	return falkordb.QueryResultNew(&falkordb.Graph{}, []any{
		[]any{[]any{int64(falkordb.COLUMN_SCALAR), "props"}},
		[]any{[]any{[]any{
			int64(falkordb.VALUE_MAP),
			[]any{"id", []any{int64(falkordb.VALUE_STRING), "id"}},
		}}},
		[]any{"Nodes deleted: 1", "Relationships deleted: 1"},
	})
}

type testEmbedder struct{}

func (testEmbedder) Embed(_ context.Context, texts []string) ([][]float32, error) {
	result := make([][]float32, len(texts))
	for i := range texts {
		result[i] = []float32{1, 2, 3}
	}
	return result, nil
}
