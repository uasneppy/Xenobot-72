//go:build testtools

package modules

import (
	"reflect"
	"strings"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

// The tables hold every right gotgbot knows, each reads its own field, and each has words in every
// language. CanBeEdited and IsAnonymous are no rights: one is about the bot, the other is never said.
func TestLogRightsTables(t *testing.T) {
	withRealLocales(t)
	for _, c := range []struct {
		table  []logRight
		member gotgbot.ChatMember
		skip   map[string]bool
	}{
		{logAdminRights, gotgbot.ChatMemberAdministrator{}, map[string]bool{"CanBeEdited": true, "IsAnonymous": true}},
		{logMemberRights, gotgbot.ChatMemberRestricted{}, map[string]bool{"IsMember": true}},
	} {
		typ := reflect.TypeOf(c.member)
		byField := map[string]logRight{}
		for _, r := range c.table {
			byField[r.Field] = r
		}
		fields := 0
		for i := range typ.NumField() {
			f := typ.Field(i)
			if f.Type.Kind() != reflect.Bool || c.skip[f.Name] {
				continue
			}
			fields++
			right, ok := byField[f.Name]
			if !ok {
				t.Errorf("%s has no row for %s", typ.Name(), f.Name)
				continue
			}
			value := reflect.New(typ).Elem()
			value.Field(i).SetBool(true)
			merged := value.Interface().(gotgbot.ChatMember).MergeChatMember()
			for _, other := range c.table {
				if other.Get(merged) != (other.Field == f.Name) {
					t.Errorf("%s: row %s reads the wrong field for %s", typ.Name(), other.Field, right.Field)
				}
			}
		}
		if fields != len(c.table) {
			t.Errorf("%s: %d rows for %d rights", typ.Name(), len(c.table), fields)
		}
		for _, code := range []string{"en", "es", "fr", "hi", "id", "pt", "ru", "uk"} {
			tr := i18n.MustNewTranslator(code)
			for _, r := range c.table {
				if strings.TrimSpace(logWord(tr, r.Key, nil)) == "" {
					t.Errorf("%s: %s is empty", code, r.Key)
				}
			}
		}
	}
}

// Every other key of the members' posts that no template check sees, being held in a table or built.
func TestLogMemberWords(t *testing.T) {
	withRealLocales(t)
	for _, code := range []string{"en", "es", "fr", "hi", "id", "pt", "ru", "uk"} {
		tr := i18n.MustNewTranslator(code)
		for _, key := range []string{
			"log_t_join", "log_t_leave", "log_t_request", "log_t_request_declined", "log_t_request_approved",
			"log_t_promoted", "log_t_demoted", "log_t_admin_rights", "log_t_admin_title", "log_t_owner",
			"log_l_admin_title", "log_t_tag", "log_t_captcha_solved", "log_t_captcha_failed", "log_t_captcha_button",
			"log_t_captcha_web", "log_t_captcha_text", "log_l_bio", "log_l_tag", "log_l_attempts",
			"log_w_forever", "log_w_folder_link", "log_w_owner", "log_w_not_owner", "log_w_removed_tag",
		} {
			if strings.TrimSpace(logWord(tr, key, nil)) == "" {
				t.Errorf("%s: %s is empty", code, key)
			}
		}
	}
}
