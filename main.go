// Command xverctl is the command-line tool of XVer Cloud.
package main

import (
	"os"

	"github.com/xver-cloud/xverctl/internal/cli"
)

func main() {
	os.Exit(cli.Main(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}
