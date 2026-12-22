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
	lateDelay    time.Duration      // how long the late join answer waits
	offlineDelay time.Duration      // time to go offline before a send
	waitLimit    time.Duration      // how long to wait for an update; 0 means 5 minutes
	prompted     func(waiting bool) // tests type here, once a question is on screen
}

const (
	exitFailed  = 1
	exitUsage   = 2
	exitStopped = 130
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	// After the first Ctrl+C a second one ends the program at once.
	context.AfterFunc(ctx, stop)
	dir, err := os.Getwd()
	if err != nil {
		fmt.Println(render(langOf(os.Args[1:]), "no_folder")+":", err)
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
	lang    string
}

// parseArgs never repeats an argument back: a person may paste the token there.
func parseArgs(args []string) (options, error) {
	var o options
	if len(args) == 0 {
		return o, fail("no_command")
	}
	o.command = args[0]
	if o.command != "join" && o.command != "tag" && o.command != "ephemeral" {
		return o, fail("bad_command")
	}
	fs := flag.NewFlagSet("livetest", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Int64Var(&o.group, "group", 0, "")
	fs.StringVar(&o.webURL, "url", "https://example.com", "")
	fs.StringVar(&o.lang, "lang", "uk", "")
	if err := fs.Parse(args[1:]); err != nil || fs.NArg() != 0 {
		return o, fail("bad_options")
	}
	if o.lang != "uk" && o.lang != "en" {
		return o, fail("bad_lang")
	}
	if o.group >= 0 {
		return o, fail("no_group")
	}
	if u, err := url.Parse(o.webURL); err != nil || u.Scheme != "https" || u.Host == "" {
		return o, fail("bad_url")
	}
	return o, nil
}

func run(ctx context.Context, args []string, cfg config) int {
	lang := langOf(args)
	o, err := parseArgs(args)
	if err != nil {
		_, _ = fmt.Fprintf(cfg.out, "%s\n%s\n", inLang(err, lang), render(lang, "usage"))
		return exitUsage
	}
	token := strings.TrimSpace(cfg.getenv("LIVETEST_TOKEN"))
	if err := checkToken(token, cfg); err != nil {
		_, _ = fmt.Fprintln(cfg.out, inLang(err, lang))
		return exitUsage
	}
	s, err := newSession(token, o.group, cfg)
	if err != nil {
		_, _ = fmt.Fprintln(cfg.out, err)
		return exitFailed
	}
	s.lang = lang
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
	case errors.Is(err, errSkipped):
		s.note("Skipped by the person.")
	case errors.Is(err, errStopped) || ctx.Err() != nil:
		s.note("The test was stopped before the end.")
		code = exitStopped
	case errors.Is(err, errNothing):
		s.say("timed_out")
		s.note("The test stopped: nothing arrived from Telegram in time.")
		code = exitFailed
	case err != nil:
		s.say("failed", inLang(err, lang))
		s.noteUntrusted("The test failed: ", err.Error())
		code = exitFailed
	}
	path, err := s.writeReport(o.command)
	if err != nil {
		s.say("no_report", err)
		return exitFailed
	}
	s.say("report_path", path)
	return code
}

// inLang words an error for the person.
func inLang(err error, lang string) string {
	var u *userError
	if errors.As(err, &u) {
		return u.in(lang)
	}
	return err.Error()
}
