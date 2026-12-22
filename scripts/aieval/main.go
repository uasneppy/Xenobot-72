// Command aieval measures the AI providers the bot uses on labelled examples. It
// starts no bot and opens no database. See README.md in this folder.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
)

// env is what a subcommand takes from the process. A test points endpoint at its own
// server; empty means the provider's.
type env struct {
	out      io.Writer
	getenv   func(string) string
	endpoint string
}

// commands holds the subcommands by name.
var commands = map[string]func(context.Context, []string, env) error{
	"spam": runSpam,
}

func run(ctx context.Context, args []string, e env) error {
	if len(args) == 0 || commands[args[0]] == nil {
		return errors.New("usage: aieval spam -in file.jsonl [-model name] [-yes]")
	}
	return commands[args[0]](ctx, args[1:], e)
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	err := run(ctx, os.Args[1:], env{out: os.Stdout, getenv: os.Getenv})
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, "aieval:", err)
		os.Exit(1)
	}
}
