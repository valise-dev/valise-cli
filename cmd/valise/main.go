// Command valise is the entry point of valise-cli.
//
// This is a placeholder until the Cobra-based CLI lands (milestone 1).
package main

import (
	"fmt"
	"os"

	"github.com/valise-dev/valise-cli/internal/version"
)

func main() {
	if len(os.Args) > 1 && (os.Args[1] == "--version" || os.Args[1] == "version") {
		fmt.Println(version.String())
		return
	}
	fmt.Fprintln(os.Stderr, "valise: not implemented yet. Run 'valise --version'.")
	os.Exit(1)
}
