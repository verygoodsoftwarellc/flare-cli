package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/verygoodsoftwarellc/flare-cli/internal/command"
)

func main() {
	name := filepath.Base(os.Args[0])
	if err := command.Execute(name); err != nil {
		fmt.Fprintln(os.Stderr, formatError(name, err))
		os.Exit(1)
	}
}

// formatError makes the error safe for the terminal: errors often carry the
// server's own detail text, which must not drive it.
func formatError(name string, err error) string {
	return command.TerminalSafe(fmt.Sprintf("%s: %v", name, err))
}
