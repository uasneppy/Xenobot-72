//go:build testtools

package modules

import (
	"testing"
)

func TestSettingsAuditSwitchPages(t *testing.T) {
	e := newAuditEnv(t)
	e.run(t, "🧩 Captcha", []auditPress{
		{"mode", []string{"a", "st", "p", "c", "t", "m", "v", "text"}, []string{auditLine("Mode", "Math", "Text")}, true},
		{"time", []string{"a", "st", "p", "c", "t", "t", "v", "3"}, []string{auditLine("Time limit", "2 min", "3 min")}, true},
		{"action", []string{"a", "st", "p", "c", "t", "f", "v", "ban"}, []string{auditLine("If not solved", "Kick", "Ban")}, true},
		{"on", []string{"a", "tg", "p", "c", "t", "e", "v", "1"}, []string{auditLine("Captcha", "Off", "On")}, true},
	})
	e.run(t, "🌊 Antiflood", []auditPress{
		{"limit", []string{"a", "st", "p", "f", "t", "l", "v", "8"}, []string{auditLine("Message limit", "Off", "8")}, true},
		{"timed", []string{"a", "ft", "k", "m", "v", "21600"}, []string{"<b>• Action:</b> "}, true},
		{"delete", []string{"a", "tg", "p", "f", "t", "d", "v", "1"}, []string{auditLine("Delete flood messages", "Off", "On")}, true},
	})
}

func TestSettingsAuditValuePages(t *testing.T) {
	e := newAuditEnv(t)
	e.run(t, "🚩 Warnings", []auditPress{
		{"limit", []string{"a", "st", "p", "n", "t", "l", "v", "4"}, []string{auditLine("Warn limit", "3", "4")}, true},
		{"action", []string{"a", "st", "p", "n", "t", "m", "v", "ban"}, []string{auditLine("Action at the limit", "Mute", "Ban")}, true},
		{"expiry", []string{"a", "nx", "v", "7"}, []string{auditLine("Warn expiry", "Off", "1 week(s)")}, true},
	})
	e.run(t, "🔒 Lockdown", []auditPress{
		{"switch", []string{"a", "tg", "p", "l", "t", "j", "v", "0"},
			[]string{auditLine("Join surge", "On · 15 joins in 60 seconds", "Off · 15 joins in 60 seconds")}, true},
		{"threshold", []string{"a", "st", "p", "l", "t", "f", "v", "40"}, []string{"<b>• Flood:</b> "}, true},
	})
	e.run(t, "🪜 Escalation", []auditPress{
		{"on", []string{"a", "je", "v", "1"},
			[]string{auditLine("Escalation", "Off", "On"), auditLine("Step 1", "none", "Timed mute, 1 hour(s)")}, true},
		{"forget", []string{"a", "jf", "v", "7"}, []string{auditLine("A member&#39;s offences are forgotten after", "30 day(s)", "1 week(s)")}, true},
		{"remove", []string{"a", "jr", "t", "3"}, []string{auditLine("Step 3", "Ban", "none")}, false},
	})
	e.run(t, "🔐 Locks", []auditPress{
		{"lock", []string{"a", "tg", "p", "k", "t", "sk", "v", "1"}, []string{auditLine("Stickers", "Unlocked", "Locked")}, true},
	})
	e.run(t, "🕒 Timezone", []auditPress{
		{"zone", []string{"a", "st", "p", "z", "t", "z", "v", "tb"}, []string{auditLine("Zone", "Europe/Kyiv", "Asia/Tbilisi")}, true},
	})
	// Last: the post about a new language is framed in it.
	e.run(t, "🌐 Idioma", []auditPress{
		{"language", []string{"a", "st", "p", "u", "t", "l", "v", "es"}, []string{"<b>• Group language:</b> English → Español\n"}, true},
	})
}

func TestSettingsAuditMorePages(t *testing.T) {
	e := newAuditEnv(t)
	e.run(t, "🎭 Anonymous admins", []auditPress{
		{"anon", []string{"a", "tg", "p", "y", "t", "m", "v", "1"}, []string{auditLine("AnonAdmin mode", "Off", "On")}, true},
	})
	e.run(t, "🔘 Switches", []auditPress{
		{"reports", []string{"a", "tg", "p", "t", "t", "r", "v", "0"}, []string{auditLine("Reports", "On", "Off")}, true},
		{"ping", []string{"a", "st", "p", "t", "t", "n", "v", "3"}, []string{auditLine("Reports before admins are mentioned", "1", "3")}, true},
		{"approve", []string{"a", "tg", "p", "t", "t", "j", "v", "1"}, []string{auditLine("Auto-approve joins", "Off", "On")}, true},
	})
	e.run(t, "⚖️ Defaults", []auditPress{
		{"ban", []string{"a", "mt", "k", "b", "v", "3600"}, []string{"→ 1 hour(s)\n"}, true},
		{"reason", []string{"a", "mr", "v", "1"}, []string{auditLine("Reason required", "Off", "On")}, true},
	})
	e.run(t, "🌱 Newcomers", []auditPress{
		{"links", []string{"a", "tg", "p", "nc", "t", "l", "v", "1"}, []string{auditLine("Links", "Off", "On")}, true},
		{"repeat", []string{"a", "st", "p", "nc", "t", "p", "v", "1"}, []string{auditLine("Same message", "Off", "Delete")}, true},
		{"reaction", []string{"a", "tg", "p", "nc", "t", "r", "v", "1"}, []string{auditLine("Reaction spam", "Off", "On")}, true},
	})
	e.run(t, "🎛 Advanced", []auditPress{
		{"set", []string{"a", "as", "t", "jsw", "v", "120"}, []string{auditLine("Join surge window", "60 s", "120 s")}, true},
		{"reset", []string{"a", "ar", "t", "jsw"}, []string{auditLine("Join surge window", "120 s", "60 s")}, true},
	})
}
