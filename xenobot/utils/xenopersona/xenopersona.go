// Package xenopersona holds the static system text of Xenobot-72's
// conversations: who the bot is (persona.md) and what it knows of the series
// (archive.md). It is a standard-library leaf so the spike tool can use it
// without the pre-main database connection of xenobot/config and xenobot/db.
//
// The text is the same bytes for every chat and every user, which is what lets
// a provider cache it. Nothing that varies (a date, a chat title, a name) may
// ever be added here; that belongs in the dynamic system text.
package xenopersona

import (
	_ "embed"
	"strings"
)

//go:embed persona.md
var personaMD string

//go:embed persona_uk.md
var personaUKMD string

//go:embed archive.md
var archiveMD string

// separator joins the persona and the archive.
const separator = "\n\n---\n\n"

// staticText is built once: the persona, the fact sheet, then the archive
// without its leading source comment.
var staticText = strings.TrimSpace(personaMD) + separator + FactSheetText() + separator + stripLeadingComment(archiveMD)

// staticTextUK is the Ukrainian variant: the Ukrainian persona (with Ukrainian example lines, which
// pull a model's style harder than a rule does) followed by the same fact sheet and archive.
var staticTextUK = strings.TrimSpace(personaUKMD) + separator + FactSheetText() + separator + stripLeadingComment(archiveMD)

// StaticSystemText returns the persona followed by the archive. It returns the
// same string on every call.
func StaticSystemText() string {
	return staticText
}

// StaticSystemTextFor returns the static text for a group language code ("uk" is the Ukrainian
// variant, any other code the default one). It is chosen by the group's stored language, a stable
// setting, never by the message, and each variant is the same bytes on every call, so a provider
// caches one text per language.
func StaticSystemTextFor(code string) string {
	if strings.EqualFold(strings.TrimSpace(code), "uk") {
		return staticTextUK
	}
	return staticText
}

// stripLeadingComment drops an HTML comment at the very start of the archive.
// The comment names the source of record for maintainers; the model does not
// need it.
func stripLeadingComment(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "<!--") {
		if _, rest, ok := strings.Cut(s, "-->"); ok {
			s = rest
		}
	}
	return strings.TrimSpace(s)
}
