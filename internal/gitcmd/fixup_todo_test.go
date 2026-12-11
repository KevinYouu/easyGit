package gitcmd

import (
	"errors"
	"strings"
	"testing"
)

const fixupTodoFixture = `pick aaa1111 feat: one
pick bbb2222 fix: two
pick ccc3333 chore: three

# Rebase 1234567..ccc3333 onto 1234567 (3 commands)
#
# Commands:
# p, pick <commit> = use commit
`

// TestRewriteFixupTodoAdjacent 相邻源:目标行后紧跟 fixup 行,其余文本不变
func TestRewriteFixupTodoAdjacent(t *testing.T) {
	got, err := RewriteFixupTodo(fixupTodoFixture, "aaa1111", []string{"bbb2222"})
	if err != nil {
		t.Fatalf("RewriteFixupTodo() error = %v", err)
	}

	want := `pick aaa1111 feat: one
fixup bbb2222 fix: two
pick ccc3333 chore: three

# Rebase 1234567..ccc3333 onto 1234567 (3 commands)
#
# Commands:
# p, pick <commit> = use commit
`
	if got != want {
		t.Errorf("todo =\n%q\nwant\n%q", got, want)
	}
}

// TestRewriteFixupTodoCrossCommit 跨提交:源被搬到目标之后,中间提交原地保留
func TestRewriteFixupTodoCrossCommit(t *testing.T) {
	got, err := RewriteFixupTodo(fixupTodoFixture, "aaa1111", []string{"ccc3333"})
	if err != nil {
		t.Fatalf("RewriteFixupTodo() error = %v", err)
	}

	want := `pick aaa1111 feat: one
fixup ccc3333 chore: three
pick bbb2222 fix: two

# Rebase 1234567..ccc3333 onto 1234567 (3 commands)
#
# Commands:
# p, pick <commit> = use commit
`
	if got != want {
		t.Errorf("todo =\n%q\nwant\n%q", got, want)
	}
}

// TestRewriteFixupTodoSourceOlderThanTarget 源比目标旧:源移到目标之后
func TestRewriteFixupTodoSourceOlderThanTarget(t *testing.T) {
	got, err := RewriteFixupTodo(fixupTodoFixture, "ccc3333", []string{"aaa1111"})
	if err != nil {
		t.Fatalf("RewriteFixupTodo() error = %v", err)
	}

	lines := strings.Split(got, "\n")
	if lines[0] != "pick bbb2222 fix: two" {
		t.Errorf("lines[0] = %q", lines[0])
	}
	if lines[1] != "pick ccc3333 chore: three" {
		t.Errorf("lines[1] = %q", lines[1])
	}
	if lines[2] != "fixup aaa1111 feat: one" {
		t.Errorf("lines[2] = %q", lines[2])
	}
}

// TestRewriteFixupTodoKeepsTodoOrder 多个源按 todo 顺序(旧→新)紧贴目标
func TestRewriteFixupTodoKeepsTodoOrder(t *testing.T) {
	got, err := RewriteFixupTodo(fixupTodoFixture, "ccc3333", []string{"bbb2222", "aaa1111"})
	if err != nil {
		t.Fatalf("RewriteFixupTodo() error = %v", err)
	}
	lines := strings.Split(got, "\n")
	if lines[0] != "pick ccc3333 chore: three" || lines[1] != "fixup aaa1111 feat: one" || lines[2] != "fixup bbb2222 fix: two" {
		t.Errorf("todo 顺序错误:\n%s", got)
	}
}

// TestRewriteFixupTodoAbbreviatedCommands 兼容 rebase.abbreviateCommands 的 p/f
func TestRewriteFixupTodoAbbreviatedCommands(t *testing.T) {
	got, err := RewriteFixupTodo("p aaa1111 one\np bbb2222 two\n", "aaa1111", []string{"bbb2222"})
	if err != nil {
		t.Fatalf("RewriteFixupTodo() error = %v", err)
	}
	want := "p aaa1111 one\nfixup bbb2222 two\n"
	if got != want {
		t.Errorf("todo = %q, want %q", got, want)
	}
}

