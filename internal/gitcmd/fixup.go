package gitcmd

import (
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/KevinYouu/easyGit/internal/command"
	"github.com/KevinYouu/easyGit/internal/config"
	"github.com/KevinYouu/easyGit/internal/form"
	"github.com/KevinYouu/easyGit/internal/i18n"
	"github.com/KevinYouu/easyGit/internal/logs"
	"github.com/KevinYouu/easyGit/internal/theme"
)

const (
	fixupModeCommits = "commits"
	fixupModeChanges = "changes"
)

// fixupModeMenu 合并来源选择(测试可注入)
var fixupModeMenu = func(options []config.Option) (string, error) {
	selected, err := form.ListFormColumns(i18n.T("fixup.mode.title"), form.NameDescColumns(), options, form.ListSingle)
	if err != nil {
		return "", err
	}
	return selected[0], nil
}

// fixupTargetSelect 目标提交选择(测试可注入)
var fixupTargetSelect = func(options []config.Option) (string, error) {
	selected, err := form.ListForm(i18n.T("fixup.select.target"), options, form.ListSingle)
	if err != nil {
		return "", err
	}
	return selected[0], nil
}

// fixupSourcesSelect 源提交多选(测试可注入)
var fixupSourcesSelect = func(options []config.Option) ([]string, error) {
	return form.ListForm(i18n.T("fixup.select.sources"), options, form.ListMulti)
}

// fixupFilesSelect 未提交改动文件多选(测试可注入)
var fixupFilesSelect = func(options []config.Option) ([]string, error) {
	return form.ListFormColumns(
		i18n.T("fixup.select.files"),
		[]form.ColumnSpec{
			{Kind: form.ColumnAuto, MaxWidth: form.MaxAutoColumnWidth},
			{Kind: form.ColumnFlex},
		},
		options,
		form.ListMulti,
	)
}

// fixupConfirm 改写历史/折叠确认(测试可注入)
var fixupConfirm = form.Confirm

// Fixup 把源改动折叠进用户指定的目标提交(目标提交的主题与正文保持不变):
//   - 合并已有提交:源提交可跨提交(非连续),可新于或旧于目标;
//   - 合并未提交改动:勾选工作区文件,其余改动临时 stash,变基结束后恢复。
func Fixup() error {
	if isRebaseInProgress() {
		return handleInProgressRebase()
	}

	headerStyle := lipgloss.NewStyle().
		Foreground(theme.PrimaryColor).
		Bold(true).
		Padding(0, 1)
	fmt.Printf("%s\n", headerStyle.Render(i18n.T("fixup.title")))

	options, commits, err := GetCommitsOptions(50)
	if err != nil {
		return err
	}

	hashes := make([]string, len(commits))
	indexOf := make(map[string]int, len(commits))
	for i, commit := range commits {
		hashes[i] = commit.Hash
		indexOf[commit.Hash] = i
	}

	mode, err := fixupModeMenu([]config.Option{
		{Label: i18n.T("fixup.mode.commits"), Description: i18n.T("fixup.mode.commits.desc"), Value: fixupModeCommits},
		{Label: i18n.T("fixup.mode.changes"), Description: i18n.T("fixup.mode.changes.desc"), Value: fixupModeChanges},
	})
	if err != nil {
		return nil
	}

	target, err := fixupTargetSelect(options)
	if err != nil {
		return nil
	}
	targetIndex, ok := indexOf[target]
	if !ok {
		return fmt.Errorf("%s: %s", i18n.T("fixup.select.target"), target)
	}

	if mode == fixupModeChanges {
		return fixupChanges(commits, hashes, targetIndex)
	}
	return fixupCommits(commits, hashes, targetIndex)
}

