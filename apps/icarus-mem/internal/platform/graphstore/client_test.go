package graphstore

import (
	"bufio"
	"context"
	"errors"
	"io"
	"math"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/FalkorDB/falkordb-go/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/platform/config"
)

type recordedCall struct {
	ctx  context.Context
	args []any
}

type fakeExecutor struct {
	calls     []recordedCall
	pingErr   error
	closeErr  error
	closed    bool
	doFn      func(ctx context.Context, args ...any) (any, error)
	graphName string
}

func (f *fakeExecutor) Ping(ctx context.Context) error {
	f.calls = append(f.calls, recordedCall{ctx: ctx, args: []any{"PING"}})
	return f.pingErr
}

func (f *fakeExecutor) Do(ctx context.Context, args ...any) (any, error) {
	f.calls = append(f.calls, recordedCall{ctx: ctx, args: args})
	if f.doFn != nil {
		return f.doFn(ctx, args...)
	}
	return compactEmptyResult(), nil
}

func (f *fakeExecutor) Close() error {
	f.closed = true
	return f.closeErr
}

func compactEmptyResult() []any {
	return []any{
		[]any{"Query internal execution time: 0.1 milliseconds"},
	}
}

func compactScalarRowsResult(columns []string, rows [][]any) []any {
	header := make([]any, 0, len(columns))
	for _, name := range columns {
		header = append(header, []any{int64(falkordb.COLUMN_SCALAR), name})
	}
	records := make([]any, 0, len(rows))
	for _, row := range rows {
		records = append(records, row)
	}
	return []any{
		header,
		records,
		[]any{"Query internal execution time: 0.2 milliseconds"},
	}
}

func compactScalarCell(v any) []any {
	switch val := v.(type) {
	case nil:
		return []any{int64(falkordb.VALUE_NULL), nil}
	case string:
		return []any{int64(falkordb.VALUE_STRING), val}
	case int64:
		return []any{int64(falkordb.VALUE_INTEGER), val}
	case bool:
		if val {
			return []any{int64(falkordb.VALUE_BOOLEAN), "true"}
		}
		return []any{int64(falkordb.VALUE_BOOLEAN), "false"}
	case float64:
		return []any{int64(falkordb.VALUE_DOUBLE), strconv.FormatFloat(val, 'f', -1, 64)}
	case []any:
		return []any{int64(falkordb.VALUE_ARRAY), val}
	default:
		panic("unsupported test scalar cell")
	}
}

func compactMapCell(m map[string]any) []any {
	flat := make([]any, 0, len(m)*2)
	for k, v := range m {
		flat = append(flat, k, compactScalarCell(v))
	}
	return []any{int64(falkordb.VALUE_MAP), flat}
}

func TestOpenValidationAndPingFailureClosesConn(t *testing.T) {
	_, err := Open(context.Background(), config.FalkorDB{Address: "", Graph: "icarus_mem"})
	code, _, _, _ := apperr.Resolve(err, apperr.CodeResourceNotFound)
	if code != apperr.CodeInvalidArgument {
		t.Fatalf("空 Address 期望 100001，实际 %d (%v)", code, err)
	}

	_, err = Open(context.Background(), config.FalkorDB{Address: "127.0.0.1:16379", Graph: "bad graph"})
	code, _, _, _ = apperr.Resolve(err, apperr.CodeResourceNotFound)
	if code != apperr.CodeInvalidArgument {
		t.Fatalf("非法 Graph 期望 100001，实际 %d (%v)", code, err)
	}

	exec := &fakeExecutor{pingErr: errors.New("dial tcp 10.0.0.8:16379: connection refused password=secret")}
	_, err = openWithExecutor(context.Background(), "icarus_mem", exec)
	if !exec.closed {
		t.Fatal("Ping 失败时必须关闭底层连接")
	}
	code, msg, _, internal := apperr.Resolve(err, apperr.CodeResourceNotFound)
	if code != apperr.CodeGraphStoreError || !internal {
		t.Fatalf("Ping 失败期望 900005 且 internal=true，实际 code=%d internal=%v err=%v", code, internal, err)
	}
	if strings.Contains(msg, "10.0.0.8") || strings.Contains(msg, "secret") {
		t.Fatalf("安全文案不能泄露内部地址或凭据: %q", msg)
	}
}

