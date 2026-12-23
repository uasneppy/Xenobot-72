package modules

import (
	"bytes"
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/config"
	"github.com/uasneppy/Xenobot-72/xenobot/db/devs"
	"github.com/uasneppy/Xenobot-72/xenobot/db/lang"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modevidence"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chat_status"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/formatting"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/jev"
)

// /exportspam sends the developer team the labelled texts of every group that helps improve the AI
// spam filter, one JSON object per line in the format scripts/aieval reads. No line names a chat, a
// record or a date.

const (
	spamExportBatch   = 500
	spamExportTimeout = 2 * time.Minute
)

// spamExportMaxBytes keeps the file under the 50 MB a bot may upload. A variable only for tests.
var spamExportMaxBytes = 45 << 20

type spamExportLine struct {
	Text     string `json:"text"`
	Label    string `json:"label"`
	Language string `json:"language"`
}

const (
	// The letters only one of the two languages has.
	ukrainianLetters = "іїєґ"
	russianLetters   = "ыэъё"
)

// spamNoWords is what of a kept text says nothing about its language: links, @names and what
// spamScrub left in their place.
var spamNoWords = regexp.MustCompile(jev.URLPattern.String() + `|tg://\S*|@\S+|\[number\]`)

// spamLanguage is the language code of a kept text, decided from its letters: text in Cyrillic with
// letters only Ukrainian or only Russian has is that; text in Latin letters is English when the
// filter said so. Anything else is in the group's language if that uses the text's alphabet, and
// "other" if not or if the group has none.
func spamLanguage(text string, english bool, group string) string {
	var cyrillic, latin, uk, ru int
	for _, r := range strings.ToLower(spamNoWords.ReplaceAllString(text, " ")) {
		switch {
		case unicode.Is(unicode.Cyrillic, r):
			cyrillic++
			if strings.ContainsRune(ukrainianLetters, r) {
				uk++
			} else if strings.ContainsRune(russianLetters, r) {
				ru++
			}
		case unicode.Is(unicode.Latin, r):
			latin++
		}
	}
	groupCyrillic := group == "uk" || group == "ru"
	switch {
	case cyrillic > latin && uk > ru:
		return "uk"
	case cyrillic > latin && ru > uk:
		return "ru"
	case latin > cyrillic && english:
		return "en"
	case group == "", cyrillic > latin && !groupCyrillic, latin > cyrillic && (groupCyrillic || group == "hi"):
		return "other"
	}
	return group
}

// spamExportOf is the line of one kept text of a group that speaks group; false for one with no
// words, a bare picture.
func spamExportOf(e modevidence.Evidence, group string) (spamExportLine, bool) {
	text := e.Text
	if e.MediaID != "" || strings.HasPrefix(text, "[photo]") {
		text = strings.TrimSpace(strings.TrimPrefix(text, "[photo]"))
	}
	label := map[string]string{modevidence.LabelGood: "good", modevidence.LabelBad: "spam"}[e.Label]
	if strings.TrimSpace(text) == "" || label == "" {
		return spamExportLine{}, false
	}
	return spamExportLine{Text: text, Label: label, Language: spamLanguage(text, e.Language == aispamLanguageEnglish, group)}, true
}

// spamExportFile reads the labelled texts in batches into at most spamExportMaxBytes of whole lines.
// cut reports that texts were left out.
func spamExportFile(ctx context.Context) (file *bytes.Buffer, cut bool, err error) {
	file = &bytes.Buffer{}
	encoder := func(line spamExportLine) ([]byte, error) {
		var out bytes.Buffer
		enc := json.NewEncoder(&out)
		enc.SetEscapeHTML(false)
		err := enc.Encode(line)
		return out.Bytes(), err
	}
	groups := map[int64]string{}
	groupLanguage := func(chatID int64) string {
		language, known := groups[chatID]
		if !known {
			// Unknown when it cannot be read: the text's own letters may still decide.
			language, _ = lang.LoadGroupLanguageContext(ctx, chatID)
			groups[chatID] = language
		}
		return language
	}
	var after int64
	for {
		rows, err := modevidence.ListLabelled(ctx, after, spamExportBatch)
		if err != nil {
			return nil, false, err
		}
		for _, row := range rows {
			after = row.RecordID
			line, ok := spamExportOf(row, groupLanguage(row.ChatID))
			if !ok {
				continue
			}
			encoded, err := encoder(line)
			if err != nil {
				return nil, false, err
			}
			if file.Len()+len(encoded) > spamExportMaxBytes {
				return file, true, nil
			}
			file.Write(encoded)
		}
		if len(rows) < spamExportBatch {
			return file, false, nil
		}
	}
}

func (moduleStruct) exportSpam(b *gotgbot.Bot, ctx *ext.Context) error {
	user := chat_status.RequireUser(b, ctx)
	if user == nil {
		return ext.EndGroups
	}
	if user.Id != config.AppConfig.OwnerId && !devs.GetTeamMemInfo(user.Id).IsDev {
		return ext.ContinueGroups
	}
	msg := ctx.EffectiveMessage
	tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
	reply := func(key string) error {
		_, err := msg.Reply(b, settingsText(tr, key), formatting.Shtml())
		if err != nil {
			log.Error(err)
		}
		return ext.EndGroups
	}
	// The texts are members' messages: they go to the developer alone.
	if ctx.EffectiveChat.Type != "private" {
		return reply("aispam_export_private")
	}
	callCtx, cancel := context.WithTimeout(context.Background(), spamExportTimeout)
	defer cancel()
	file, cut, err := spamExportFile(callCtx)
	if err != nil {
		log.Errorf("[AISpam] the labelled texts could not be read: %s", escalationErrClass(err))
		return reply("aispam_export_failed")
	}
	if file.Len() == 0 {
		return reply("aispam_export_empty")
	}
	caption := settingsText(tr, "aispam_export_caption")
	if cut {
		caption += " " + settingsText(tr, "aispam_export_cut")
	}
	_, err = b.SendDocumentWithContext(callCtx, user.Id, gotgbot.InputFileByReader("spam-labelled.jsonl", file),
		&gotgbot.SendDocumentOpts{Caption: caption})
	if err != nil {
		log.Errorf("[AISpam] the labelled texts were not sent: %s", escalationErrClass(err))
		return reply("aispam_export_failed")
	}
	return ext.EndGroups
}
