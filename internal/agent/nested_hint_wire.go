package agent

// 工具触及路径的收集器与嵌套指令提醒的注入载荷。
//
// 工具派发完成后把 read/edit/write/glob/grep 的路径与 bash cwd 交给 Add，
// 请求前调用 Reminder 得到一条有界提醒，由调用方经 injectSteeringAs(extra...)
// 追加到下一轮用户消息。本文件不触碰 loop.go/loop_helpers.go：它只提供纯状态
// 容器与字符串载荷，接线点在循环的工具派发处与轮次边界（由上层完成）。

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"sync"
)

// 工具触及路径后的「嵌套指令文件」提醒。
//
// 这里刻意只保留收集器与载荷，不 import internal/memory：发现哪些 AGENTS.md
// 适用需要读文件系统，那是装配层的职责。按 AGENTS.md 的依赖解环范式，
// 接口定义在消费方（本包），实现由 app 注入——agent 因此不必为了生成一条
// 字符串提醒而依赖扩展层的 memory 包。

// NestedHintFunc 把工作区根与一批触及路径投影为一条有界的嵌套指令提醒。
// 无适用文件时返回空串。实现由装配层注入（通常是 memory.NestedInstructionHint）；
// 未注入时 Reminder 返回空串，注入是空操作，默认路径逐字节不变。
type NestedHintFunc func(root string, paths []string) string

// pathArgKeys 是工具参数里常见的路径键。只识别这些键，使提醒注入保持保守：
// 未知参数形态的调用不会触及收集器，默认路径逐字节不变。
var pathArgKeys = []string{"path", "file_path", "filePath", "filepath", "file", "cwd", "dir", "directory", "paths", "files"}

// TouchedPathCollector 在一次运行内收集工具触及的路径，去重且有界。
// 线程安全：工具可能在子代理/后台路径上并发派发。
type TouchedPathCollector struct {
	mu    sync.Mutex
	root  string
	paths []string
	seen  map[string]bool
	// hint 是注入的发现函数；nil 表示不注入嵌套指令提醒。
	hint NestedHintFunc
	// limit 是收集路径的上限。零值时用 defaultTouchedPathLimit，
	// 使手工构造的收集器也安全有界。
	limit int
}

// defaultTouchedPathLimit 是未显式设置上限时的收集条数。
// 与 memory.TouchedPathLimit 保持一致（200），但这里不能引用它——
// 那正是本文件要解开的依赖。
const defaultTouchedPathLimit = 200

// NewTouchedPathCollector 返回绑定到工作区根目录的收集器。
// hint 为 nil 时 Reminder 恒返回空串（不注入嵌套指令提醒）。
func NewTouchedPathCollector(root string, hint NestedHintFunc) *TouchedPathCollector {
	return &TouchedPathCollector{root: root, seen: map[string]bool{}, hint: hint}
}

// maxPaths 返回本次收集的上限。
func (c *TouchedPathCollector) maxPaths() int {
	if c.limit > 0 {
		return c.limit
	}
	return defaultTouchedPathLimit
}

// Add 记录一批触及路径。空白项被忽略；达到 TouchedPathLimit 后丢弃新项。
func (c *TouchedPathCollector) Add(paths ...string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, p := range paths {
		if p == "" {
			continue
		}
		key := filepath.Clean(p)
		if c.root != "" && !filepath.IsAbs(key) {
			key = filepath.Join(c.root, key)
		}
		key = filepath.Clean(key)
		if c.seen[key] {
			continue
		}
		if len(c.paths) >= c.maxPaths() {
			break
		}
		c.seen[key] = true
		c.paths = append(c.paths, p)
	}
}

// Reminder 发现与已收集路径相关的嵌套指令文件，返回只含路径的有界提醒。
// 没有发现时返回空串，调用方应跳过注入。
func (c *TouchedPathCollector) Reminder() string {
	if c == nil || c.hint == nil {
		return ""
	}
	c.mu.Lock()
	paths := append([]string(nil), c.paths...)
	root := c.root
	c.mu.Unlock()
	if len(paths) == 0 {
		return ""
	}
	return c.hint(root, paths)
}

// Reset 清空已收集的路径。新回合或手术式回退后调用，避免旧提醒重复注入。
func (c *TouchedPathCollector) Reset() {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.paths = nil
	c.seen = map[string]bool{}
}

// Count 返回当前已收集的去重路径数。
func (c *TouchedPathCollector) Count() int {
	if c == nil {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.paths)
}

// touchedPathsForCall 从一次工具调用的参数字节中提取它触及的工作区路径。
// 递归遍历已知路径键下的字符串与数组；解析失败时返回空，使嵌套提醒保持零副作用。
func touchedPathsForCall(args string) []string {
	var obj map[string]any
	if json.Unmarshal([]byte(args), &obj) != nil {
		return nil
	}
	var out []string
	var collect func(any)
	collect = func(v any) {
		switch x := v.(type) {
		case string:
			if s := strings.TrimSpace(x); s != "" {
				out = append(out, s)
			}
		case []any:
			for _, elem := range x {
				collect(elem)
			}
		case map[string]any:
			for _, key := range pathArgKeys {
				if inner, ok := x[key]; ok {
					collect(inner)
				}
			}
		}
	}
	for _, key := range pathArgKeys {
		if v, ok := obj[key]; ok {
			collect(v)
		}
	}
	return out
}
