// Package graphstore 提供业务无关的 FalkorDB 图存储客户端与泛型 CRUD 原语。
package graphstore

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/FalkorDB/falkordb-go/v2"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/platform/config"
)

// Reader 是只读查询所需的命令接口，复用 Client 的连接、超时和错误处理。
type Reader interface {
	Read(context.Context, string, map[string]any) (*falkordb.QueryResult, error)
}

// Writer 是现有写原语所需的命令接口，Client 和测试执行器均可实现。
type Writer interface {
	Exec(context.Context, string, map[string]any) (*falkordb.QueryResult, error)
}

func ensureWriter(w Writer) error {
	if w == nil {
		return apperr.New(apperr.CodeServiceUnavailable, "未配置图存储服务", gorm.ErrInvalidDB)
	}
	if c, ok := w.(*Client); ok {
		return ensureClient(c)
	}
	return nil
}

type executor interface {
	Ping(ctx context.Context) error
	Do(ctx context.Context, args ...any) (any, error)
	Close() error
}

type redisExecutor struct {
	client redis.UniversalClient
}

func (r *redisExecutor) Ping(ctx context.Context) error {
	return r.client.Ping(ctx).Err()
}

func (r *redisExecutor) Do(ctx context.Context, args ...any) (any, error) {
	return r.client.Do(ctx, args...).Result()
}

func (r *redisExecutor) Close() error {
	return r.client.Close()
}

// schemaBridgeClient 在 QueryResultNew 需要刷新图元数据（如 db.labels）时，
// 将驱动内部发出的命令转回当前调用方的 ctx 与 executor，并记录被 QueryResultNew 丢弃的错误。
type schemaBridgeClient struct {
	redis.UniversalClient
	ctx  context.Context
	exec executor
	err  error
}

func (s *schemaBridgeClient) Do(_ context.Context, args ...any) *redis.Cmd {
	if s.err != nil {
		return redis.NewCmdResult(nil, s.err)
	}
	res, err := s.exec.Do(s.ctx, args...)
	if err != nil {
		s.err = err
	}
	return redis.NewCmdResult(res, err)
}

// Client 封装 FalkorDB 连接池、上下文超时与错误映射。
type Client struct {
	graphName      string
	exec           executor
	graph          *falkordb.Graph
	defaultTimeout time.Duration
	schemaMu       sync.Mutex
}

// Option 配置 Client 行为。
type Option func(*Client)

// WithDefaultTimeout 设置未指定 Deadline 时的默认图查询超时。
func WithDefaultTimeout(d time.Duration) Option {
	return func(c *Client) {
		if d > 0 {
			c.defaultTimeout = d
		}
	}
}

// Open 建立 FalkorDB 连接并通过 Ping 验证连通性；失败时自动释放连接。
func Open(ctx context.Context, cfg config.FalkorDB, opts ...Option) (*Client, error) {
	if strings.TrimSpace(cfg.Address) == "" {
		return nil, fmt.Errorf("%w: falkordb.address 不能为空", gorm.ErrInvalidData)
	}
	if err := ValidateIdentifier(cfg.Graph); err != nil {
		return nil, err
	}
	rdb := redis.NewClient(&redis.Options{
		Addr:                  cfg.Address,
		Username:              cfg.Username,
		Password:              cfg.Password,
		ContextTimeoutEnabled: true,
		MaxRetries:            cfg.MaxRetries,
		MinRetryBackoff:       cfg.MinRetryBackoff,
		MaxRetryBackoff:       cfg.MaxRetryBackoff,
		DialTimeout:           cfg.DialTimeout,
		ReadTimeout:           cfg.ReadTimeout,
		WriteTimeout:          cfg.WriteTimeout,
	})
	// 先借用 falkordb.FalkorDB 构建独立的 Graph 元数据缓存实例，不把后台连接留给无 ctx 的默认路径。
	graph := (&falkordb.FalkorDB{}).SelectGraph(cfg.Graph)
	client, err := openWithExecutorAndGraph(ctx, cfg.Graph, &redisExecutor{client: rdb}, graph, opts...)
	if err != nil {
		return nil, err
	}
	return client, nil
}

