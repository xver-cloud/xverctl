package cli

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/xver-cloud/xverctl/internal/config"
	"github.com/xver-cloud/xverctl/internal/exitcode"
)

// Skill is SKILL.md, set by the main package.
var Skill []byte

func (a *app) skillCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "skill", Short: "Install the skill that teaches AI agents to use xverctl safely"}
	var dir string
	var force bool
	install := &cobra.Command{
		Use:   "install",
		Short: "Write SKILL.md for AI agents",
		Long: `Write SKILL.md, which tells an AI agent how to use xverctl safely: dry runs and prices first,
no --yes on deletes without a clear yes from the person, exit codes and what to do next.

The default folder is ~/.claude/skills/xverctl; --dir puts it elsewhere, such as .agents/skills/xverctl
in a repository.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if len(Skill) == 0 {
				return errors.New("this build has no SKILL.md")
			}
			if dir == "" {
				home, err := os.UserHomeDir()
				if err != nil {
					return err
				}
				dir = filepath.Join(home, ".claude", "skills", "xverctl")
			}
			path := filepath.Join(dir, "SKILL.md")
			old, err := os.ReadFile(path)
			switch {
			case errors.Is(err, fs.ErrNotExist):
			case err != nil:
				return err
			case bytes.Equal(old, Skill):
				a.note("%s is up to date.", path)
				return nil
			case !force && !bytes.Contains(old, []byte("\nname: xverctl\n")):
				return fail(exitcode.Usage, "usage_error", "%s exists and is not the xverctl skill; add --force to replace it", path)
			}
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return err
			}
			if err := config.WriteFileAtomic(path, Skill, 0o644); err != nil {
				return err
			}
			a.note("Wrote %s", path)
			return nil
		},
	}
	install.Flags().StringVar(&dir, "dir", "", "folder to write SKILL.md in (default ~/.claude/skills/xverctl)")
	install.Flags().BoolVar(&force, "force", false, "replace a SKILL.md that is not the xverctl skill")
	cmd.AddCommand(install)
	return cmd
}