// fixupCommits 模式 A:把所选源提交折叠进目标提交(可跨提交,必要时重排)
func fixupCommits(commits []Commit, hashes []string, targetIndex int) error {
	if len(commits) < 2 {
		logs.Info(i18n.T("fixup.not.enough.commits"))
		return nil
	}

	target := commits[targetIndex]
	targetRef := hashes[targetIndex]

	sourceOptions := make([]config.Option, 0, len(commits)-1)
	for i, commit := range commits {
		if i == targetIndex {
			continue
		}
		sourceOptions = append(sourceOptions, config.Option{
			Label: fmt.Sprintf("%s %s\n%s • %s", commit.Hash, commit.Message, commit.Date, commit.Author),
			Value: commit.Hash,
		})
	}

	sources, err := fixupSourcesSelect(sourceOptions)
	if err != nil {
		return nil // Esc 取消
	}
	if len(sources) == 0 {
		logs.Info(i18n.T("fixup.no.sources"))
		return nil
	}

	if mergeHash, err := hasMergeCommit(append(slices.Clone(sources), targetRef)); err != nil {
		return err
	} else if mergeHash != "" {
		logs.Error(fmt.Sprintf(i18n.T("fixup.merge.commit"), mergeHash))
		return nil
	}

	if dirty, err := hasTrackedChanges(); err != nil {
		return err
	} else if dirty {
		logs.Error(i18n.T("fixup.dirty.worktree"))
		return nil
	}

	// 受影响区间:从最老的所选提交到 HEAD 全部被重写
	oldestIndex := targetIndex
	sourceIndices := make([]int, 0, len(sources))
	for _, source := range sources {
		idx, ok := commitIndex(hashes, source)
		if !ok {
			return fmt.Errorf("%s: %s", i18n.T("fixup.select.sources"), source)
		}
		sourceIndices = append(sourceIndices, idx)
		oldestIndex = max(oldestIndex, idx)
	}

	if needsReorder(targetIndex, sourceIndices) {
		if !fixupConfirm(fmt.Sprintf(i18n.T("fixup.reorder.warning"),
			len(sources), fmt.Sprintf("%s %s", target.Hash, target.Message))) {
			logs.Info(i18n.T("fixup.cancelled"))
			return nil
		}
	}

	base, err := fixupBase(hashes[oldestIndex])
	if err != nil {
		return err
	}
	if hasMerge, err := rangeHasMerge(base); err != nil {
		return err
	} else if hasMerge && !fixupConfirm(i18n.T("fixup.merge.range.warning")) {
		logs.Info(i18n.T("fixup.cancelled"))
		return nil
	}

	pushedBefore := isCommitPushed(hashes[oldestIndex])
	if pushedBefore && !fixupConfirm(i18n.T("fixup.pushed.warning")) {
		logs.Info(i18n.T("fixup.cancelled"))
		return nil
	}

	if err := runFixupRebase(base, targetRef, sources); err != nil {
		// 中止提示由冲突闭环打印,这里不再重复
		if errors.Is(err, errConflictAborted) {
			return nil
		}
		return err
	}
	logs.Success(i18n.T("fixup.success"))

	if pushedBefore {
		return forcePushRewritten(fixupConfirm)
	}
	return nil
}

