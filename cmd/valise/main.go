// Command valise is the entry point of valise-cli.
package main

import (
	"os"

	"github.com/valise-dev/valise-cli/internal/cli"
)

func main() {
	os.Exit(cli.Run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}
