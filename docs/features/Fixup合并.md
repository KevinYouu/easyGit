# 功能特性：Fixup 合并（跨提交 + 未提交改动）

## 背景

`squash` 只能合并**连续**提交且会把多条信息拼接成一条。实际开发中更常见的两个诉求是：

1. 把散落在历史里的某几个提交（**不连续**、可能比目标更新或更旧）并进一个指定提交，
   并只保留那个提交原本的信息（`git fixup` 的语义）；
2. 把**还没提交**的改动并进某个历史提交，而不是只能 `amend` 最后一次提交。

原生 git 需要组合 `git rebase -i` + `fixup` 行、或 `git commit --fixup` + `rebase --autosquash`，
并自己处理脏工作区、stash 与冲突。`easyGit fixup` 把这条链路封装成几次选择。

## 交互流程

`easyGit fixup` / `easyGit fx`，主菜单同样有入口。

```
1) 选择折叠来源
   ├─ 已有提交   → 多选源提交（可跨提交，可新于或旧于目标）
   └─ 未提交的改动 → 多选工作区文件
2) 选择目标提交（列表与 sq/d/rs 同一数据源，保留其主题与正文）
3) 护栏与确认 → 执行 →（改写前已推送）可选 force-with-lease 强推
```

- 目标提交是 HEAD 且来源为未提交改动时，直接等价于 `amend --no-edit`：不重排、不 stash。
- 改动已全部在暂存区的记录（暂存的修改、`git mv` 重命名、`git rm` 删除）**不传 `git add`**：
  它们由索引直接带入临时提交，而旧路径已不存在，传了会让整批 pathspec 失败（`fatal: pathspec ... did not match`）。
  同一套过滤也用于 `amend` 与 `push-selected` 的文件暂存；安全确认里的文件数按用户勾选数统计，不受过滤影响。
- 需要重排（源不紧邻目标之后）、区间含合并提交、区间已推送时分别给出确认，措辞明确风险。

## Git 执行链路

模式 A（已有提交）：`base` = 目标与源中最旧提交的父提交（无父则 `--root`）。

```
git -c commit.cleanup=verbatim -c rebase.autoSquash=false rebase -i <base | --root>
  GIT_SEQUENCE_EDITOR="<exe> _internal_rebase_editor"
  EASYGIT_REBASE_CONFIG={"mode":"fixup","targets":["<目标>"],"sources":["<源1>","<源2>"]}
  GIT_EDITOR=true
```

模式 B（未提交改动）：

```
git add -- <勾选文件...>                        # 只传工作区可解析的路径（见下）
git commit --fixup=<目标> --no-verify           # 临时载体提交，随后被折叠
git stash push --include-untracked -m "easyGit fixup <短哈希>"   # 仅当仍有剩余改动
git -c commit.cleanup=verbatim -c rebase.autoSquash=false rebase -i <目标父提交 | --root>
git stash pop stash@{0}                         # 仅在 !isRebaseInProgress() 时
```

### 变基计划重写（`internal/gitcmd/fixup_todo.go`）

`RewriteFixupTodo` 是纯字符串函数，由隐藏子命令 `_internal_rebase_editor` 在 git 回调时执行：

1. 识别 `pick`/`p` 提交行（注释行、空行、`exec`/`break` 一律不动），哈希双向前缀匹配；
2. 把每个源行**搬到目标行之后**并只替换行首命令词为 `fixup`：哈希、主题、缩进、emoji、`|` 全部原样保留；
3. 源按 todo 顺序（旧→新）紧贴目标，保持补丁之间的相对顺序；
4. 目标行原样输出——目标提交信息不经过任何重写。

失败契约：目标/源在计划中缺失或重复、源为空、源等于目标、计划无提交行 → 返回错误且**不写文件**，
git 随即中止变基，历史零改动。

### 关键取舍

- **精确哈希而不是 `--autosquash`**：`--autosquash` 按主题匹配（同名主题会挂错提交），还会顺带重排范围内
  其它 `fixup!`/`squash!` 提交；用精确哈希驱动重写，模式 A/B 共用同一条链路。
- **`-c rebase.autoSquash=false`**：用户若开启 `rebase.autoSquash=true`，git 会在我们的编辑器运行前自动
  重排历史，计划会与用户选择不一致。
- **`-c commit.cleanup=verbatim`**：与 squash 一致，避免默认 `strip` 清理改写目标信息（`#` 开头的行、空行）。
- **显式 stash 而不是 `rebase --autostash`**：`--autostash` 基于 `git stash create`，不包含未跟踪文件；且历史上在
  「变基启动失败」时会漏掉恢复，而我们的主要失败路径恰好是「序列编辑器拒绝计划导致变基未启动」。
