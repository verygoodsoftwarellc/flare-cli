package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/verygoodsoftwarellc/flare-cli/internal/command"
)

func main() {
	name := filepath.Base(os.Args[0])
	if err := command.Execute(name); err != nil {
		fmt.Fprintln(os.Stderr, formatError(name, err))
		os.Exit(1)
	}
}

// formatError keeps only visible characters, spaces, tabs and newlines:
// errors often carry the server's own detail text, which must not drive
// the terminal.
func formatError(name string, err error) string {
	return strings.Map(func(char rune) rune {
		if char == '\n' || char == '\t' || unicode.IsGraphic(char) {
			return char
		}
		return -1
	}, fmt.Sprintf("%s: %v", name, err))
}
