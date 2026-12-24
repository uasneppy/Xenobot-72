//go:build testtools

package i18n

// logLocaleCommands holds the rows of the log_ keys of the setting commands (see logLocaleShared).
var logLocaleCommands = map[string]int{
	"log_w_filter_replaced":  26,
	"log_w_note_replaced":    26,
	"log_w_filters":          12,
	"log_w_notes":            12,
	"log_w_blacklist":        24,
	"log_w_reactions":        14,
	"log_w_privnote":         26,
	"log_w_privaterules":     26,
	"log_w_rulesbutton":      24,
	"log_w_antichannelpin":   30,
	"log_w_cleanlinked":      36,
	"log_w_allowconnect":     30,
	"log_w_disabledel":       40,
	"log_w_captcha_attempts": 22,
	"log_w_report_blocked":   32,
	"log_w_report_unblocked": 32,
	"log_w_commands_off":     26,
	"log_w_commands_on":      26,
	"log_w_fed_joined":       24,
	"log_w_fed_left":         24,
	"log_w_fed_quiet":        38,
	"log_w_quiet":            18,
}