func openWithExecutor(ctx context.Context, graphName string, exec executor, opts ...Option) (*Client, error) {
	if err := ValidateIdentifier(graphName); err != nil {
		return nil, err
	}
	return openWithExecutorAndGraph(ctx, graphName, exec, (&falkordb.FalkorDB{}).SelectGraph(graphName), opts...)
}

func openWithExecutorAndGraph(ctx context.Context, graphName string, exec executor, graph *falkordb.Graph, opts ...Option) (*Client, error) {
	client := newClientWithExecutorAndGraph(graphName, exec, graph, opts...)
	if err := client.Ping(ctx); err != nil {
		_ = exec.Close()
		return nil, err
	}
	return client, nil
}

func newClientWithExecutor(graphName string, exec executor, opts ...Option) *Client {
	return newClientWithExecutorAndGraph(graphName, exec, (&falkordb.FalkorDB{}).SelectGraph(graphName), opts...)
}

func newClientWithExecutorAndGraph(graphName string, exec executor, graph *falkordb.Graph, opts ...Option) *Client {
	c := &Client{
		graphName: graphName,
		exec:      exec,
		graph:     graph,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(c)
		}
	}
	return c
}

// GraphName 返回当前绑定的图名称。
func (c *Client) GraphName() string {
	if c == nil {
		return ""
	}
	return c.graphName
}

// Ping 验证图数据库连通性。
func (c *Client) Ping(ctx context.Context) error {
	if err := ensureClient(c); err != nil {
		return err
	}
	ctx, cancel, err := prepareContext(ctx, c.defaultTimeout)
	if err != nil {
		return err
	}
	defer cancel()

	if err := c.exec.Ping(ctx); err != nil {
		return classifyContextOrError(ctx, err)
	}
	return nil
}

// Close 关闭底层连接池。
func (c *Client) Close() error {
	if c == nil || c.exec == nil {
		return nil
	}
	return c.exec.Close()
}

// Exec 执行写 Cypher（GRAPH.QUERY）。
func (c *Client) Exec(ctx context.Context, cypher string, params map[string]any) (*falkordb.QueryResult, error) {
	return c.query(ctx, "GRAPH.QUERY", cypher, params)
}

// Read 执行只读 Cypher（GRAPH.RO_QUERY）。
func (c *Client) Read(ctx context.Context, cypher string, params map[string]any) (*falkordb.QueryResult, error) {
	return c.query(ctx, "GRAPH.RO_QUERY", cypher, params)
}

// EnsureIndex 为指定标签和属性创建图索引。
func (c *Client) EnsureIndex(ctx context.Context, label, prop string) error {
	if err := ensureClient(c); err != nil {
		return err
	}
	if err := ValidateIdentifier(label); err != nil {
		return err
	}
	if err := ValidateIdentifier(prop); err != nil {
		return err
	}
	_, err := c.Exec(ctx, fmt.Sprintf("CREATE INDEX FOR (n:%s) ON (n.%s)", label, prop), nil)
	return err
}

// EnsureUniqueConstraint 为指定标签和属性创建唯一约束。
func (c *Client) EnsureUniqueConstraint(ctx context.Context, label, prop string) error {
	if err := ensureClient(c); err != nil {
		return err
	}
	if err := ValidateIdentifier(label); err != nil {
		return err
	}
	if err := ValidateIdentifier(prop); err != nil {
		return err
	}
	ctx, cancel, err := prepareContext(ctx, c.defaultTimeout)
	if err != nil {
		return err
	}
	defer cancel()

	_, err = c.exec.Do(ctx, "GRAPH.CONSTRAINT", "CREATE", c.graphName, "UNIQUE", "NODE", label, "PROPERTIES", 1, prop)
	if err != nil {
		return classifyContextOrError(ctx, err)
	}
	return nil
}

