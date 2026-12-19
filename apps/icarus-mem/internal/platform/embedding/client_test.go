package embedding

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/platform/config"
)

func TestEmbedOptionalBearer(t *testing.T) {
	for _, token := range []string{"", "fixture"} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			want := ""
			if token != "" {
				want = "Bearer " + token
			}
			if r.Header.Get("Authorization") != want {
				t.Error("wrong authorization")
			}
			w.Write([]byte(`{"data":[{"index":0,"embedding":[0.5]}]}`))
		}))
		defer srv.Close()
		t.Setenv("ICARUS_MEM_EMBEDDING_URL", srv.URL)
		t.Setenv("ICARUS_MEM_EMBEDDING_MODEL", "test")
		t.Setenv("ICARUS_MEM_EMBEDDING_API_KEY", token)
		cfg, err := config.Load("")
		if err != nil {
			t.Fatal(err)
		}
		client, err := NewClient(cfg.Embedding, srv.Client())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := client.Embed(t.Context(), []string{"测试"}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestEmbedProtocol(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Model          string   `json:"model"`
			Input          []string `json:"input"`
			EncodingFormat string   `json:"encoding_format"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if r.Method != http.MethodPost || r.URL.Path != "/custom/embeddings" || body.Model != "test-model" || body.EncodingFormat != "float" || !reflect.DeepEqual(body.Input, []string{"事件", "规则"}) {
			t.Errorf("请求不符合约定: %s %s %+v", r.Method, r.URL.Path, body)
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"data":[{"index":1,"embedding":[3,4]},{"index":0,"embedding":[1,2]}]}`))
	}))
	defer server.Close()
	client, err := NewClient(config.Embedding{URL: server.URL + "/custom/embeddings", Model: "test-model", Timeout: time.Second}, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	got, err := client.Embed(context.Background(), []string{"事件", "规则"})
	if err != nil || !reflect.DeepEqual(got, [][]float32{{1, 2}, {3, 4}}) {
		t.Fatalf("Embed = %v, %v", got, err)
	}
}

func TestEmbedFailure(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
	}{
		{"上游失败", 503, `private upstream diagnostic`},
		{"响应数量不符", 200, `{"data":[]}`},
		{"无效JSON", 200, `not json`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(tc.status); w.Write([]byte(tc.body)) }))
			defer server.Close()
			client, err := NewClient(config.Embedding{URL: server.URL, Model: "test", Timeout: time.Second}, server.Client())
			if err != nil {
				t.Fatal(err)
			}
			if result, err := client.Embed(context.Background(), []string{"正文"}); err == nil || result != nil {
				t.Fatalf("失败不应返回向量: %v, %v", result, err)
			}
		})
	}
}

func TestEmbedCancellation(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer server.Close()
	client, err := NewClient(config.Embedding{URL: server.URL, Model: "test", Timeout: 20 * time.Millisecond}, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.Embed(context.Background(), []string{"正文"}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("超时应保留原因: %v", err)
	}
}
