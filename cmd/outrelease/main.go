package main

import (
	"context"
	"os"
	"strings"

	"github.com/outelier/core/cli"

	"github.com/outelier/outrelease/internal/app"
)

var version = "0.0.0-dev"

func main() {
	os.Exit(cli.Run(context.Background(), withRootCommand(os.Args[1:]), cli.Streams{
		In:  os.Stdin,
		Out: os.Stdout,
		Err: os.Stderr,
	}, app.New(version)))
}

// withRootCommand keeps the documented `outrelease [--dry-run]` form working.
// Core requires a command before it dispatches to a product app, so a bare
// release invocation is routed through the product's explicit release command.
func withRootCommand(args []string) []string {
	if hasCommand(args) {
		return args
	}
	return append(args, "release")
}

func hasCommand(args []string) bool {
	for i := 0; i < len(args); i++ {
		switch arg := args[i]; {
		case arg == "--":
			return i+1 < len(args)
		case arg == "--cwd" || arg == "--config":
			i++
		case strings.HasPrefix(arg, "--cwd=") || strings.HasPrefix(arg, "--config="):
		case arg == "--dry-run" || arg == "--verbose" || arg == "--quiet" ||
			arg == "--json" || arg == "--no-color" || arg == "--version" || arg == "--help":
		default:
			return true
		}
	}
	return false
}
