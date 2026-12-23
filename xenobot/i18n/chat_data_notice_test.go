//go:build testtools

package i18n

import (
	"strings"
	"testing"
)

// TestChatDataNoticesNameWhatIsSent holds that both texts that tell people what a conversation sends to the provider
// name what comes from elsewhere (the title of a quoted chat and the posts members forward), the date and the time.
func TestChatDataNoticesNameWhatIsSent(t *testing.T) {
	// The title of the quoted chat, the start of "to forward", the date with the time.
	said := map[string][2][3]string{
		"en": {{"another chat with its title", "forward", "date and time"}, {"another chat with its title", "forward", "date and time"}},
		"uk": {{"іншого чату з його назвою", "пересла", "дату й час"}, {"іншого чату з його назвою", "пересла", "дата й час"}},
		"ru": {{"другого чата с его названием", "пересла", "дату, время"}, {"другого чата с его названием", "пересла", "дата и время"}},
		"es": {{"otro chat con su título", "reenviado", "la fecha, la hora"}, {"otro chat con su título", "reenviado", "la fecha y la hora"}},
		"fr": {{"autre chat avec son titre", "transfér", "date, heure"}, {"autre chat avec son titre", "transfér", "date et heure"}},
		"hi": {{"उस चैट का शीर्षक", "फ़ॉरवर्ड", "तारीख, समय"}, {"उस चैट का शीर्षक", "फ़ॉरवर्ड", "तारीख और समय"}},
		"id": {{"chat lain dengan judulnya", "terusan", "tanggal dan waktu"}, {"chat lain dengan judulnya", "terusan", "tanggal dan waktu"}},
		"pt": {{"outro chat com o título dele", "encaminha", "a data, a hora"}, {"outro chat com o título dele", "encaminha", "a data e a hora"}},
	}
	for _, lang := range staffLocales {
		data := loadStaffLocale(t, lang)
		for i, key := range []string{"settings_chat_data_notice", "chat_help_msg"} {
			text, _ := data[key].(string)
			for _, want := range said[lang][i] {
				if want == "" || !strings.Contains(text, want) {
					t.Errorf("%s: %s does not say %q", lang, key, want)
				}
			}
		}
	}
}
