package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
)

// entry is one line of the report. untrusted is text from Telegram or from the
// person, from which names are removed.
type entry struct{ text, untrusted string }

func (s *session) note(format string, args ...any) {
	s.entries = append(s.entries, entry{text: fmt.Sprintf(format, args...)})
}

func (s *session) noteUntrusted(prefix, untrusted string) {
	s.entries = append(s.entries, entry{text: prefix, untrusted: untrusted})
}

// answered shows and records what Telegram said to one call.
func (s *session) answered(method string, took time.Duration, err error) {
	ms := took.Milliseconds()
	if err == nil {
		s.say("ok_line", method, ms)
		s.note("  %s ok (%d ms)", method, ms)
		return
	}
	text := err.Error()
	prefix := fmt.Sprintf("  %s error (%d ms): ", method, ms)
	var tg *gotgbot.TelegramError
	if errors.As(err, &tg) {
		text = tg.Description
		prefix = fmt.Sprintf("  %s error %d: ", method, tg.Code)
	}
	s.say("error_line", method, text, ms)
	if tg != nil {
		text = fmt.Sprintf("%s (%d ms)", text, ms)
	}
	s.noteUntrusted(prefix, text)
}

func (s *session) writeReport(command string) (string, error) {
	now := time.Now()
	var b strings.Builder
	fmt.Fprintf(&b, "Live test: %s\nTime: %s\n\n", command, now.UTC().Format(time.RFC3339))
	for _, e := range s.entries {
		b.WriteString(e.text + hideNames(e.untrusted, s.names) + "\n")
	}
	path := filepath.Join(s.cfg.dir, fmt.Sprintf("livetest-%s-%s.txt", command, now.Format("20060102-150405")))
	// Readable by everyone: it holds no secret, and a file written inside docker
	// must open outside it.
	return path, os.WriteFile(path, []byte(hideToken(b.String(), s.guard.token)), 0o644) // #nosec G306 -- the report holds no token and no names, and one written inside docker must open outside it
}