func TestClientNilAndContextTimeout(t *testing.T) {
	var nilClient *Client
	for name, err := range map[string]error{
		"Ping":  nilClient.Ping(context.Background()),
		"Close": nilClient.Close(),
	} {
		if name == "Close" {
			if err != nil {
				t.Fatalf("nil Client Close 应返回 nil，实际 %v", err)
			}
			continue
		}
		code, _, _, _ := apperr.Resolve(err, apperr.CodeResourceNotFound)
		if code != apperr.CodeServiceUnavailable {
			t.Fatalf("%s on nil Client 期望 900002，实际 %d", name, code)
		}
	}
	if _, err := nilClient.Exec(context.Background(), "RETURN 1", nil); err == nil {
		t.Fatal("nil Client Exec 应报错")
	}
	if _, err := nilClient.Read(context.Background(), "RETURN 1", nil); err == nil {
		t.Fatal("nil Client Read 应报错")
	}

	exec := &fakeExecutor{}
	client := newClientWithExecutor("icarus_mem", exec, WithDefaultTimeout(1500*time.Millisecond))

	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := client.Read(canceledCtx, "RETURN 1", nil)
	code, _, _, _ := apperr.Resolve(err, apperr.CodeResourceNotFound)
	if code != apperr.CodeOperationTimeout {
		t.Fatalf("已取消 ctx 期望 900003，实际 %d (%v)", code, err)
	}
	if len(exec.calls) != 0 {
		t.Fatal("已取消 ctx 不应向底层发请求")
	}

	dlCtx, dlCancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer dlCancel()
	if _, err := client.Read(dlCtx, "RETURN 1", nil); err != nil {
		t.Fatalf("正常 Read 失败: %v", err)
	}
	if len(exec.calls) != 1 {
		t.Fatalf("期望 1 次底层调用，实际 %d", len(exec.calls))
	}
	call := exec.calls[0]
	if call.ctx != dlCtx {
		t.Fatal("必须把调用方 ctx 传递给执行器")
	}
	if len(call.args) < 6 || call.args[0] != "GRAPH.RO_QUERY" || call.args[4] != "timeout" {
		t.Fatalf("期望 GRAPH.RO_QUERY 且透传 timeout 参数，实际 %#v", call.args)
	}
}

func TestClientExecReadAndErrorClassification(t *testing.T) {
	exec := &fakeExecutor{
		doFn: func(_ context.Context, args ...any) (any, error) {
			if args[0] == "GRAPH.QUERY" {
				return nil, errors.New("ERR Node already exists: unique constraint violation on :Memory(id)")
			}
			return nil, errors.New("ERR syntax error near secret Cypher MATCH (n)")
		},
	}
	client := newClientWithExecutor("icarus_mem", exec)

	_, err := client.Exec(context.Background(), "CREATE (n:Memory {id: $id})", map[string]any{"id": "123"})
	code, msg, _, _ := apperr.Resolve(err, apperr.CodeResourceNotFound)
	if code != apperr.CodeResourceConflict {
		t.Fatalf("唯一约束冲突期望 100005，实际 %d (%v)", code, err)
	}
	if strings.Contains(msg, "Memory") {
		t.Fatalf("错误文案不应暴露底层细节: %q", msg)
	}

	_, err = client.Read(context.Background(), "MATCH (n) RETURN n", nil)
	code, msg, _, internal := apperr.Resolve(err, apperr.CodeResourceNotFound)
	if code != apperr.CodeGraphStoreError || !internal {
		t.Fatalf("未知图查询错误期望 900005，实际 code=%d internal=%v err=%v", code, internal, err)
	}
	if strings.Contains(msg, "Cypher") || strings.Contains(msg, "secret") {
		t.Fatalf("错误文案不应暴露 Cypher 原文: %q", msg)
	}
}

func TestEnsureIndexOnRestoredFalkorDB(t *testing.T) {
	client := newClientWithExecutor("icarus_mem", &fakeExecutor{doFn: func(context.Context, ...any) (any, error) {
		return nil, errors.New("Attribute 'id' is already indexed")
	}})
	if err := client.EnsureIndex(t.Context(), "Memory", "id"); !errors.Is(err, apperr.ErrGraphConflict) {
		t.Fatalf("已存在的索引应按冲突处理而不是图服务故障: %v", err)
	}
}

func TestEnsureIndexAndConstraintValidation(t *testing.T) {
	exec := &fakeExecutor{}
	client := newClientWithExecutor("icarus_mem", exec)

	if err := client.EnsureIndex(context.Background(), "Memory", "id"); err != nil {
		t.Fatalf("EnsureIndex 失败: %v", err)
	}
	if err := client.EnsureUniqueConstraint(context.Background(), "Memory", "id"); err != nil {
		t.Fatalf("EnsureUniqueConstraint 失败: %v", err)
	}

	if err := client.EnsureIndex(context.Background(), "Memory; DROP", "id"); !errors.Is(err, apperr.ErrInvalidGraphIdentifier) {
		t.Fatalf("非法 label 必须返回 ErrInvalidGraphIdentifier，实际 %v", err)
	}
	if err := client.EnsureUniqueConstraint(context.Background(), "Memory", "id}"); !errors.Is(err, apperr.ErrInvalidGraphIdentifier) {
		t.Fatalf("非法 prop 必须返回 ErrInvalidGraphIdentifier，实际 %v", err)
	}
}

