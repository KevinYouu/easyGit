package gitcmd

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/KevinYouu/easyGit/internal/config"
	"github.com/KevinYouu/easyGit/internal/testutil"
)

// TestFixupEndToEnd 端到端(编译真实可执行文件后走生产链路
// Fixup → RunInternalRebase → git rebase -i → 隐藏序列编辑器子命令)。
func TestFixupEndToEnd(t *testing.T) {
	if testing.Short() {
		t.Skip("端到端用例需编译 easyGit 二进制,短测试跳过")
	}

	binary := buildEasyGitBinary(t)
	oldExe := executablePath
	executablePath = func() (string, error) { return binary, nil }
	t.Cleanup(func() { executablePath = oldExe })

	t.Run("跨提交折叠到根提交", func(t *testing.T) {
		dir, hashes := setupFixupRepo(t, 3)
		treeBefore, _ := execOutput(t, dir, "rev-parse", "HEAD^{tree}")

		stubFixupSelection(t, fixupModeCommits, hashes[0], []string{hashes[2]})

		if err := Fixup(); err != nil {
			t.Fatalf("Fixup() error = %v", err)
		}

		assertCommitCount(t, dir, 2)
		if tree, _ := execOutput(t, dir, "rev-parse", "HEAD^{tree}"); tree != treeBefore {
			t.Errorf("折叠不改内容: HEAD tree = %s, want %s", tree, treeBefore)
		}
		// 目标提交(根提交)保留自己的信息,源提交信息消失
		subjects, _ := execOutput(t, dir, "log", "--format=%s")
		if !containsLine(subjects, "commit f0.txt") {
			t.Errorf("目标提交信息应保留:\n%s", subjects)
		}
		if containsLine(subjects, "commit f2.txt") {
			t.Errorf("源提交应被折叠:\n%s", subjects)
		}
		// 根提交(现为 HEAD~1)同时包含自己的与源提交的文件
		files, _ := execOutput(t, dir, "show", "--name-only", "--pretty=format:", "HEAD~1")
		if !containsLine(files, "f0.txt") || !containsLine(files, "f2.txt") {
			t.Errorf("目标提交应包含两个文件:\n%s", files)
		}
	})

	t.Run("相邻折叠", func(t *testing.T) {
		dir, hashes := setupFixupRepo(t, 3)
		treeBefore, _ := execOutput(t, dir, "rev-parse", "HEAD^{tree}")

		stubFixupSelection(t, fixupModeCommits, hashes[1], []string{hashes[2]})

		if err := Fixup(); err != nil {
			t.Fatalf("Fixup() error = %v", err)
		}
		assertCommitCount(t, dir, 2)
		if tree, _ := execOutput(t, dir, "rev-parse", "HEAD^{tree}"); tree != treeBefore {
			t.Errorf("HEAD tree = %s, want %s", tree, treeBefore)
		}
		subject, _ := execOutput(t, dir, "log", "-1", "--format=%s")
		if subject != "commit f1.txt" {
			t.Errorf("HEAD 应为保留信息的相邻目标提交, got %q", subject)
		}
	})

	t.Run("源比目标旧需重排", func(t *testing.T) {
		dir := setupTwoBranchRepo(t) // base: f.txt = "a\n"
		writeFile(t, dir, "f.txt", "a\nb\n")
		testutil.RunGitCommand(t, dir, "commit", "-q", "-am", "add b")
		source := headShortHash(t, dir)
		writeFile(t, dir, "g.txt", "g\n")
		testutil.RunGitCommand(t, dir, "add", "g.txt")
		testutil.RunGitCommand(t, dir, "commit", "-q", "-m", "add g")
		target := headShortHash(t, dir)

		stubFixupSelection(t, fixupModeCommits, target, []string{source})

		if err := Fixup(); err != nil {
			t.Fatalf("Fixup() error = %v", err)
		}
		// 折叠后:base 与目标提交(含 b 与 g)两个提交,源提交被丢弃
		assertCommitCount(t, dir, 2)
		subject, _ := execOutput(t, dir, "log", "-1", "--format=%s")
		if subject != "add g" {
			t.Errorf("目标提交信息应保留, got %q", subject)
		}
		if content := gitShowFile(t, dir, "HEAD", "f.txt"); content != "a\nb\n" {
			t.Errorf("折叠后 f.txt = %q, want a\\nb", content)
		}
	})

	t.Run("未提交改动折叠进旧提交", func(t *testing.T) {
		dir := setupTwoBranchRepo(t) // base 提交
		writeFile(t, dir, "g.txt", "g\n")
		testutil.RunGitCommand(t, dir, "add", "g.txt")
		testutil.RunGitCommand(t, dir, "commit", "-q", "-m", "add g")
		target := shortHashRev(t, dir, "HEAD~1")

		// 选中 f.txt,其余改动(g.txt 修改 + 未跟踪文件)应被临时 stash 后恢复
		writeFile(t, dir, "f.txt", "folded\n")
		writeFile(t, dir, "g.txt", "untouched\n")
		writeFile(t, dir, "untracked.txt", "keep\n")

		stubFixupSelection(t, fixupModeChanges, target, []string{"f.txt"})
		restoreConfirm := stubFunc(t, &fixupConfirm, func(string) bool { return true })
		defer restoreConfirm()

		if err := Fixup(); err != nil {
			t.Fatalf("Fixup() error = %v", err)
		}

		assertCommitCount(t, dir, 2)
		if content := gitShowFile(t, dir, "HEAD~1", "f.txt"); content != "folded\n" {
			t.Errorf("目标提交应包含折叠内容, got %q", content)
		}
		if count := stashCount(t, dir); count != 0 {
			t.Errorf("stash 应已恢复, got %d 条", count)
		}
		if content := readFileContent(t, dir, "g.txt"); content != "untouched\n" {
			t.Errorf("未勾选改动应回到工作区, got %q", content)
		}
		if content := readFileContent(t, dir, "untracked.txt"); content != "keep\n" {
			t.Errorf("未跟踪文件应保留, got %q", content)
		}
	})

	t.Run("子目录内折叠未提交改动", func(t *testing.T) {
		dir := setupTwoBranchRepo(t)
		writeFile(t, dir, "g.txt", "g\n")
		testutil.RunGitCommand(t, dir, "add", "g.txt")
		testutil.RunGitCommand(t, dir, "commit", "-q", "-m", "add g")
		target := shortHashRev(t, dir, "HEAD~1")

		writeFile(t, dir, "f.txt", "folded\n")
		stubFixupSelection(t, fixupModeChanges, target, []string{"f.txt"})

		subDir := filepath.Join(dir, "docs", "analysis")
		if err := os.MkdirAll(subDir, 0o755); err != nil {
			t.Fatalf("mkdir failed: %v", err)
		}
		if err := os.Chdir(subDir); err != nil {
			t.Fatalf("chdir failed: %v", err)
		}
		t.Cleanup(func() { os.Chdir(dir) })

		if err := Fixup(); err != nil {
			t.Fatalf("Fixup() error = %v", err)
		}
		assertCommitCount(t, dir, 2)
		if content := gitShowFile(t, dir, "HEAD~1", "f.txt"); content != "folded\n" {
			t.Errorf("目标提交应包含折叠内容, got %q", content)
		}
	})

	t.Run("冲突退出保留stash", func(t *testing.T) {
		dir := setupTwoBranchRepo(t) // base: f.txt = "a\n"
		writeFile(t, dir, "f.txt", "a\nb\n")
		testutil.RunGitCommand(t, dir, "commit", "-q", "-am", "add b")
		target := shortHashRev(t, dir, "HEAD~1")

		writeFile(t, dir, "f.txt", "a\nB\n") // 折叠进 base 时上下文缺失 → 冲突
		writeFile(t, dir, "extra.txt", "stash me\n")

		stubFixupSelection(t, fixupModeChanges, target, []string{"f.txt"})
		restoreConfirm := stubFunc(t, &fixupConfirm, func(string) bool { return true })
		defer restoreConfirm()
		defer withConflictMenu(t, func([]config.Option) (string, error) {
			return "quit", nil
		})()

		if err := Fixup(); err == nil {
			t.Error("冲突退出应返回错误(变基保持挂起)")
		}
		if !isRebaseInProgress() {
			t.Error("变基应保持挂起状态")
		}
		if count := stashCount(t, dir); count != 1 {
			t.Errorf("冲突未收尾时 stash 必须保留, got %d 条", count)
		}
	})

	t.Run("暂存删除折叠进旧提交", func(t *testing.T) {
		// 已暂存的删除:改动全在索引里,git add 旧路径会 pathspec 失败,
		// 必须直接由索引带入临时提交
		dir, hashes := setupFixupRepo(t, 3)
		testutil.RunGitCommand(t, dir, "rm", "-q", "f0.txt")

		// 折叠进中间提交:目标不会因此变空,删除随索引带入临时提交
		stubFixupSelection(t, fixupModeChanges, hashes[1], []string{"f0.txt"})

		var confirmTexts []string
		restoreConfirm := stubFunc(t, &fixupConfirm, func(title string) bool {
			confirmTexts = append(confirmTexts, title)
			return true
		})
		defer restoreConfirm()

		if err := Fixup(); err != nil {
			t.Fatalf("Fixup() error = %v", err)
		}
		// 安全确认必须按用户勾选数量报数,不能出现「0 个文件改动」
		found := false
		for _, text := range confirmTexts {
			if strings.Contains(text, "0 file change") {
				t.Errorf("确认文案误报 0 个文件改动: %q", text)
			}
			if strings.Contains(text, "1 file change") {
				found = true
			}
		}
		if !found {
			t.Errorf("确认文案应按勾选数量报数, got %v", confirmTexts)
		}
		assertCommitCount(t, dir, 3)
		if _, err := execOutput(t, dir, "cat-file", "-e", "HEAD:f0.txt"); err == nil {
			t.Error("暂存的删除应已折叠进历史")
		}
		if count := stashCount(t, dir); count != 0 {
			t.Errorf("stash 应为空, got %d 条", count)
		}
	})

	t.Run("冲突中止后回滚临时提交", func(t *testing.T) {
		dir := setupTwoBranchRepo(t) // base: f.txt 内容为 a 一行
		writeFile(t, dir, "f.txt", "a\nb\n")
		testutil.RunGitCommand(t, dir, "commit", "-q", "-am", "add b")
		target := shortHashRev(t, dir, "HEAD~1")
		headBefore, _ := execOutput(t, dir, "rev-parse", "HEAD")

		writeFile(t, dir, "f.txt", "a\nB\n") // 折叠进 base 时上下文缺失 → 冲突
		writeFile(t, dir, "extra.txt", "stash me\n")

		stubFixupSelection(t, fixupModeChanges, target, []string{"f.txt"})
		defer withConflictMenu(t, func([]config.Option) (string, error) {
			return "abort", nil
		})()

		if err := Fixup(); err != nil {
			t.Fatalf("主动中止不应报错, got %v", err)
		}
		if isRebaseInProgress() {
			t.Error("中止后不应残留变基状态")
		}
		if head, _ := execOutput(t, dir, "rev-parse", "HEAD"); head != headBefore {
			t.Errorf("中止应回滚临时提交, HEAD = %s, want %s", head, headBefore)
		}
		if count := stashCount(t, dir); count != 0 {
			t.Errorf("中止后 stash 应已恢复, got %d 条", count)
		}
		if content := readFileContent(t, dir, "f.txt"); content != "a\nB\n" {
			t.Errorf("中止后改动应回到工作区, got %q", content)
		}
		if content := readFileContent(t, dir, "extra.txt"); content != "stash me\n" {
			t.Errorf("未勾选改动应回到工作区, got %q", content)
		}
		// 原本未暂存的改动中止后仍是未暂存(不能变成已暂存)
		unstaged, _ := execOutput(t, dir, "diff", "--name-only")
		if !containsLine(unstaged, "f.txt") {
			t.Errorf("中止后改动应回到未暂存状态:\n%s", unstaged)
		}
		stagedAfterAbort, _ := execOutput(t, dir, "diff", "--cached", "--name-only")
		if containsLine(stagedAfterAbort, "f.txt") {
			t.Errorf("中止后不应留下已暂存的改动:\n%s", stagedAfterAbort)
		}
	})

	t.Run("拒绝合并提交", func(t *testing.T) {
		dir := setupTwoBranchRepo(t)
		target := headShortHash(t, dir)
		testutil.RunGitCommand(t, dir, "checkout", "-b", "feature")
		writeFile(t, dir, "feature.txt", "feature\n")
		testutil.RunGitCommand(t, dir, "add", ".")
		testutil.RunGitCommand(t, dir, "commit", "-m", "feature commit")
		testutil.RunGitCommand(t, dir, "checkout", "main")
		writeFile(t, dir, "main.txt", "main\n")
		testutil.RunGitCommand(t, dir, "add", ".")
		testutil.RunGitCommand(t, dir, "commit", "-m", "main commit")
		testutil.RunGitCommand(t, dir, "merge", "--no-ff", "-m", "merge feature", "feature")
		mergeHash := headShortHash(t, dir)
		headBefore, _ := execOutput(t, dir, "rev-parse", "HEAD")

		stubFixupSelection(t, fixupModeCommits, target, []string{mergeHash})

		if err := Fixup(); err != nil {
			t.Fatalf("Fixup() error = %v", err)
		}
		if isRebaseInProgress() {
			t.Error("被拒绝时不应启动变基")
		}
		if head, _ := execOutput(t, dir, "rev-parse", "HEAD"); head != headBefore {
			t.Error("被拒绝时 HEAD 不应变化")
		}
	})
}

