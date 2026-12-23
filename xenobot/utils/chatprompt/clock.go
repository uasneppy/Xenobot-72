package chatprompt

import "time"

// ClockLine is the group's day, date and time now as the first section of a user text, or "" for a zero time. It
// changes with every message, so it belongs after everything a provider caches. now is in the group's zone.
func ClockLine(now time.Time) string {
	if now.IsZero() {
		return ""
	}
	zone := "UTC"
	if _, offset := now.Zone(); offset != 0 {
		zone += now.Format("-07:00")
	}
	return "[Now: " + now.Format("Monday, 2 January 2006, 15:04") + " (" + zone + ") in this group. " +
		"Mention the date or the time only when it matters to the answer.]\n\n"
}
