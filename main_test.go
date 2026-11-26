package main

import (
	"bytes"
	"os"
	"testing"

	"github.com/xver-cloud/xverctl/internal/cli"
)

// The binary carries SKILL.md and the whole guide for AI agents, so neither needs a network.
func TestEmbedded(t *testing.T) {
	for name, got := range map[string][]byte{"SKILL.md": cli.Skill, "docs/llms-xverctl.md": cli.AgentsFull} {
		want, err := os.ReadFile(name)
		if err != nil || len(got) == 0 || !bytes.Equal(got, want) {
			t.Errorf("%s is not embedded", name)
		}
	}
}
