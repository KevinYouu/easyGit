package gitcmd

import (
	"strings"
	"testing"

	"github.com/KevinYouu/easyGit/internal/config"
	"github.com/KevinYouu/easyGit/internal/testutil"
)

// ─── 纯函数 ──────────────────────────────────────────────────────────────────

// TestNeedsReorder 源已紧邻目标之后时不重排,其余情况都要重排
func TestNeedsReorder(t *testing.T) {
	tests := []struct {
		name    string
		target  int
		sources []int
		want    bool
	}{
		{name: "紧邻一个", target: 2, sources: []int{1}, want: false},
		{name: "紧邻两个", target: 3, sources: []int{2, 1}, want: false},
		{name: "跨提交", target: 2, sources: []int{0}, want: true},
		{name: "源比目标旧", target: 0, sources: []int{2}, want: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := needsReorder(tt.target, tt.sources); got != tt.want {
				t.Errorf("needsReorder(%d, %v) = %v, want %v", tt.target, tt.sources, got, tt.want)
			}
		})
	}
}

// TestSelectedFilePaths 只返回工作区可解析的路径:已在暂存区的记录
// (暂存的重命名/删除、仅索引修改)不再 git add,重复路径只保留一次
func TestSelectedFilePaths(t *testing.T) {
	statuses := []FileStatus{
		{Status: "R", Path: "new name.txt", IndexOnly: true},
		{Status: "D", Path: "deleted.txt", IndexOnly: true},
		{Status: "M", Path: "plain.txt"},
		{Status: "??", Path: "untracked.txt"},
	}
	got := selectedFilePaths(statuses, []string{"new name.txt", "deleted.txt", "plain.txt", "plain.txt"})
	want := []string{"plain.txt"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("selectedFilePaths() = %v, want %v", got, want)
	}

	got = selectedFilePaths(statuses, []string{"not-listed.txt"})
	if len(got) != 1 || got[0] != "not-listed.txt" {
		t.Errorf("未登记路径应原样传递, got %v", got)
	}
}

// ─── 交互流程 ────────────────────────────────────────────────────────────────

// TestFixupTargetIsHeadUsesAmend 目标为 HEAD 时等价于 amend:不启动变基、不 stash
func TestFixupTargetIsHeadUsesAmend(t *testing.T) {
	dir := setupTwoBranchRepo(t)
	writeFile(t, dir, "extra.txt", "appended\n")
	writeFile(t, dir, "kept.txt", "not selected\n")

	restoreMode := stubMenu(t, &fixupModeMenu, fixupModeChanges)
	defer restoreMode()
	restoreTarget := stubMenu(t, &fixupTargetSelect, headShortHash(t, dir))
	defer restoreTarget()
	restoreFiles := stubFunc(t, &fixupFilesSelect, func([]config.Option) ([]string, error) {
		return []string{"extra.txt"}, nil
	})
	defer restoreFiles()
	restoreConfirm := stubFunc(t, &fixupConfirm, func(string) bool { return true })
	defer restoreConfirm()

	if err := Fixup(); err != nil {
		t.Fatalf("Fixup() error = %v", err)
	}

	// 提交数量不变(amend 语义),勾选文件进入上次提交,未勾选改动仍留在工作区
	out, _ := execOutput(t, dir, "rev-list", "--count", "HEAD")
	if strings.TrimSpace(out) != "1" {
		t.Errorf("提交数 = %s, want 1", out)
	}
	show, _ := execOutput(t, dir, "show", "--name-only", "--pretty=format:", "HEAD")
	if !strings.Contains(show, "extra.txt") || strings.Contains(show, "kept.txt") {
		t.Errorf("只有勾选文件应并入上次提交:\n%s", show)
	}
	if out, err := execOutput(t, dir, "status", "--porcelain", "kept.txt"); err != nil || !strings.Contains(out, "kept.txt") {
		t.Errorf("未勾选改动应仍在工作区: out=%q err=%v", out, err)
	}
}

// TestFixupCancelledByModeMenu 模式菜单 Esc 直接退出,不做任何改动
func TestFixupCancelledByModeMenu(t *testing.T) {
	dir := setupTwoBranchRepo(t)
	oldHash := headHash(t, dir)

	restoreMode := stubMenuErr(t, &fixupModeMenu, "")
	defer restoreMode()

	if err := Fixup(); err != nil {
		t.Fatalf("Esc 取消不应报错, got %v", err)
	}
	if headHash(t, dir) != oldHash {
		t.Error("取消后 HEAD 不应变化")
	}
}

// TestFixupDirtyWorktreeRejected 模式 A 要求工作区无已跟踪改动
func TestFixupDirtyWorktreeRejected(t *testing.T) {
	dir := setupTwoBranchRepo(t)
	target := headShortHash(t, dir)
	testutil.RunGitCommand(t, dir, "checkout", "-b", "feat")
	writeFile(t, dir, "feat.txt", "feat\n")
	testutil.RunGitCommand(t, dir, "add", ".")
	testutil.RunGitCommand(t, dir, "commit", "-m", "feat commit")
	source := headShortHash(t, dir)
	testutil.RunGitCommand(t, dir, "checkout", "main")
	oldHash := headHash(t, dir)

	writeFile(t, dir, "f.txt", "dirty\n")

	restoreMode := stubMenu(t, &fixupModeMenu, fixupModeCommits)
	defer restoreMode()
	restoreTarget := stubMenu(t, &fixupTargetSelect, target)
	defer restoreTarget()
	restoreSources := stubFunc(t, &fixupSourcesSelect, func([]config.Option) ([]string, error) {
		return []string{source}, nil
	})
	defer restoreSources()

	if err := Fixup(); err != nil {
		t.Fatalf("Fixup() error = %v", err)
	}
	if headHash(t, dir) != oldHash {
		t.Error("脏工作区应被拒绝,HEAD 不应变化")
	}
}

