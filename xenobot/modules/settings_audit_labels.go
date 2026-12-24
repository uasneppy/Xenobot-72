package modules

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"html"
	"maps"
	"strings"

	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

// The words of a settings post come from the page's own texts, so a post names a setting as the
// menu does.

// settingsAuditPlain is a locale text as a post shows it: no tags, no entities.
func settingsAuditPlain(s string) string {
	return strings.TrimSpace(html.UnescapeString(logHTMLTag.ReplaceAllString(s, "")))
}

// settingsAuditRow splits a page line such as "Status: {state}" at its value param: the name is what
// stands before it, the value is value and whatever the line says after it. params fill the line's
// other placeholders.
func settingsAuditRow(v logView, id, textKey, param, value string, params ...i18n.TranslationParams) settingsAuditLine {
	p := i18n.TranslationParams{}
	if len(params) > 0 {
		maps.Copy(p, params[0])
	}
	p[param] = "\x00" + value
	name, shown, _ := strings.Cut(settingsText(v.Tr, textKey, p), "\x00")
	return settingsAuditLine{
		Key: id, Name: strings.TrimRight(settingsAuditPlain(name), " :([—–-\"“«"), Value: settingsAuditPlain(shown),
	}
}

// trimValue drops the punctuation a line leaves around a value once its other parts are empty.
func (l settingsAuditLine) trimValue(cutset string) settingsAuditLine {
	l.Value = strings.TrimRight(l.Value, cutset)
	return l
}

// settingsAuditSwitch is settingsAuditRow for an On or Off value.
func settingsAuditSwitch(v logView, id, textKey string, on bool) settingsAuditLine {
	return settingsAuditRow(v, id, textKey, "state", v.onOff(on))
}

// settingsAuditNamed is a line whose name is a locale text of its own. An icon-first button label
// such as "{state} Catch disguised words" is named by filling its placeholder with nothing.
func settingsAuditNamed(v logView, id, nameKey, value string, params ...i18n.TranslationParams) settingsAuditLine {
	return settingsAuditLine{Key: id, Name: settingsAuditPlain(settingsText(v.Tr, nameKey, params...)), Value: settingsAuditPlain(value)}
}

// settingsAuditText is the plain text of key.
func settingsAuditText(v logView, key string, params ...i18n.TranslationParams) string {
	return settingsAuditPlain(settingsText(v.Tr, key, params...))
}

// settingsAuditMark stands for content the post never shows: only its change is said.
func settingsAuditMark(parts ...any) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%#v", parts)))
	return hex.EncodeToString(sum[:8])
}

// settingsAuditSet is "set" or "not set" for a text or a link the post never shows.
func settingsAuditSet(v logView, set bool) string {
	if set {
		return settingsAuditText(v, "log_w_set")
	}
	return settingsAuditText(v, "settings_state_not_set")
}

// settingsAuditCollect runs several snapshot parts and joins their lines; the first error ends it.
func settingsAuditCollect(ctx context.Context, parts ...func(context.Context) ([]settingsAuditLine, error)) ([]settingsAuditLine, error) {
	var all []settingsAuditLine
	for _, part := range parts {
		lines, err := part(ctx)
		if err != nil {
			return nil, err
		}
		all = append(all, lines...)
	}
	return all, nil
}