// setupFixupRepo 构造 count 条提交的线性仓库,每条只新增一个独立文件
func setupFixupRepo(t *testing.T, count int) (string, []string) {
	t.Helper()
	dir, restore := chdirTempRepo(t)
	t.Cleanup(restore)

	hashes := make([]string, 0, count)
	for i := range count {
		name := fmt.Sprintf("f%d.txt", i)
		writeFile(t, dir, name, fmt.Sprintf("content %d\n", i))
		testutil.RunGitCommand(t, dir, "add", name)
		testutil.RunGitCommand(t, dir, "commit", "-q", "-m", fmt.Sprintf("commit %s", name))
		hashes = append(hashes, headShortHash(t, dir))
	}
	return dir, hashes
}

// stubFixupSelection 注入模式/目标/来源(或文件)选择
func stubFixupSelection(t *testing.T, mode, target string, selected []string) {
	t.Helper()
	restoreMode := stubMenu(t, &fixupModeMenu, mode)
	t.Cleanup(restoreMode)
	restoreTarget := stubMenu(t, &fixupTargetSelect, target)
	t.Cleanup(restoreTarget)
	restoreConfirm := stubFunc(t, &fixupConfirm, func(string) bool { return true })
	t.Cleanup(restoreConfirm)

	if mode == fixupModeCommits {
		restoreSources := stubFunc(t, &fixupSourcesSelect, func([]config.Option) ([]string, error) {
			return selected, nil
		})
		t.Cleanup(restoreSources)
		return
	}
	restoreFiles := stubFunc(t, &fixupFilesSelect, func([]config.Option) ([]string, error) {
		return selected, nil
	})
	t.Cleanup(restoreFiles)
}

