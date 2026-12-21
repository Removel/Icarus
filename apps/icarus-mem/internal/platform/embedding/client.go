// Package embedding 封装 OpenAI-compatible embeddings HTTP 协议，不绑定服务来源。
package embedding

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/platform/config"
)

// Client 持有 embedding 接口配置与可复用的 HTTP 客户端。
type Client struct {
	cfg  config.Embedding
	http *http.Client
}

func NewClient(cfg config.Embedding, client *http.Client) (*Client, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if cfg.URL == "" {
		return nil, errors.New("embedding: 未配置接口")
	}
	if client == nil {
		client = &http.Client{}
	}
	return &Client{cfg: cfg, http: client}, nil
}

// Embed 批量生成向量，返回顺序与输入一致；不重试或部分返回。
func (c *Client) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	body, err := json.Marshal(struct {
		Model          string   `json:"model"`
		Input          []string `json:"input"`
		EncodingFormat string   `json:"encoding_format"`
	}{c.cfg.Model, texts, "float"})
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, c.cfg.Timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.cfg.URL, bytes.NewReader(body))
	if err != nil {
		return nil, unavailable(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if c.cfg.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.cfg.APIKey)
	}
	res, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, unavailable(err)
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return nil, unavailable(fmt.Errorf("embedding HTTP status: %d", res.StatusCode))
	}
	var result struct {
		Data []struct {
			Index     int       `json:"index"`
			Embedding []float32 `json:"embedding"`
		} `json:"data"`
	}
	if err := json.NewDecoder(res.Body).Decode(&result); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, unavailable(err)
	}
	if len(result.Data) != len(texts) {
		return nil, unavailable(errors.New("embedding: 返回向量数量与输入不一致"))
	}
	vectors := make([][]float32, len(texts))
	for _, item := range result.Data {
		if item.Index < 0 || item.Index >= len(vectors) || vectors[item.Index] != nil || len(item.Embedding) == 0 {
			return nil, unavailable(errors.New("embedding: 返回向量或索引无效"))
		}
		vectors[item.Index] = item.Embedding
	}
	return vectors, nil
}

func unavailable(cause error) error {
	return apperr.New(apperr.CodeServiceUnavailable, "向量生成服务不可用", cause)
}
