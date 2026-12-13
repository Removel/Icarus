package rule

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
)

type Rule struct {
	Action      string `gorm:"primaryKey"`
	Target      string
	Method      string
	Path        string
	Protocol    string
	AllowUser   bool
	AllowAgent  bool
	Enabled     bool
	Description string
}

func (r Rule) Allows(kind string) bool {
	return r.Enabled && ((kind == "user" && r.AllowUser) || (kind == "agent" && r.AllowAgent))
}

var (
	ErrInvalid = errors.New("规则无效或路由冲突")
	ErrExists  = errors.New("能力已注册")
	ErrMissing = errors.New("接口未注册")
	name       = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$`)
)

type snapshot struct {
	rules  map[string]Rule
	routes map[string]Rule
	mux    *http.ServeMux
}

type Manager struct {
	targets []string
	save    func(ctx context.Context, r Rule, remove bool) error
	mu      sync.Mutex
	current atomic.Pointer[snapshot]
}

func New(targets []string, rules []Rule, save func(context.Context, Rule, bool) error) (*Manager, error) {
	m := &Manager{targets: targets, save: save}
	records := make(map[string]Rule, len(rules))
	for _, r := range rules {
		records[r.Action] = r
	}
	s, err := m.build(records)
	if err != nil {
		return nil, err
	}
	m.current.Store(s)
	return m, nil
}

func (m *Manager) build(records map[string]Rule) (*snapshot, error) {
	s := &snapshot{rules: records, routes: make(map[string]Rule), mux: http.NewServeMux()}
	for _, r := range records {
		// 旧 permission 行尚未补全路由，只允许管理，不参与匹配。
		if !r.Enabled && r.Target == "" && r.Method == "" && r.Path == "" {
			continue
		}
		if !name.MatchString(r.Action) || !slices.Contains(m.targets, r.Target) || !validRoute(r) {
			return nil, ErrInvalid
		}
		p := r.Method + " /" + r.Target + r.Path
		// ServeMux 以斜杠结尾的模板默认匹配整棵子树，代理只允许精确匹配。
		if strings.HasSuffix(p, "/") {
			p += "{$}"
		}
		if !register(s.mux, p) {
			return nil, ErrInvalid
		}
		s.routes[p] = r
	}
	return s, nil
}

// ServeMux 对语法错误和有歧义的模板会 panic；只在注册时转成校验错误。
func register(mux *http.ServeMux, pattern string) (ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	mux.Handle(pattern, http.NotFoundHandler())
	return true
}

func validRoute(r Rule) bool {
	switch r.Method {
	case "GET", "POST", "PUT", "DELETE", "PATCH", "HEAD", "OPTIONS":
	default:
		return false
	}
	switch r.Protocol {
	case "http", "sse":
	case "websocket":
		if r.Method != "GET" {
			return false
		}
	default:
		return false
	}
	return strings.HasPrefix(r.Path, "/") && len(r.Path) <= 512 && !strings.ContainsAny(r.Path, "?#%\\ \t\n\r$") && !strings.Contains(r.Path, "...") && safePath(r.Path)
}

func safePath(path string) bool {
	if !strings.HasPrefix(path, "/") || strings.Contains(path, "//") || strings.Contains(path, "\\") {
		return false
	}
	for part := range strings.SplitSeq(path, "/") {
		if part == "." || part == ".." {
			return false
		}
	}
	return true
}

func (m *Manager) Match(target, method, path string) (Rule, bool) {
	if !safePath(path) {
		return Rule{}, false
	}
	s := m.current.Load()
	_, pattern := s.mux.Handler(&http.Request{Method: method, URL: &url.URL{Path: "/" + target + path}})
	r, ok := s.routes[pattern]
	// 不继承 ServeMux 的 GET → HEAD 和自动补尾斜杠行为。
	return r, ok && r.Method == method && r.Target == target && strings.HasSuffix(path, "/") == strings.HasSuffix(r.Path, "/")
}

func (m *Manager) List() []Rule {
	records := m.current.Load().rules
	out := make([]Rule, 0, len(records))
	for _, a := range slices.Sorted(maps.Keys(records)) {
		out = append(out, records[a])
	}
	return out
}

func (m *Manager) Get(action string) (Rule, bool) {
	r, ok := m.current.Load().rules[action]
	return r, ok
}

func (m *Manager) Create(ctx context.Context, r Rule) error {
	return m.change(ctx, r, true, false, nil)
}
func (m *Manager) Update(ctx context.Context, r Rule) error {
	return m.change(ctx, r, false, false, nil)
}
func (m *Manager) SetEnabled(ctx context.Context, action string, enabled bool) error {
	return m.change(ctx, Rule{Action: action}, false, false, &enabled)
}
func (m *Manager) Delete(ctx context.Context, action string) error {
	return m.change(ctx, Rule{Action: action}, false, true, nil)
}

func (m *Manager) change(ctx context.Context, r Rule, create, remove bool, enabled *bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	old, exists := m.Get(r.Action)
	if create && exists {
		return ErrExists
	}
	if !create && !exists {
		return ErrMissing
	}
	if enabled != nil {
		r = old
		r.Enabled = *enabled
	}
	records := maps.Clone(m.current.Load().rules)
	if remove {
		delete(records, r.Action)
	} else {
		if r.Target == "" {
			return ErrInvalid
		}
		if r.Protocol == "" {
			r.Protocol = "http"
		}
		records[r.Action] = r
	}
	next, err := m.build(records)
	if err != nil {
		return err
	}
	if err = m.save(ctx, r, remove); err != nil {
		return err
	}
	m.current.Store(next)
	return nil
}