// shortHashRev 指定修订的短哈希(与 GetCommitsOptions 的 %h 同口径)
func shortHashRev(t *testing.T, dir, rev string) string {
	t.Helper()
	out, err := execOutput(t, dir, "rev-parse", "--short", rev)
	if err != nil {
		t.Fatalf("rev-parse --short %s: %v", rev, err)
	}
	return out
}

// assertCommitCount 断言当前分支提交数量
func assertCommitCount(t *testing.T, dir string, want int) {
	t.Helper()
	out, err := execOutput(t, dir, "rev-list", "--count", "HEAD")
	if err != nil {
		t.Fatalf("rev-list --count: %v", err)
	}
	if out != fmt.Sprintf("%d", want) {
		t.Errorf("提交数 = %s, want %d", out, want)
	}
}

// gitShowFile 读取指定提交里的文件内容
func gitShowFile(t *testing.T, dir, rev, name string) string {
	t.Helper()
	out, err := execOutput(t, dir, "show", rev+":"+name)
	if err != nil {
		t.Fatalf("git show %s:%s: %v", rev, name, err)
	}
	return out + "\n"
}

func containsLine(output, want string) bool {
	for line := range strings.SplitSeq(output, "\n") {
		if strings.TrimSpace(line) == want {
			return true
		}
	}
	return false
}