// TestRewriteFixupTodoNotPickLine 注释与 exec 行不被当成提交行
func TestRewriteFixupTodoNotPickLine(t *testing.T) {
	todo := "# pick aaa1111 commented\nexec make test\npick bbb2222 real pick\n"
	got, err := RewriteFixupTodo(todo, "aaa1111", []string{"bbb2222"})
	if !errors.Is(err, ErrTodoTargetMissing) {
		t.Fatalf("error = %v, want ErrTodoTargetMissing", err)
	}
	if got != "" {
		t.Errorf("失败时不应返回计划, got %q", got)
	}
}

// TestRewriteFixupTodoErrors 计划非法一律报错且不写半成品
func TestRewriteFixupTodoErrors(t *testing.T) {
	tests := []struct {
		name    string
		content string
		target  string
		sources []string
		want    error
	}{
		{name: "源为空", content: fixupTodoFixture, target: "aaa1111", want: ErrTodoInvalidSelection},
		{name: "源等于目标", content: fixupTodoFixture, target: "aaa1111", sources: []string{"aaa1111"}, want: ErrTodoInvalidSelection},
		{name: "源重复", content: fixupTodoFixture, target: "aaa1111", sources: []string{"bbb2222", "bbb2222"}, want: ErrTodoInvalidSelection},
		{name: "目标缺失", content: fixupTodoFixture, target: "ddd4444", sources: []string{"bbb2222"}, want: ErrTodoTargetMissing},
		{name: "源缺失", content: fixupTodoFixture, target: "aaa1111", sources: []string{"ddd4444"}, want: ErrTodoSourceMissing},
		{name: "无提交行", content: "# only comments\nnoop\n", target: "aaa1111", sources: []string{"bbb2222"}, want: ErrTodoEmptyInsertion},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := RewriteFixupTodo(tt.content, tt.target, tt.sources)
			if !errors.Is(err, tt.want) {
				t.Fatalf("error = %v, want %v", err, tt.want)
			}
			if got != "" {
				t.Errorf("失败时不应返回计划, got %q", got)
			}
		})
	}
}

// TestRewriteSquashTodo 首个目标 reword,其余 fixup
func TestRewriteSquashTodo(t *testing.T) {
	got, err := RewriteSquashTodo("pick aaa1111 one\npick bbb2222 two\npick ccc3333 three\n",
		[]string{"bbb2222", "ccc3333"}, "squashed")
	if err != nil {
		t.Fatalf("RewriteSquashTodo() error = %v", err)
	}
	want := "pick aaa1111 one\nreword bbb2222 two\nfixup ccc3333 three\n"
	if got != want {
		t.Errorf("todo = %q, want %q", got, want)
	}
}

// TestRewriteSquashTodoWithoutMessage 不注入消息时首个目标保持 pick
func TestRewriteSquashTodoWithoutMessage(t *testing.T) {
	got, err := RewriteSquashTodo("pick aaa1111 one\npick bbb2222 two\n", []string{"aaa1111", "bbb2222"}, "")
	if err != nil {
		t.Fatalf("RewriteSquashTodo() error = %v", err)
	}
	want := "pick aaa1111 one\nfixup bbb2222 two\n"
	if got != want {
		t.Errorf("todo = %q, want %q", got, want)
	}
}

// TestRewriteDropTodo 命中目标的行被删除,其余原样保留
func TestRewriteDropTodo(t *testing.T) {
	got, err := RewriteDropTodo("pick aaa1111 one\npick bbb2222 two\n# comment\n", []string{"bbb2222"})
	if err != nil {
		t.Fatalf("RewriteDropTodo() error = %v", err)
	}
	want := "pick aaa1111 one\n# comment\n"
	if got != want {
		t.Errorf("todo = %q, want %q", got, want)
	}
}
