package form

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// pastePolicy 粘贴内容归一化策略:单行字段折叠换行,多行字段只规范换行。
type pastePolicy int

const (
	pasteRaw pastePolicy = iota
	pasteSingleLine
	pasteMultiline
)

// normalizePaste 按策略归一化终端粘贴内容:bubbletea 的 bracketed paste
// 原样携带 CRLF,textinput 会把每个 \r/\n 变成空格,textarea 会把 CRLF
// 变成双换行,故统一在进入字段前处理。
func normalizePaste(content string, policy pastePolicy) string {
	if policy == pasteRaw {
		return content
	}
	s := strings.ReplaceAll(ansi.Strip(content), "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")

	switch policy {
	case pasteSingleLine:
		parts := make([]string, 0, strings.Count(s, "\n")+1)
		for line := range strings.SplitSeq(s, "\n") {
			if line = strings.TrimSpace(line); line != "" {
				parts = append(parts, line)
			}
		}
		return strings.Join(parts, " ")
	case pasteMultiline:
		return s
	default:
		return content
	}
}
