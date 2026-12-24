//go:build testtools

package i18n

// logLocaleAdmin holds the rows of the log_ keys of the admin commands (see logLocaleShared).
var logLocaleAdmin = map[string]int{
	"log_t_approved":          24,
	"log_t_unapproved":        24,
	"log_t_purge":             16,
	"log_t_pinned":            16,
	"log_t_unpinned":          16,
	"log_t_unpinned_all":      24,
	"log_t_zombies":           24,
	"log_t_group_title":       20,
	"log_t_group_photo":       20,
	"log_t_group_description": 24,
	"log_t_tell":              20,
	"log_t_reboot":            24,
	"log_t_captcha_clear":     24,
	"log_t_report_closed":     24,
	"log_l_deleted":           12,
	"log_l_notify":            14,
	"log_l_reports":           12,
	"log_l_first_reporter":    14,
	"log_l_topic":             10,
	"log_w_updated":           12,
	"log_w_last_pinned":       40,
}
