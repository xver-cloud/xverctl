package main

import (
	_ "embed"

	"github.com/xver-cloud/xverctl/internal/cli"
)

//go:embed SKILL.md
var skill []byte

func init() { cli.Skill = skill }
