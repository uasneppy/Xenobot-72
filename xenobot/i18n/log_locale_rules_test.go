//go:build testtools

package i18n

// logLocaleRules are the rows of the posts about rules and the bot: AI decisions, lockdown,
// federations, locks and member requirements.
var logLocaleRules = map[string]int{
	"log_t_spam_decision":     20,
	"log_t_lockdown_lifted":   22,
	"log_t_link_revoked":      22,
	"log_t_fedban":            18,
	"log_t_fedunban":          20,
	"log_t_requirement_fixed": 22,
	"log_t_requirement_pause": 22,
	"log_l_unbanning":         18,
	"log_l_federation":        14,
	"log_w_manual_change":     52,
	"log_w_lock":              22,
	"log_n_ban":               22,
	"log_n_requirement":       30,
}