// fixupChanges 模式 B:把勾选的未提交改动折叠进目标提交(其余改动临时 stash)。
// 目标为 HEAD 时等价于 amend,直接走 --amend,不需要变基与 stash。
func fixupChanges(commits []Commit, hashes []string, targetIndex int) error {
	target := commits[targetIndex]

	// 合并提交不在默认变基计划里:必须在创建临时提交与 stash 之前拒绝,
	// 否则会留下一个无法折叠的 fixup! 提交(目标为 HEAD 时走 amend,不受此限)。
	if targetIndex > 0 {
		mergeHash, err := hasMergeCommit([]string{hashes[targetIndex]})
		if err != nil {
			return err
		}
		if mergeHash != "" {
			logs.Error(fmt.Sprintf(i18n.T("fixup.merge.commit"), mergeHash))
			return nil
		}
	}

	statuses, err := getFileStatuses()
	if err != nil {
		return err
	}
	if len(statuses) == 0 {
		logs.Info(i18n.T("fixup.no.changes"))
		return nil
	}

	fileOptions := make([]config.Option, 0, len(statuses))
	for _, fs := range statuses {
		fileOptions = append(fileOptions, config.Option{
			Label: fs.Path,
			Value: fs.Path,
			Cells: []string{fs.Status, fs.Path},
		})
	}

	selected, err := fixupFilesSelect(fileOptions)
	if err != nil || len(selected) == 0 {
		logs.Info(i18n.T("fixup.cancelled"))
		return nil
	}
	files := selectedFilePaths(statuses, selected)

	// 操作前已在暂存区的路径:既用于额外内容防护,也用于中止后恢复原暂存状态
	preStaged, err := listStagedFiles()
	if err != nil {
		return err
	}
	chosen := make(map[string]bool, len(selected))
	for _, f := range selected {
		chosen[f] = true
	}
	var extras []string
	for _, s := range preStaged {
		if !chosen[s] {
			extras = append(extras, s)
		}
	}
	if len(extras) > 0 {
		msg := fmt.Sprintf(i18n.T("fixup.staged.extras.warning"), len(extras)) + "\n" + strings.Join(extras, "\n")
		if !fixupConfirm(msg) {
			logs.Info(i18n.T("fixup.cancelled"))
			return nil
		}
	}

	// 已推送:改写历史前先警告(与模式 A、amend 一致)
	pushedBefore := isCommitPushed(hashes[targetIndex])
	if pushedBefore && !fixupConfirm(i18n.T("fixup.pushed.warning")) {
		logs.Info(i18n.T("fixup.cancelled"))
		return nil
	}

	if targetIndex == 0 {
		// 目标就是 HEAD:等价于 amend,无重排、无 stash
		if err := executeAmend(files, ""); err != nil {
			return err
		}
		if pushedBefore {
			return forcePushRewritten(fixupConfirm)
		}
		return nil
	}

	if !fixupConfirm(fmt.Sprintf(i18n.T("fixup.confirm"),
		len(selected), fmt.Sprintf("%s %s", target.Hash, target.Message))) {
		logs.Info(i18n.T("fixup.cancelled"))
		return nil
	}

	base, err := fixupBase(hashes[targetIndex])
	if err != nil {
		return err
	}
	if hasMerge, err := rangeHasMerge(base); err != nil {
		return err
	} else if hasMerge && !fixupConfirm(i18n.T("fixup.merge.range.warning")) {
		logs.Info(i18n.T("fixup.cancelled"))
		return nil
	}

	// 勾选项可能全部已在暂存区(暂存的修改/重命名/删除),此时无需 git add
	if len(files) > 0 {
		if _, err := command.RunCmdWithSpinnerOptions("git", append([]string{"add", "--"}, resolveAbsolutePaths(files)...),
			i18n.T("fixup.add.loading"),
			i18n.T("fixup.add.success"),
			false); err != nil {
			return err
		}
	}

	hasStaged, err := hasStagedChanges()
	if err != nil {
		return err
	}
	if !hasStaged {
		logs.Info(i18n.T("fixup.no.changes"))
		return nil
	}

	if _, err := command.RunCmdWithSpinnerOptions("git",
		[]string{"commit", "--fixup=" + hashes[targetIndex], "--no-verify"},
		i18n.T("fixup.commit.loading"),
		i18n.T("fixup.commit.success"),
		false); err != nil {
		return fmt.Errorf("%s: %w", i18n.T("fixup.commit.failed"), err)
	}

	fixupCommit, err := headFullHash()
	if err != nil {
		return err
	}

	// 中止/失败回滚时把本次 git add 的路径还原为操作前的暂存状态
	unstageAdded := func() {
		added := make([]string, 0, len(files))
		for _, f := range files {
			if !slices.Contains(preStaged, f) {
				added = append(added, f)
			}
		}
		if len(added) == 0 {
			return
		}
		if _, err := command.RunCmdWithSpinnerOptions("git", append([]string{"reset", "-q", "--"}, resolveAbsolutePaths(added)...),
			i18n.T("fixup.unstage.loading"),
			i18n.T("fixup.unstage.success"),
			false); err != nil {
			logs.Error(err.Error())
		}
	}

	stashed, err := stashForFixup(fixupCommit)
	if err != nil {
		rollbackFixupCommit(fixupCommit)
		unstageAdded()
		return err
	}

	restored := false
	restore := func() {
		if !stashed || restored {
			return
		}
		if isRebaseInProgress() {
			logs.Info(fmt.Sprintf(i18n.T("fixup.stash.kept"), "stash@{0}"))
			return
		}
		restored = true
		if err := applyStash(StashEntry{Index: "stash@{0}"}, true); err != nil {
			logs.Error(err.Error())
		}
	}
	defer restore()

	err = runFixupRebase(base, hashes[targetIndex], []string{fixupCommit})
	if err != nil {
		if !isRebaseInProgress() {
			// 变基未生效(计划被拒、启动失败)或已被中止:回滚临时提交并还原
			// 暂存状态,不把半成品留在历史或索引里
			rollbackFixupCommit(fixupCommit)
			unstageAdded()
		}
		// 中止提示由冲突闭环打印,这里不再重复
		if errors.Is(err, errConflictAborted) {
			restore()
			return nil
		}
		return err
	}
	logs.Success(i18n.T("fixup.success"))

	restore()

	if pushedBefore {
		return forcePushRewritten(fixupConfirm)
	}
	return nil
}

// needsReorder 所选源是否已经紧邻目标之后(无需重排)。history 下标越小越新,
// 因此「紧邻」= 源下标集合恰为 targetIndex-1 ... targetIndex-len。
func needsReorder(targetIndex int, sourceIndices []int) bool {
	expected := make([]int, 0, len(sourceIndices))
	for i := 1; i <= len(sourceIndices); i++ {
		expected = append(expected, targetIndex-i)
	}
	sorted := slices.Clone(sourceIndices)
	slices.Sort(sorted)
	slices.Sort(expected)
	return !slices.Equal(sorted, expected)
}

