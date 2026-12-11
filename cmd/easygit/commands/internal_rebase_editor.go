package commands

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/KevinYouu/easyGit/internal/gitcmd"
	"github.com/KevinYouu/easyGit/internal/i18n"
	"github.com/spf13/cobra"
)

func InternalRebaseEditorCommand() *cobra.Command {
	return &cobra.Command{
		Use:    "_internal_rebase_editor <file>",
		Short:  "Internal command used as GIT_SEQUENCE_EDITOR",
		Hidden: true,
		Run: func(cmd *cobra.Command, args []string) {
			if len(args) < 1 {
				fmt.Fprintln(os.Stderr, i18n.T("internal.editor.file.missing"))
				os.Exit(1)
			}
			if err := rewriteRebaseTodo(args[0]); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
		},
	}
}

// rewriteRebaseTodo 按 EASYGIT_REBASE_CONFIG 重写 git 传入的变基计划文件。
// 任何失败都不写文件并返回错误:git 随即中止变基,历史零改动。
func rewriteRebaseTodo(path string) error {
	configStr := os.Getenv("EASYGIT_REBASE_CONFIG")
	if configStr == "" {
		return nil
	}

	content, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("%s: %w", i18n.T("internal.editor.read.failed"), err)
	}

	var cfg gitcmd.RebaseEditorConfig
	if err := json.Unmarshal([]byte(configStr), &cfg); err != nil {
		return fmt.Errorf("%s: %w", i18n.T("internal.editor.config.invalid"), err)
	}

	var rewritten string
	switch cfg.Mode {
	case "fixup":
		if len(cfg.Targets) == 0 {
			return fmt.Errorf("%s: %w", i18n.T("internal.editor.config.invalid"), gitcmd.ErrTodoInvalidSelection)
		}
		rewritten, err = gitcmd.RewriteFixupTodo(string(content), cfg.Targets[0], cfg.Sources)
	case "squash":
		rewritten, err = gitcmd.RewriteSquashTodo(string(content), cfg.Targets, cfg.Message)
	case "drop":
		rewritten, err = gitcmd.RewriteDropTodo(string(content), cfg.Targets)
	default:
		return fmt.Errorf("%s: %s", i18n.T("internal.editor.config.invalid"), cfg.Mode)
	}
	if err != nil {
		return fmt.Errorf("%s: %w", i18n.T("internal.editor.rewrite.failed"), err)
	}

	if err := os.WriteFile(path, []byte(rewritten), 0o644); err != nil {
		return fmt.Errorf("%s: %w", i18n.T("internal.editor.write.failed"), err)
	}
	return nil
}