- **不传 `--empty`**：该参数自 git 2.45 才有，README 承诺 git 2.0+。实测 git 会把「折叠后无改动」的 `fixup`
  静默丢弃（不打断流程），无需额外处理。
- **`--no-verify`**：临时提交的消息是 `fixup! <主题>`，commit-msg/commitlint 类钩子会误杀；内容在折叠后与工作区一致。

## 护栏

| 护栏 | 说明 |
| --- | --- |
| 变基进行中 | 交给现有恢复菜单（继续/跳过/中止） |
| 选中合并提交 | 单次 `git show -s --format=%H%x1f%P` 识别并拒绝（合并提交不在默认计划里，无法折叠） |
| 区间含合并提交 | 变基会把合并提交压平为线性历史，执行前确认 |
| 模式 A 有已跟踪改动 | 拒绝并提示先 stash/提交（未跟踪文件不阻止变基）；需要折叠工作区改动请用模式 B |
| 已推送历史 | 两种模式都在**改写之前**警告；以受影响区间**最旧**提交为准判断（`isHeadPushed` 只回答 HEAD，父提交可能已推送而 HEAD 未推送） |
| 模式 B 的合并目标 | 与模式 A 相同地拒绝（合并提交不在默认计划里，否则会在创建临时提交后才失败） |
| 未勾选的已暂存文件 | 与 amend 相同：差集逐条列出并确认，防止无关改动被卷进历史改写 |
| 重排 | 源不紧邻目标之后时先确认，提示中间提交可能冲突 |

## 失败与恢复矩阵（模式 B）

| 情况 | 处理 |
| --- | --- |
| `git add` / `commit --fixup` 失败 | 打印 git 输出并返回，无 stash，历史未动 |
| `git stash push` 失败 | `git reset --soft HEAD~1` 回滚临时提交，改动仍在暂存区 |
| 变基未启动（计划被拒等） | 回滚临时提交（仅当 HEAD 仍是它）+ 还原暂存状态，恢复 stash，返回错误 |
| 冲突闭环 → 中止 | 回滚临时提交 + 还原本次 `git add` 的暂存状态 + 恢复 stash（内容与暂存状态都回到操作前），**不再报成功、不提供强推** |
| 序列编辑器拒绝计划 | 变基未启动 → 恢复 stash → 返回错误 |
| 冲突闭环 → 成功 / 跳过 / 中止 | 恢复 stash |
| 冲突闭环 → 退出（变基保持挂起） | **不恢复**，保留 `stash@{0}` 并提示完成/中止后手动 `git stash pop` |
| `git stash pop` 冲突 | 打印冲突提示，git 保留该条目 |

## 相关实现位置

- 交互与流程：`internal/gitcmd/fixup.go`（`Fixup` / `fixupCommits` / `fixupChanges`，菜单与确认均为包级可注入变量）
- 计划重写：`internal/gitcmd/fixup_todo.go`（`RewriteFixupTodo`，squash/drop 的重写也在此，三个模式共用分发器）
- 变基执行：`internal/gitcmd/rebase.go`（`runInternalRebase` / `rebaseConfigs` / `runFixupRebase`）
- 隐藏子命令：`cmd/easygit/commands/internal_rebase_editor.go`
- 命令入口：`cmd/easygit/commands/fixup.go`、`cmd/easygit/root.go`、`cmd/easygit/commands/menu.go`
- 护栏工具：`internal/gitcmd/commits.go`（`getCommitParents` / `hasMergeCommit`）、`internal/gitcmd/amend.go`（`isCommitPushed`）、`internal/gitcmd/stats.go`（`-z` 解析）

## 测试

- 纯函数：`internal/gitcmd/fixup_todo_test.go`（相邻/跨提交/源更旧/缩写命令/注释与 exec 保留/各类非法计划）、
  `fixup_test.go`（`needsReorder`、`selectedFilePaths`）
- 流程：`internal/gitcmd/fixup_test.go`（HEAD 快路径走 amend、菜单取消、脏工作区拒绝、源为空）
- 端到端（编译真实二进制走 git 回调）：`internal/gitcmd/fixup_e2e_test.go`
  - 跨提交折叠到根提交（`--root`，断言提交数、`HEAD^{tree}` 不变、目标信息保留）
  - 相邻折叠、源比目标旧需重排
  - 未提交改动折叠进旧提交（断言 stash 已恢复、未勾选改动与未跟踪文件回到工作区）
  - 冲突后退出：变基保持挂起且 stash 保留
  - 合并提交被拒绝（HEAD 不变、无变基状态）