// TestFixupSourcesEmptyAborts 未选择源提交时直接退出
func TestFixupSourcesEmptyAborts(t *testing.T) {
	dir := setupTwoBranchRepo(t)
	testutil.RunGitCommand(t, dir, "commit", "--allow-empty", "-m", "second")

	restoreMode := stubMenu(t, &fixupModeMenu, fixupModeCommits)
	defer restoreMode()
	restoreTarget := stubMenu(t, &fixupTargetSelect, headShortHash(t, dir))
	defer restoreTarget()
	restoreSources := stubFunc(t, &fixupSourcesSelect, func([]config.Option) ([]string, error) {
		return nil, nil
	})
	defer restoreSources()

	if err := Fixup(); err != nil {
		t.Fatalf("Fixup() error = %v", err)
	}
}

// headShortHash 当前 HEAD 短哈希(与 GetCommitsOptions 的 %h 同口径)
func headShortHash(t *testing.T, dir string) string {
	t.Helper()
	out, err := execOutput(t, dir, "rev-parse", "--short", "HEAD")
	if err != nil {
		t.Fatalf("rev-parse HEAD: %v", err)
	}
	return out
}

// TestFixupRejectsMergeTargetInChanges 模式 B 也必须在创建临时提交之前拒绝合并提交目标:
// 合并提交不在默认变基计划里,否则会留下一个无法折叠的 fixup! 提交
func TestFixupRejectsMergeTargetInChanges(t *testing.T) {
	dir := setupTwoBranchRepo(t)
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
	writeFile(t, dir, "after.txt", "after\n")
	testutil.RunGitCommand(t, dir, "add", ".")
	testutil.RunGitCommand(t, dir, "commit", "-m", "after merge")

	headBefore := headHash(t, dir)
	writeFile(t, dir, "f.txt", "changed\n")

	stubFixupSelection(t, fixupModeChanges, mergeHash, []string{"f.txt"})

	if err := Fixup(); err != nil {
		t.Fatalf("Fixup() error = %v", err)
	}
	if headHash(t, dir) != headBefore {
		t.Error("被拒绝时不应创建临时提交")
	}
	if count := stashCount(t, dir); count != 0 {
		t.Errorf("被拒绝时不应 stash, got %d 条", count)
	}
	if content := readFileContent(t, dir, "f.txt"); content != "changed\n" {
		t.Errorf("工作区改动应保持不变, got %q", content)
	}
}

// TestFixupPushedWarningDeclined 已推送时必须在改写历史之前警告;
// 用户拒绝后不得产生临时提交、stash 或历史改动
func TestFixupPushedWarningDeclined(t *testing.T) {
	dir := setupTwoBranchRepo(t)
	createBareRemote(t, dir)
	testutil.RunGitCommand(t, dir, "push", "-q", "-u", "origin", "main")

	headBefore := headHash(t, dir)
	writeFile(t, dir, "f.txt", "changed\n")

	stubFixupSelection(t, fixupModeChanges, headShortHash(t, dir), []string{"f.txt"})
	restoreConfirm := stubFunc(t, &fixupConfirm, func(string) bool { return false })
	defer restoreConfirm()

	if err := Fixup(); err != nil {
		t.Fatalf("Fixup() error = %v", err)
	}
	if headHash(t, dir) != headBefore {
		t.Error("拒绝后 HEAD 不应变化")
	}
	if count := stashCount(t, dir); count != 0 {
		t.Errorf("拒绝后不应 stash, got %d 条", count)
	}
	if content := readFileContent(t, dir, "f.txt"); content != "changed\n" {
		t.Errorf("拒绝后工作区改动应保持原样, got %q", content)
	}
}

// TestFixupStagedRenameFoldedIntoHead 暂存的重命名折叠进 HEAD(amend 路径):
// 旧路径已不存在,不能再 git add,改动必须由索引带入
func TestFixupStagedRenameFoldedIntoHead(t *testing.T) {
	dir, hashes := setupFixupRepo(t, 2)
	testutil.RunGitCommand(t, dir, "mv", "f1.txt", "renamed.txt")

	stubFixupSelection(t, fixupModeChanges, hashes[1], []string{"renamed.txt"})

	if err := Fixup(); err != nil {
		t.Fatalf("Fixup() error = %v", err)
	}
	assertCommitCount(t, dir, 2)
	files, _ := execOutput(t, dir, "ls-tree", "--name-only", "HEAD")
	if !containsLine(files, "renamed.txt") {
		t.Errorf("重命名应并入上次提交:\n%s", files)
	}
	if containsLine(files, "f1.txt") {
		t.Errorf("旧路径应已消失:\n%s", files)
	}
}