// selectedFilePaths 把勾选路径展开为 git add 参数。
// 只传工作区可解析的路径:改动已全部在暂存区的记录(暂存的重命名/删除、
// 仅索引修改)跳过——它们由索引直接带入新提交,而且 git add 旧路径会
// 因 pathspec 不存在而整批失败。
func selectedFilePaths(statuses []FileStatus, selected []string) []string {
	byPath := make(map[string]FileStatus, len(statuses))
	for _, fs := range statuses {
		byPath[fs.Path] = fs
	}

	paths := make([]string, 0, len(selected))
	appendPath := func(path string) {
		if path != "" && !slices.Contains(paths, path) {
			paths = append(paths, path)
		}
	}
	for _, path := range selected {
		if fs, ok := byPath[path]; ok {
			if fs.IndexOnly {
				continue
			}
			appendPath(fs.Path)
			continue
		}
		appendPath(path)
	}
	return paths
}

// fixupBase 目标区间的变基基点:最老受影响提交的父提交(无父走 --root)
func fixupBase(hash string) (string, error) {
	parent, err := getParentHash(hash)
	if err != nil {
		return "", err
	}
	if parent == "" {
		return "--root", nil
	}
	return parent, nil
}

// rangeHasMerge 受影响区间是否含合并提交:交互式变基会把合并提交压平为线性历史,
// 必须先告知用户。
func rangeHasMerge(base string) (bool, error) {
	revision := "HEAD"
	if base != "--root" {
		revision = base + "..HEAD"
	}
	output, err := exec.Command("git", "rev-list", "--merges", "--count", revision).Output()
	if err != nil {
		return false, fmt.Errorf("git rev-list --merges: %w", err)
	}
	return strings.TrimSpace(string(output)) != "0", nil
}

// hasTrackedChanges 已跟踪文件是否有未提交改动(未跟踪文件不阻止变基,故忽略)
func hasTrackedChanges() (bool, error) {
	output, err := exec.Command("git", "status", "--porcelain", "--untracked-files=no").Output()
	if err != nil {
		return false, fmt.Errorf(i18n.T("error.command.execution")+" %w", err)
	}
	return strings.TrimSpace(string(output)) != "", nil
}

// hasStagedChanges 暂存区是否有改动
func hasStagedChanges() (bool, error) {
	err := exec.Command("git", "diff", "--cached", "--quiet").Run()
	if err == nil {
		return false, nil
	}
	if exitErr, ok := err.(*exec.ExitError); ok && exitErr.ExitCode() == 1 {
		return true, nil
	}
	return false, fmt.Errorf("git diff --cached --quiet: %w", err)
}

// headFullHash 当前 HEAD 完整哈希
func headFullHash() (string, error) {
	output, err := exec.Command("git", "rev-parse", "HEAD").Output()
	if err != nil {
		return "", fmt.Errorf("git rev-parse HEAD: %w", err)
	}
	return strings.TrimSpace(string(output)), nil
}

// stashForFixup 折叠提交已就位,把其余改动(含未跟踪文件)临时 stash 出去,
// 变基要求工作区干净。无剩余改动时不 stash。
// stash 失败时回滚临时提交,改动仍在暂存区,不做变基。
func stashForFixup(fixupCommit string) (bool, error) {
	pending, err := hasPendingChanges()
	if err != nil {
		return false, err
	}
	if !pending {
		return false, nil
	}

	short := fixupCommit
	if len(short) > 7 {
		short = short[:7]
	}
	if _, err := command.RunCmdWithSpinnerOptions("git",
		[]string{"stash", "push", "--include-untracked", "-m", "easyGit fixup " + short},
		i18n.T("fixup.stash.loading"),
		i18n.T("fixup.stash.success"),
		false); err != nil {
		return false, fmt.Errorf("%s: %w", i18n.T("fixup.stash.failed"), err)
	}
	return true, nil
}

// rollbackFixupCommit 回滚临时 fixup 提交:仅当 HEAD 仍是它时执行,
// 避免误伤已经重写过的历史。--soft 把改动留在暂存区,用户内容不丢。
func rollbackFixupCommit(fixupCommit string) {
	head, err := headFullHash()
	if err != nil || head != fixupCommit {
		return
	}
	if _, err := command.RunCmdWithSpinnerOptions("git",
		[]string{"reset", "--soft", "HEAD~1"},
		i18n.T("fixup.rollback.loading"),
		i18n.T("fixup.rollback.success"),
		false); err != nil {
		logs.Error(err.Error())
	}
}

// commitIndex 按短哈希在 hashes 中定位
func commitIndex(hashes []string, hash string) (int, bool) {
	for i, h := range hashes {
		if h == hash {
			return i, true
		}
	}
	return 0, false
}
