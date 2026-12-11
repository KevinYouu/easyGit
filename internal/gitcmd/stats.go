package gitcmd

import (
	"fmt"
	"os/exec"
	"strings"

	"github.com/KevinYouu/easyGit/internal/i18n"
)

type FileStatus struct {
	Status string
	Path   string
	// IndexOnly 索引与工作区一致:改动已在暂存区,既不需要也无法再 git add
	// (暂存的重命名/删除在新建提交时由索引直接带入)。
	IndexOnly bool
}

// hasPendingChanges 工作区是否有可提交的改动(pa 据此决定是否跳过提交)。
// -uall:配置 status.showUntrackedFiles=no 时 porcelain 会漏掉未跟踪文件,
// 而 git add -A 仍会暂存它们;--ignore-submodules=dirty:子模块仅内容脏时
// porcelain 报告 M,但 add -A 没有可暂存内容,提交必然失败。
func hasPendingChanges() (bool, error) {
	output, err := exec.Command("git", "status", "--porcelain", "-uall", "--ignore-submodules=dirty").Output()
	if err != nil {
		return false, fmt.Errorf(i18n.T("error.command.execution")+" %w", err)
	}
	return strings.TrimSpace(string(output)) != "", nil
}

// getFileStatuses 获取工作区文件状态(git status --porcelain -z)。
// 直接执行而非走 spinner:瞬时命令,spinner 只会拖慢响应,
// 保证 ps 启动即显示选择列表。
// -z:文件名原样输出(NUL 分隔、无引号转义),含空格的路径不再被
// strings.Fields 截断;重命名/复制记录在 -z 下反转为 "<目标>\0<来源>"(目标在前)。
func getFileStatuses() ([]FileStatus, error) {
	cmd := exec.Command("git", "status", "--porcelain", "-z", "-uall", "--ignore-submodules=dirty")
	output, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf(i18n.T("error.command.execution")+" %w", err)
	}
	return parsePorcelainZ(string(output)), nil
}

// parsePorcelainZ 解析 git status --porcelain -z 输出:
// 每条记录为 "XY <path>",NUL 分隔;R/C 记录紧跟一条来源路径(目标路径在前)。
func parsePorcelainZ(output string) []FileStatus {
	records := strings.Split(output, "\x00")
	files := make([]FileStatus, 0, len(records))

	for i := 0; i < len(records); i++ {
		record := records[i]
		if len(record) < 4 || record[2] != ' ' {
			continue
		}
		// record[1] == ' ' 表示工作区与索引一致(改动已暂存,或暂存的重命名/删除)
		entry := FileStatus{Status: strings.TrimSpace(record[:2]), Path: record[3:], IndexOnly: record[1] == ' '}
		if strings.ContainsAny(record[:2], "RC") && i+1 < len(records) {
			i++ // 来源路径:提交时由索引带入,无需也不可再 git add
		}
		files = append(files, entry)
	}

	return files
}