func TestValidateIdentifier(t *testing.T) {
	for _, valid := range []string{"Memory", "LINK_TO", "_node_1", "a"} {
		if err := ValidateIdentifier(valid); err != nil {
			t.Fatalf("合法标识符 %q 不应报错: %v", valid, err)
		}
	}
	for _, invalid := range []string{"", "1abc", "bad name", "bad-name", "Memory;MATCH", "a.b", "$id", "id}", "id\x00"} {
		err := ValidateIdentifier(invalid)
		if !errors.Is(err, apperr.ErrInvalidGraphIdentifier) {
			t.Fatalf("非法标识符 %q 期望 ErrInvalidGraphIdentifier，实际 %v", invalid, err)
		}
	}
}

func TestNormalizeValuePreventsDriverPanic(t *testing.T) {
	id := uuid.MustParse("01900000-0000-7000-8000-000000000001")
	now := time.Date(2026, 12, 1, 10, 20, 30, 123000000, time.FixedZone("UTC+8", 8*3600))
	str := "hello"
	var nilPtr *string

	params, err := NormalizeParams(map[string]any{
		"id":      id,
		"created": now,
		"count32": int32(42),
		"score32": float32(0.5),
		"ptr":     &str,
		"nilPtr":  nilPtr,
		"tags":    []string{"a", "b"},
		"ids":     []uuid.UUID{id},
		"nums":    []int32{1, 2},
	})
	if err != nil {
		t.Fatalf("合法参数标准化失败: %v", err)
	}
	if params["id"] != id.String() {
		t.Fatalf("UUID 期望转为字符串，实际 %#v", params["id"])
	}
	if params["created"] != "2026-12-01T02:20:30.123Z" {
		t.Fatalf("time.Time 期望转为 UTC RFC3339Nano，实际 %#v", params["created"])
	}
	if params["count32"] != int64(42) || params["score32"] != float64(0.5) {
		t.Fatalf("数值类型期望转为 int64/float64，实际 %#v %#v", params["count32"], params["score32"])
	}
	if params["ptr"] != "hello" || params["nilPtr"] != nil {
		t.Fatalf("指针转换错误: %#v %#v", params["ptr"], params["nilPtr"])
	}

	// 验证送入 falkordb.BuildParamsHeader 绝不 panic
	header := falkordb.BuildParamsHeader(params)
	if !strings.HasPrefix(header, "CYPHER ") {
		t.Fatalf("BuildParamsHeader 输出异常: %q", header)
	}

	type nested struct{ X int }
	for name, bad := range map[string]any{
		"NaN":       math.NaN(),
		"Inf":       math.Inf(1),
		"NUL":       "abc\x00def",
		"Uint64Max": uint64(math.MaxUint64),
		"Struct":    nested{X: 1},
		"NilUUID":   uuid.Nil,
	} {
		_ = name
		if _, err := NormalizeValue(bad); err == nil {
			t.Fatalf("%s 应被拒绝", name)
		}
	}
	if _, err := NormalizeParams(map[string]any{"bad key": 1}); !errors.Is(err, apperr.ErrInvalidGraphIdentifier) {
		t.Fatalf("非法参数键应返回 ErrInvalidGraphIdentifier，实际 %v", err)
	}
}

