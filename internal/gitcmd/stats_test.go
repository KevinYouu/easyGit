package gitcmd

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/KevinYouu/easyGit/internal/testutil"
)

// TestHasPendingChanges 待提交改动的判定必须与 git add -A 的实际结果一致:
// 未跟踪文件不受 status.showUntrackedFiles=no 影响,
// 子模块仅内容脏时不算改动(否则 add -A 无内容可提交,commit 必然失败)
func TestHasPendingChanges(t *testing.T) {
	dir, restore := chdirTempRepo(t)
	defer restore()

	expect := func(want bool, reason string) {
		t.Helper()
		got, err := hasPendingChanges()
		if err != nil {
			t.Fatalf("hasPendingChanges() error = %v", err)
		}
		if got != want {
			t.Errorf("%s: hasPendingChanges() = %v, want %v", reason, got, want)
		}
	}

	writeFile(t, dir, "f.txt", "base\n")
	testutil.RunGitCommand(t, dir, "add", ".")
	testutil.RunGitCommand(t, dir, "commit", "-q", "-m", "base")
	expect(false, "干净工作区")

	writeFile(t, dir, "f.txt", "changed\n")
	expect(true, "修改已跟踪文件")
	testutil.RunGitCommand(t, dir, "commit", "-q", "-am", "changed")

	testutil.RunGitCommand(t, dir, "config", "status.showUntrackedFiles", "no")
	writeFile(t, dir, "untracked.txt", "new\n")
	expect(true, "未跟踪文件(配置隐藏)")
	os.Remove(filepath.Join(dir, "untracked.txt"))
	testutil.RunGitCommand(t, dir, "config", "--unset", "status.showUntrackedFiles")

	subSource := t.TempDir()
	testutil.RunGitCommand(t, subSource, "init", "-q")
	testutil.RunGitCommand(t, subSource, "config", "user.name", "Test User")
	testutil.RunGitCommand(t, subSource, "config", "user.email", "test@example.com")
	writeFile(t, subSource, "sub.txt", "sub\n")
	testutil.RunGitCommand(t, subSource, "add", ".")
	testutil.RunGitCommand(t, subSource, "commit", "-q", "-m", "sub")
	testutil.RunGitCommand(t, dir, "-c", "protocol.file.allow=always", "submodule", "add", "-q", subSource, "sm")
	testutil.RunGitCommand(t, dir, "commit", "-q", "-m", "add submodule")

	writeFile(t, filepath.Join(dir, "sm"), "sub.txt", "dirty\n")
	expect(false, "子模块仅内容脏")

	testutil.RunGitCommand(t, filepath.Join(dir, "sm"), "commit", "-q", "-am", "next")
	expect(true, "子模块指针移动")
}

// TestParsePorcelainZ -z 输出解析:含空格/中文路径不被截断,R/C 记录的来源路径
// 被正确消费(目标路径在前),索引与工作区一致的记录标记为 IndexOnly
func TestParsePorcelainZ(t *testing.T) {
	output := " M file with space.txt\x00" +
		"?? new dir/未跟踪.txt\x00" +
		"R  new name.txt\x00old name.txt\x00" +
		"D  deleted.txt\x00" +
		"M  staged only.txt\x00" +
		"MM both.txt\x00"

	files := parsePorcelainZ(output)
	if len(files) != 6 {
		t.Fatalf("files = %+v, want 6 records", files)
	}
	if files[0].Status != "M" || files[0].Path != "file with space.txt" || files[0].IndexOnly {
		t.Errorf("files[0] = %+v", files[0])
	}
	if files[1].Status != "??" || files[1].Path != "new dir/未跟踪.txt" || files[1].IndexOnly {
		t.Errorf("files[1] = %+v", files[1])
	}
	if files[2].Status != "R" || files[2].Path != "new name.txt" || !files[2].IndexOnly {
		t.Errorf("files[2] = %+v", files[2])
	}
	if files[3].Status != "D" || files[3].Path != "deleted.txt" || !files[3].IndexOnly {
		t.Errorf("files[3] = %+v", files[3])
	}
	if files[4].Path != "staged only.txt" || !files[4].IndexOnly {
		t.Errorf("files[4] = %+v", files[4])
	}
	if files[5].Status != "MM" || files[5].IndexOnly {
		t.Errorf("files[5] = %+v", files[5])
	}
}

// TestGetFileStatusesKeepsSpacedPath 含空格路径与重命名记录必须完整保留,
// 否则 git add 会因路径被截断而失败
func TestGetFileStatusesKeepsSpacedPath(t *testing.T) {
	dir, restore := chdirTempRepo(t)
	defer restore()

	writeFile(t, dir, "file with space.txt", "content\n")
	testutil.RunGitCommand(t, dir, "add", ".")
	testutil.RunGitCommand(t, dir, "commit", "-q", "-m", "base")

	files, err := getFileStatuses()
	if err != nil || len(files) != 0 {
		t.Fatalf("clean worktree = %+v, err = %v", files, err)
	}

	writeFile(t, dir, "file with space.txt", "changed\n")
	files, err = getFileStatuses()
	if err != nil {
		t.Fatalf("getFileStatuses() error = %v", err)
	}
	if len(files) != 1 || files[0].Path != "file with space.txt" {
		t.Fatalf("files = %+v, want [file with space.txt]", files)
	}

	testutil.RunGitCommand(t, dir, "mv", "file with space.txt", "renamed file.txt")
	files, err = getFileStatuses()
	if err != nil {
		t.Fatalf("getFileStatuses() error = %v", err)
	}
	// 重命名已在索引、工作区另有改动:目标路径完整保留,仍需 git add 内容
	if len(files) != 1 || files[0].Path != "renamed file.txt" || files[0].IndexOnly {
		t.Errorf("重命名记录 = %+v, want path=renamed file.txt 且 IndexOnly=false", files)
	}

	// 纯索引重命名(工作区与索引一致):不能再 git add 旧路径
	testutil.RunGitCommand(t, dir, "add", "--", "renamed file.txt")
	testutil.RunGitCommand(t, dir, "commit", "-q", "-m", "rename")
	testutil.RunGitCommand(t, dir, "mv", "renamed file.txt", "pure rename.txt")
	files, err = getFileStatuses()
	if err != nil {
		t.Fatalf("getFileStatuses() error = %v", err)
	}
	if len(files) != 1 || files[0].Path != "pure rename.txt" || !files[0].IndexOnly {
		t.Errorf("纯索引重命名 = %+v, want path=pure rename.txt 且 IndexOnly", files)
	}
}
