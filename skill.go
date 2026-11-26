package main

import (
	_ "embed"

	"github.com/xver-cloud/xverctl/internal/cli"
)

//go:embed SKILL.md
var skill []byte

// The whole guide for AI agents; 'go test ./internal/cli -update' rewrites it from the commands.
//
//go:embed docs/llms-xverctl.md
var agentsFull []byte

func init() {
	cli.Skill = skill
	cli.AgentsFull = agentsFull
}
