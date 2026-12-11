package gitcmd

import (
	"errors"
	"fmt"
	"strings"
	"unicode"
)

// RebaseEditorConfig 隐藏子命令 _internal_rebase_editor 的入参(JSON 经环境变量传入)。
// squash/drop 沿用 mode/targets/message,fixup 额外用 sources 表示要折叠的提交。
type RebaseEditorConfig struct {
	Mode    string   `json:"mode"`
	Targets []string `json:"targets,omitempty"`
	Sources []string `json:"sources,omitempty"`
	Message string   `json:"message,omitempty"`
}

var (
	ErrTodoEmptyInsertion   = errors.New("rebase todo has no commit lines")
	ErrTodoTargetMissing    = errors.New("target commit missing from rebase todo")
	ErrTodoTargetDuplicate  = errors.New("target commit appears multiple times in rebase todo")
	ErrTodoSourceMissing    = errors.New("source commit missing from rebase todo")
	ErrTodoSourceDuplicate  = errors.New("source commit appears multiple times in rebase todo")
	ErrTodoInvalidSelection = errors.New("invalid fixup selection")
)

// RewriteFixupTodo 把每个源提交行搬到目标提交行之后并改为 fixup:
// 目标提交原样保留(信息不变),源提交的补丁折进目标,其余行(注释/空行/exec)
// 顺序与文本逐字节不变。源按 todo 顺序(旧→新)紧贴目标,保持补丁间相对顺序。
// 任一所选提交在计划中缺失(如合并提交会被扁平化、干净摘取会被 git 预先丢弃)
// 即报错,绝不写出半成品计划——调用方据此让 git 中止变基,历史不受影响。
func RewriteFixupTodo(content, target string, sources []string) (string, error) {
	if target == "" || len(sources) == 0 {
		return "", ErrTodoInvalidSelection
	}

	selected := make(map[string]bool, len(sources))
	for _, source := range sources {
		if source == "" || sameTodoHash(source, target) {
			return "", fmt.Errorf("%w: %s", ErrTodoInvalidSelection, source)
		}
		for existing := range selected {
			if sameTodoHash(existing, source) {
				return "", fmt.Errorf("%w: %s", ErrTodoInvalidSelection, source)
			}
		}
		selected[source] = true
	}

	lines := strings.Split(content, "\n")
	targetLine := -1
	pickLines := 0
	sourceLine := make(map[int]string, len(sources))
	matchedSources := make(map[string]int, len(sources))

	for i, line := range lines {
		hash, ok := todoPickHash(line)
		if !ok {
			continue
		}
		pickLines++
		if sameTodoHash(hash, target) {
			if targetLine >= 0 {
				return "", fmt.Errorf("%w: %s", ErrTodoTargetDuplicate, target)
			}
			targetLine = i
			continue
		}
		for _, source := range sources {
			if sameTodoHash(hash, source) {
				if _, dup := sourceLine[i]; dup {
					continue
				}
				if _, seen := matchedSources[source]; seen {
					return "", fmt.Errorf("%w: %s", ErrTodoSourceDuplicate, source)
				}
				matchedSources[source] = i
				sourceLine[i] = source
			}
		}
	}

	if pickLines == 0 {
		return "", ErrTodoEmptyInsertion
	}
	if targetLine < 0 {
		return "", fmt.Errorf("%w: %s", ErrTodoTargetMissing, target)
	}
	for _, source := range sources {
		if _, ok := matchedSources[source]; !ok {
			return "", fmt.Errorf("%w: %s", ErrTodoSourceMissing, source)
		}
	}

	// 源按 todo 顺序(旧→新)收集,保序插入目标行之后
	sourcesInOrder := make([]string, 0, len(sources))
	for i := range lines {
		if _, ok := sourceLine[i]; ok {
			sourcesInOrder = append(sourcesInOrder, lines[i])
		}
	}

	rewritten := make([]string, 0, len(lines))
	for i, line := range lines {
		if i == targetLine {
			rewritten = append(rewritten, line)
			for _, source := range sourcesInOrder {
				rewritten = append(rewritten, setTodoAction(source, "fixup"))
			}
			continue
		}
		if _, ok := sourceLine[i]; ok {
			continue
		}
		rewritten = append(rewritten, line)
	}
	return strings.Join(rewritten, "\n"), nil
}

// RewriteSquashTodo 合并连续提交:首个目标 reword 承载新消息,其余目标 fixup。
func RewriteSquashTodo(content string, targets []string, message string) (string, error) {
	lines := strings.Split(content, "\n")
	rewritten := make([]string, 0, len(lines))
	firstTargetSeen := false

	for _, line := range lines {
		hash, ok := todoPickHash(line)
		if ok && todoHashIn(hash, targets) {
			if !firstTargetSeen {
				firstTargetSeen = true
				if message != "" {
					rewritten = append(rewritten, setTodoAction(line, "reword"))
				} else {
					rewritten = append(rewritten, line)
				}
			} else {
				rewritten = append(rewritten, setTodoAction(line, "fixup"))
			}
			continue
		}
		rewritten = append(rewritten, line)
	}
	return strings.Join(rewritten, "\n"), nil
}

// RewriteDropTodo 删除命中目标的提交行,其余行保持不变。
func RewriteDropTodo(content string, targets []string) (string, error) {
	lines := strings.Split(content, "\n")
	rewritten := make([]string, 0, len(lines))
	for _, line := range lines {
		if hash, ok := todoPickHash(line); ok && todoHashIn(hash, targets) {
			continue
		}
		rewritten = append(rewritten, line)
	}
	return strings.Join(rewritten, "\n"), nil
}

// todoPickHash 解析 pick 行的提交哈希:行首命令为 pick/p,第二个字段为 4-40 位
// 十六进制。注释行(含 "# pick ...")、空行与 exec/break 等命令一律不匹配。
// git 保证即使配置了 rebase.instructionFormat,缩写哈希也始终前置为第二个字段。
func todoPickHash(line string) (string, bool) {
	trimmed := strings.TrimLeft(line, " \t")
	if trimmed == "" || strings.HasPrefix(trimmed, "#") {
		return "", false
	}
	idx := strings.IndexFunc(trimmed, unicode.IsSpace)
	if idx < 0 {
		return "", false
	}
	action := trimmed[:idx]
	if action != "pick" && action != "p" {
		return "", false
	}
	fields := strings.Fields(trimmed[idx:])
	if len(fields) == 0 {
		return "", false
	}
	hash := fields[0]
	if len(hash) < 4 || len(hash) > 40 {
		return "", false
	}
	for _, r := range hash {
		if !isHexRune(r) {
			return "", false
		}
	}
	return hash, true
}

// setTodoAction 只替换行首命令词,哈希、主题、缩进与空白全部原样保留。
func setTodoAction(line, action string) string {
	trimmed := strings.TrimLeft(line, " \t")
	lead := line[:len(line)-len(trimmed)]
	idx := strings.IndexFunc(trimmed, unicode.IsSpace)
	if idx < 0 {
		return lead + action
	}
	return lead + action + trimmed[idx:]
}

func todoHashIn(hash string, targets []string) bool {
	for _, target := range targets {
		if sameTodoHash(hash, target) {
			return true
		}
	}
	return false
}

// sameTodoHash 哈希前缀双向匹配:所选集合来自 %h,变基计划也输出短哈希,
// 两者长度一致,但任一侧更长时仍按前缀命中。
func sameTodoHash(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	return strings.HasPrefix(a, b) || strings.HasPrefix(b, a)
}

func isHexRune(r rune) bool {
	return (r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F')
}
