package main

import (
	"errors"
	"os"
	"testing"

	"github.com/verygoodsoftwarellc/flare-cli/internal/testenv"
)

func TestMain(m *testing.M) {
	os.Exit(testenv.Run(m))
}

func TestTestsUseAThrowawayHome(t *testing.T) {
	testenv.Check(t)
}

func TestFormatErrorUsesInvokedExecutableName(t *testing.T) {
	got := formatError("flare-cli", errors.New("not authenticated"))
	if got != "flare-cli: not authenticated" {
		t.Fatalf("unexpected error %q", got)
	}
}
