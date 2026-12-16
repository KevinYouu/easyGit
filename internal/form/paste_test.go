package form

import "testing"

func TestNormalizePaste(t *testing.T) {
	tests := []struct {
		name    string
		content string
		policy  pastePolicy
		want    string
	}{
		{name: "raw 原样返回", content: "\x1b[31ma\r\nb\x1b[0m", policy: pasteRaw, want: "\x1b[31ma\r\nb\x1b[0m"},
		{name: "单行尾随换行折叠", content: "main\r\n", policy: pasteSingleLine, want: "main"},
		{name: "单行多段合并", content: " fix: bug \r\n\r\n body \n", policy: pasteSingleLine, want: "fix: bug body"},
		{name: "单行裸 CR 折叠", content: "a\rb", policy: pasteSingleLine, want: "a b"},
		{name: "单行剥离 ANSI", content: "\x1b[1mfeat\x1b[0m\r\n", policy: pasteSingleLine, want: "feat"},
		{name: "单行空内容", content: "\r\n \n", policy: pasteSingleLine, want: ""},
		{name: "多行 CRLF 规范为 LF", content: "line one\r\nline two", policy: pasteMultiline, want: "line one\nline two"},
		{name: "多行保留缩进与空行", content: " a\n\n b ", policy: pasteMultiline, want: " a\n\n b "},
		{name: "多行裸 CR 规范为 LF", content: "a\rb", policy: pasteMultiline, want: "a\nb"},
		{name: "多行剥离 ANSI", content: "\x1b[32m+\x1b[0m\r\ntext", policy: pasteMultiline, want: "+\ntext"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := normalizePaste(tt.content, tt.policy); got != tt.want {
				t.Errorf("normalizePaste(%q, %v) = %q, want %q", tt.content, tt.policy, got, tt.want)
			}
		})
	}
}
