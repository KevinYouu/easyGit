package commands

import (
	"fmt"

	"github.com/KevinYouu/easyGit/internal/gitcmd"
	"github.com/KevinYouu/easyGit/internal/i18n"
	"github.com/spf13/cobra"
)

func FixupCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "fixup",
		Aliases: []string{"fx"},
		Short:   i18n.T("fixup.short"),
		Run: func(cmd *cobra.Command, args []string) {
			if err := gitcmd.Fixup(); err != nil {
				fmt.Println(err)
			}
		},
	}
	return cmd
}
