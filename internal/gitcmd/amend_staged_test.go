package gitcmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/KevinYouu/easyGit/internal/config"
	"github.com/KevinYouu/easyGit/internal/testutil"
)

// TestSplitUpstreamRef 上游引用拆分:最长前缀匹配兼容含斜杠 remote 名
func TestSplitUpstreamRef(t *testing.T) {
	tempDir := setupTwoBranchRepo(t)

	// 注册含斜杠的 remote 与常规 remote
	createBareRemote(t, tempDir) // origin
	testutilRunGit(t, tempDir, "remote", "add", "my/origin", tempDir)

	tests := []struct {
		upstream   string
		wantRemote string
		wantBranch string
	}{
		{"origin/main", "origin", "main"},
		{"my/origin/main", "my/origin", "main"}, // 含斜杠 remote 优先于按首个斜杠拆分
		{"my/origin/feat/a-b", "my/origin", "feat/a-b"},
	}
	for _, tt := range tests {
		remote, branch := splitUpstreamRef(tt.upstream)
		if remote != tt.wantRemote || branch != tt.wantBranch {
			t.Errorf("splitUpstreamRef(%q) = (%q, %q), want (%q, %q)",
				tt.upstream, remote, branch, tt.wantRemote, tt.wantBranch)
		}
	}

	// 无匹配 remote 时回退按首个斜杠拆分(不报错即可)
	remote, branch := splitUpstreamRef("unknown-remote/main")
	if remote != "unknown-remote" || branch != "main" {
		t.Errorf("fallback split = (%q, %q), want (unknown-remote, main)", remote, branch)
	}
}

// TestListStagedFiles 暂存区列表:暂存后可见,还原后清空
func TestListStagedFiles(t *testing.T) {
	tempDir := setupTwoBranchRepo(t)

	files, err := listStagedFiles()
	if err != nil || len(files) != 0 {
		t.Fatalf("clean staged = %v, err = %v, want empty", files, err)
	}

	writeFile(t, tempDir, "f.txt", "staged content\n")
	testutil.RunGitCommand(t, tempDir, "add", "f.txt")

	files, err = listStagedFiles()
	if err != nil {
		t.Fatalf("listStagedFiles() error = %v", err)
	}
	if len(files) != 1 || files[0] != "f.txt" {
		t.Errorf("staged = %v, want [f.txt]", files)
	}
}

// ─── 交互流程:暂存额外内容防护 ──────────────────────────────────────────────

// TestAmendFlowFilesFromSubdir 在子目录内运行:状态列表给的是仓库根相对路径,
// 直接用当前目录解析会把整批 pathspec 判成不存在(am 报 adding selected files 失败)
func TestAmendFlowFilesFromSubdir(t *testing.T) {
	repoDir := setupTwoBranchRepo(t)
	subDir := filepath.Join(repoDir, "docs", "analysis")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatalf("mkdir failed: %v", err)
	}
	writeFile(t, repoDir, "docs/analysis/note.md", "note\n")

	restoreMenu := stubMenu(t, &amendActionMenu, "files")
	defer restoreMenu()

	oldSelect := amendFilesSelect
	amendFilesSelect = func(options []config.Option) ([]string, error) {
		return []string{"docs/analysis/note.md"}, nil
	}
	defer func() { amendFilesSelect = oldSelect }()

	oldConfirm := amendConfirm
	amendConfirm = func(string) bool { return true }
	defer func() { amendConfirm = oldConfirm }()

	if err := os.Chdir(subDir); err != nil {
		t.Fatalf("chdir failed: %v", err)
	}
	defer os.Chdir(repoDir)

	if err := Amend(); err != nil {
		t.Fatalf("Amend() error = %v", err)
	}

	out, _ := execOutput(t, repoDir, "show", "--name-only", "--pretty=format:", "HEAD")
	if !strings.Contains(out, "docs/analysis/note.md") {
		t.Errorf("HEAD 提交应含 docs/analysis/note.md:\n%s", out)
	}
}