func TestRealExecutorConfigurationAndContextDeadline(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()

	done := make(chan struct{})
	defer close(done)
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer func() { _ = c.Close() }()
				reader := bufio.NewReader(c)
				for {
					line, err := reader.ReadString('\n')
					if err != nil {
						return
					}
					if !strings.HasPrefix(line, "*") {
						continue
					}
					argc, err := strconv.Atoi(strings.TrimSpace(line[1:]))
					if err != nil {
						return
					}
					parts := make([]string, 0, argc)
					for i := 0; i < argc; i++ {
						szLine, err := reader.ReadString('\n')
						if err != nil || !strings.HasPrefix(szLine, "$") {
							return
						}
						sz, err := strconv.Atoi(strings.TrimSpace(szLine[1:]))
						if err != nil {
							return
						}
						buf := make([]byte, sz+2)
						if _, err := io.ReadFull(reader, buf); err != nil {
							return
						}
						parts = append(parts, string(buf[:sz]))
					}
					if len(parts) == 0 {
						continue
					}
					cmd := strings.ToUpper(parts[0])
					switch cmd {
					case "HELLO":
						_, _ = c.Write([]byte("-ERR unknown command 'HELLO'\r\n"))
					case "PING":
						_, _ = c.Write([]byte("+PONG\r\n"))
					case "CLIENT":
						_, _ = c.Write([]byte("+OK\r\n"))
					case "GRAPH.RO_QUERY":
						select {
						case <-time.After(220 * time.Millisecond):
							_, _ = c.Write([]byte("*1\r\n*1\r\n$40\r\nQuery internal execution time: 0.1 ms\r\n"))
						case <-done:
							return
						}
					default:
						_, _ = c.Write([]byte("+OK\r\n"))
					}
				}
			}(conn)
		}
	}()

	client, err := Open(context.Background(), config.FalkorDB{
		Address:         ln.Addr().String(),
		Graph:           "test_graph",
		MaxRetries:      2,
		MinRetryBackoff: 5 * time.Millisecond,
		MaxRetryBackoff: 20 * time.Millisecond,
		DialTimeout:     500 * time.Millisecond,
		ReadTimeout:     time.Second,
		WriteTimeout:    time.Second,
	})
	if err != nil {
		t.Fatalf("Open 连接本地测试 RESP 服务失败: %v", err)
	}
	defer func() { _ = client.Close() }()

	// 只检查本项目的配置透传，不重新测试驱动自身的重试算法。
	options := client.exec.(*redisExecutor).client.(*redis.Client).Options()
	if options.MaxRetries != 2 || options.MinRetryBackoff != 5*time.Millisecond || options.MaxRetryBackoff != 20*time.Millisecond {
		t.Fatalf("客户端重试配置未透传: retries=%d backoff=%v..%v", options.MaxRetries, options.MinRetryBackoff, options.MaxRetryBackoff)
	}
	if options.DialTimeout != 500*time.Millisecond || options.ReadTimeout != time.Second || options.WriteTimeout != time.Second || !options.ContextTimeoutEnabled {
		t.Fatalf("客户端连接或读写超时配置未透传")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err = client.Read(ctx, "RETURN 1", nil)
	elapsed := time.Since(start)
	if err == nil {
		t.Fatalf("35ms 超时在 220ms 慢响应下必须报错 (elapsed=%v)", elapsed)
	}
	code, _, _, _ := apperr.Resolve(err, apperr.CodeResourceNotFound)
	if code != apperr.CodeOperationTimeout {
		t.Fatalf("超时期望映射为 900003，实际 code=%d err=%v", code, err)
	}
	if elapsed > 150*time.Millisecond {
		t.Fatalf("上下文超时应快速返回而非等待慢响应: elapsed=%v", elapsed)
	}

	exec := &fakeExecutor{
		doFn: func(_ context.Context, _ ...any) (any, error) {
			return nil, errors.New("Query timed out")
		},
	}
	fakeClient := newClientWithExecutor("icarus_mem", exec)
	_, err = fakeClient.Read(context.Background(), "RETURN 1", nil)
	code, _, _, _ = apperr.Resolve(err, apperr.CodeResourceNotFound)
	if code != apperr.CodeOperationTimeout {
		t.Fatalf("服务端 Query timed out 期望 900003，实际 %d (%v)", code, err)
	}
}

func TestBareNodeDecodeUsesCallContextAndPropagatesSchemaError(t *testing.T) {
	var seenCtxs []context.Context
	exec := &fakeExecutor{
		doFn: func(ctx context.Context, args ...any) (any, error) {
			seenCtxs = append(seenCtxs, ctx)
			if args[0] == "GRAPH.RO_QUERY" {
				// 返回一个 COLUMN_NODE，引用 label idx=0，触发 schema.getLabel(0) -> CALL db.labels()
				return []any{
					[]any{[]any{int64(falkordb.COLUMN_NODE), "n"}},
					[]any{
						[]any{
							[]any{int64(1), []any{int64(0)}, []any{}},
						},
					},
					[]any{"Query internal execution time: 0.1 milliseconds"},
				}, nil
			}
			return nil, errors.New("NOPERM user has no permissions to execute CALL db.labels")
		},
	}
	client := newClientWithExecutor("icarus_mem", exec)
	type ctxKey struct{}
	reqCtx := context.WithValue(context.Background(), ctxKey{}, "trace-1")

	_, err := client.Read(reqCtx, "MATCH (n) RETURN n", nil)
	if err == nil {
		t.Fatal("schema 刷新失败时 Read 绝不能静默吞错并返回 nil error")
	}
	if len(seenCtxs) < 2 {
		t.Fatalf("期望 schema 刷新也通过执行器发出，实际调用次数 %d", len(seenCtxs))
	}
	if seenCtxs[1].Value(ctxKey{}) != "trace-1" {
		t.Fatal("schema 刷新调用必须携带调用方 ctx")
	}
}
