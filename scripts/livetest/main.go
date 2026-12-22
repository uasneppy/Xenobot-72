// Command livetest tries, in a throwaway group with a throwaway bot, the Telegram
// features no automatic test can prove: join request queries, member tags and
// messages only one member sees. It imports nothing of the rest of the
// repository, so it opens no database.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

// config is everything run takes from outside, so tests can replace it.
type config struct {
	getenv       func(string) string
	dir          string // where .env is looked for and the report is written
	apiURL       string // empty means Telegram
	in           io.Reader
	out          io.Writer
	lateDelay    time.Duration // how long the late join answer waits
	offlineDelay time.Duration // time to go offline before a send
	waitLimit    time.Duration // how long to wait for an update; 0 means 5 minutes
}

const (
	exitFailed  = 1
	exitUsage   = 2
	exitStopped = 130

	usage = `usage: livetest <join|tag|ephemeral> -group <ID of the test group, like -1001234567890> [-url <https page for join>]
The throwaway bot's token is read from the LIVETEST_TOKEN environment variable.`
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	// After the first Ctrl+C a second one ends the program at once.
	context.AfterFunc(ctx, stop)
	dir, err := os.Getwd()
	if err != nil {
		fmt.Println("cannot find the current folder:", err)
		os.Exit(exitFailed)
	}
	os.Exit(run(ctx, os.Args[1:], config{
		getenv: os.Getenv, dir: dir, in: os.Stdin, out: os.Stdout,
		lateDelay: 12 * time.Second, offlineDelay: 10 * time.Second,
	}))
}

type options struct {
	command string
	group   int64
	webURL  string
}

// parseArgs never repeats an argument back: a person may paste the token there.
func parseArgs(args []string) (options, error) {
	var o options
	if len(args) == 0 {
		return o, errors.New("say which test: join, tag or ephemeral")
	}
	o.command = args[0]
	if o.command != "join" && o.command != "tag" && o.command != "ephemeral" {
		return o, errors.New("the first word must be join, tag or ephemeral")
	}
	fs := flag.NewFlagSet("livetest", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Int64Var(&o.group, "group", 0, "")
	fs.StringVar(&o.webURL, "url", "https://example.com", "")
	if err := fs.Parse(args[1:]); err != nil || fs.NArg() != 0 {
		return o, errors.New("could not understand the options")
	}
	if o.group >= 0 {
		return o, errors.New("-group is needed: the ID of the test group, a number that starts with -100")
	}
	if u, err := url.Parse(o.webURL); err != nil || u.Scheme != "https" || u.Host == "" {
		return o, errors.New("-url must be an https address")
	}
	return o, nil
}

func run(ctx context.Context, args []string, cfg config) int {
	o, err := parseArgs(args)
	if err != nil {
		_, _ = fmt.Fprintf(cfg.out, "%v\n%s\n", err, usage)
		return exitUsage
	}
	token := strings.TrimSpace(cfg.getenv("LIVETEST_TOKEN"))
	if err := checkToken(token, cfg); err != nil {
		_, _ = fmt.Fprintln(cfg.out, err)
		return exitUsage
	}
	s, err := newSession(token, o.group, cfg)
	if err != nil {
		_, _ = fmt.Fprintln(cfg.out, err)
		return exitFailed
	}
	s.startInput(ctx)

	err = s.start(ctx)
	if err == nil {
		switch o.command {
		case "join":
			err = s.join(ctx, o.webURL)
		case "tag":
			err = s.tag(ctx)
		case "ephemeral":
			err = s.ephemeral(ctx)
		}
	}
	// Cleaning up and the report happen even after Ctrl+C.
	s.cleanup()

	code := 0
	switch {
	case errors.Is(err, errStopped) || ctx.Err() != nil:
		s.note("The test was stopped before the end.")
		code = exitStopped
	case err != nil:
		s.say("\nThe test could not go on: %v", err)
		s.noteUntrusted("The test failed: ", err.Error())
		code = exitFailed
	}
	path, err := s.writeReport(o.command)
	if err != nil {
		s.say("Could not write the report: %v", err)
		return exitFailed
	}
	s.say("\nThe report is in this file. Send it back:\n%s", path)
	return code
}