func (c *Client) query(ctx context.Context, command, cypher string, params map[string]any) (*falkordb.QueryResult, error) {
	if err := ensureClient(c); err != nil {
		return nil, err
	}
	ctx, cancel, err := prepareContext(ctx, c.defaultTimeout)
	if err != nil {
		return nil, err
	}
	defer cancel()

	if strings.TrimSpace(cypher) == "" {
		return nil, fmt.Errorf("%w: Cypher 语句不能为空", gorm.ErrInvalidData)
	}
	normalized, err := NormalizeParams(params)
	if err != nil {
		return nil, err
	}
	fullQuery := cypher
	if len(normalized) > 0 {
		fullQuery = falkordb.BuildParamsHeader(normalized) + cypher
	}
	args := []any{command, c.graphName, fullQuery, "--compact"}
	if timeoutMs, err := resolveTimeoutMs(ctx, c.defaultTimeout); err != nil {
		return nil, err
	} else if timeoutMs > 0 {
		args = append(args, "timeout", timeoutMs)
	}

	raw, err := c.exec.Do(ctx, args...)
	if err != nil {
		return nil, classifyContextOrError(ctx, err)
	}

	c.schemaMu.Lock()
	defer c.schemaMu.Unlock()
	bridge := &schemaBridgeClient{ctx: ctx, exec: c.exec}
	c.graph.Conn = bridge
	defer func() {
		c.graph.Conn = nil
	}()

	result, err := falkordb.QueryResultNew(c.graph, raw)
	if err != nil {
		return nil, classifyContextOrError(ctx, err)
	}
	if bridge.err != nil {
		return nil, classifyContextOrError(ctx, bridge.err)
	}
	return result, nil
}

func ensureClient(c *Client) error {
	if c == nil || c.exec == nil || strings.TrimSpace(c.graphName) == "" {
		return apperr.New(apperr.CodeServiceUnavailable, "未配置图存储服务", gorm.ErrInvalidDB)
	}
	return nil
}

func prepareContext(ctx context.Context, defaultTimeout time.Duration) (context.Context, context.CancelFunc, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, func() {}, err
	}
	if _, hasDeadline := ctx.Deadline(); !hasDeadline && defaultTimeout > 0 {
		derived, cancel := context.WithTimeout(ctx, defaultTimeout)
		return derived, cancel, nil
	}
	return ctx, func() {}, nil
}

func resolveTimeoutMs(ctx context.Context, fallback time.Duration) (int, error) {
	if deadline, ok := ctx.Deadline(); ok {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return 0, context.DeadlineExceeded
		}
		ms := int(remaining.Milliseconds())
		if ms < 1 {
			ms = 1
		}
		return ms, nil
	}
	if fallback > 0 {
		ms := int(fallback.Milliseconds())
		if ms < 1 {
			ms = 1
		}
		return ms, nil
	}
	return 0, nil
}

func classifyContextOrError(ctx context.Context, err error) error {
	if err == nil {
		return nil
	}
	if ctx != nil && ctx.Err() != nil {
		return fmt.Errorf("%w: %w", ctx.Err(), err)
	}
	return classifyError(err)
}

func classifyError(err error) error {
	if err == nil {
		return nil
	}
	var structured *apperr.Error
	if errors.As(err, &structured) {
		return err
	}
	switch {
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled),
		errors.Is(err, apperr.ErrGraphNotFound), errors.Is(err, apperr.ErrGraphConflict),
		errors.Is(err, apperr.ErrInvalidGraphIdentifier), errors.Is(err, apperr.ErrGraphStore),
		errors.Is(err, gorm.ErrInvalidData):
		return err
	}
	lower := strings.ToLower(err.Error())
	if strings.Contains(lower, "timed out") || strings.Contains(lower, "timeout") && strings.Contains(lower, "query") {
		return fmt.Errorf("%w: %w", context.DeadlineExceeded, err)
	}
	if strings.Contains(lower, "unique constraint") || strings.Contains(lower, "already exists") ||
		strings.HasSuffix(lower, "is already indexed") {
		return fmt.Errorf("%w: %w", apperr.ErrGraphConflict, err)
	}
	return fmt.Errorf("%w: %w", apperr.ErrGraphStore, err)
}