// TestAmendFlowStagedExtrasAccepted 追加模式下,未勾选的既有暂存文件触发警告,
// 确认后随 amend 一并并入上次提交。
func TestAmendFlowStagedExtrasAccepted(t *testing.T) {
	tempDir := setupTwoBranchRepo(t)

	writeFile(t, tempDir, "chosen.txt", "chosen\n")
	osWriteFileHelper(t, tempDir, "sneaky.txt", "sneaky\n")
	testutilRunGit(t, tempDir, "add", "chosen.txt", "sneaky.txt")

	restoreMenu := stubMenu(t, &amendActionMenu, "files")
	defer restoreMenu()

	oldSelect := amendFilesSelect
	amendFilesSelect = func(options []config.Option) ([]string, error) {
		return []string{"chosen.txt"}, nil // 只勾选一个
	}
	defer func() { amendFilesSelect = oldSelect }()

	var confirmTitles []string
	oldConfirm := amendConfirm
	amendConfirm = func(title string) bool {
		confirmTitles = append(confirmTitles, title)
		return true
	}
	defer func() { amendConfirm = oldConfirm }()

	if isHeadPushed() {
		t.Fatal("此用例要求 HEAD 未推送")
	}
	if err := Amend(); err != nil {
		t.Fatalf("Amend() error = %v", err)
	}

	// 应弹出一次额外暂存内容警告且列出 sneaky.txt
	found := false
	for _, title := range confirmTitles {
		if strings.Contains(title, "sneaky.txt") {
			found = true
		}
	}
	if !found {
		t.Errorf("确认框应列出未勾选的暂存文件 sneaky.txt, got %v", confirmTitles)
	}

	out, _ := execOutput(t, tempDir, "show", "--name-only", "--pretty=format:", "HEAD")
	if !strings.Contains(out, "chosen.txt") || !strings.Contains(out, "sneaky.txt") {
		t.Errorf("确认后两个文件都应并入上次提交:\n%s", out)
	}
}

// TestAmendFlowStagedExtrasCancelled 警告取消时不做任何修改
func TestAmendFlowStagedExtrasCancelled(t *testing.T) {
	tempDir := setupTwoBranchRepo(t)
	oldHash := headHash(t, tempDir)

	writeFile(t, tempDir, "chosen.txt", "chosen\n")
	osWriteFileHelper(t, tempDir, "sneaky.txt", "sneaky\n")
	testutil.RunGitCommand(t, tempDir, "add", "chosen.txt", "sneaky.txt")

	restoreMenu := stubMenu(t, &amendActionMenu, "files")
	defer restoreMenu()

	oldSelect := amendFilesSelect
	amendFilesSelect = func(options []config.Option) ([]string, error) {
		return []string{"chosen.txt"}, nil
	}
	defer func() { amendFilesSelect = oldSelect }()

	calls := 0
	oldConfirm := amendConfirm
	amendConfirm = func(string) bool {
		calls++
		return false // 第二次确认(额外暂存警告)拒绝
	}
	defer func() { amendConfirm = oldConfirm }()

	if err := Amend(); err != nil {
		t.Fatalf("Amend() error = %v", err)
	}
	if headHash(t, tempDir) != oldHash {
		t.Error("取消后 HEAD 不应变化")
	}
	if calls < 1 {
		t.Error("应弹出额外暂存内容确认")
	}
}

func osWriteFileHelper(t *testing.T, dir, name, content string) {
	t.Helper()
	writeFile(t, dir, name, content)
}

// TestAmendFlowStagedDeletion 勾选已暂存的删除:旧路径已不存在,
// 不能再 git add(否则整批 pathspec 失败),改动由索引直接并入上次提交
func TestAmendFlowStagedDeletion(t *testing.T) {
	tempDir := setupTwoBranchRepo(t)
	writeFile(t, tempDir, "gone.txt", "to be removed\n")
	testutilRunGit(t, tempDir, "add", "gone.txt")
	testutilRunGit(t, tempDir, "commit", "-m", "add gone")
	// 再提交一次,避免把删除并入「创建该文件」的提交(那样提交会变空)
	writeFile(t, tempDir, "f.txt", "later\n")
	testutilRunGit(t, tempDir, "commit", "-qam", "later")
	testutilRunGit(t, tempDir, "rm", "-q", "gone.txt")

	restoreMenu := stubMenu(t, &amendActionMenu, "files")
	defer restoreMenu()

	oldSelect := amendFilesSelect
	amendFilesSelect = func(options []config.Option) ([]string, error) {
		return []string{"gone.txt"}, nil
	}
	defer func() { amendFilesSelect = oldSelect }()

	oldConfirm := amendConfirm
	amendConfirm = func(string) bool { return true }
	defer func() { amendConfirm = oldConfirm }()

	if err := Amend(); err != nil {
		t.Fatalf("Amend() error = %v", err)
	}

	out, _ := execOutput(t, tempDir, "ls-tree", "--name-only", "HEAD")
	if strings.Contains(out, "gone.txt") {
		t.Errorf("暂存的删除应并入上次提交:\n%s", out)
	}
}
