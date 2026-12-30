package modules

import (
	"fmt"
	"html"
	"strings"
	"sync/atomic"

	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/metrics"
)

// showsUpStatsFallbackHeading is the heading of the Shows Up section when the developer's language has no text for
// showsup_stats_heading.
const showsUpStatsFallbackHeading = "Gestures:"

// showsUpCount increments an in-process Shows Up counter and mirrors it into the low-cardinality Prometheus metric
// xenobot_showsup_events_total{feature,outcome}.
func showsUpCount(counter *atomic.Int64, feature, outcome string) {
	counter.Add(1)
	metrics.ShowsUpEvents.WithLabelValues(feature, outcome).Inc()
}

// chatShowsUpStatsSection is the Shows Up part of the developer /stats (P39-23): the counters of the translate lane,
// the reminders, the answers in kind, the rituals and (Phase 47) the community greetings (birthdays, milestones and
// welcome-backs), numbers of this replica since its last restart, no text and no ID. Its heading is in the developer's language (showsup_stats_heading), escaped; the labels are English, like every
// other line of /stats. getStats appends it right after the conversation section, whose last line is the follow-ups'.
func chatShowsUpStatsSection(tr *i18n.Translator) string {
	heading := showsUpStatsFallbackHeading
	if tr != nil {
		if text, err := tr.GetString("showsup_stats_heading"); err == nil && strings.TrimSpace(text) != "" {
			heading = strings.TrimSpace(text)
		}
	}
	return "\n    <b>" + html.EscapeString(heading) + "</b>" +
		fmt.Sprintf("\n        translate: done %d, same %d, shed %d, capped %d, failed %d",
			chatTranslateDoneCount.Load(), chatTranslateSameCount.Load(), chatTranslateShedCount.Load(),
			chatTranslateCappedCount.Load(), chatTranslateFailedCount.Load()) +
		fmt.Sprintf("\n        reminders: made %d, sent %d, dropped %d, deferred %d, cancelled %d",
			showsUpRemindMadeCount.Load(), showsUpRemindSentCount.Load(), showsUpRemindDroppedCount.Load(),
			showsUpRemindDeferredCount.Load(), showsUpRemindCancelledCount.Load()) +
		fmt.Sprintf("\n        stickers and GIFs: sent %d, missed %d, dropped %d",
			showsUpBanterSentCount.Load(), showsUpBanterMissedCount.Load(), showsUpBanterDroppedCount.Load()) +
		fmt.Sprintf("\n        rituals: sent %d, silent %d, skipped %d, failed %d",
			showsUpRitualSentCount.Load(), showsUpRitualSilentCount.Load(), showsUpRitualSkippedCount.Load(),
			showsUpRitualFailedCount.Load()) +
		fmt.Sprintf("\n        community: birthdays sent %d, skipped %d, failed %d; milestones sent %d, skipped %d; welcome-backs sent %d, skipped %d",
			showsUpBirthdaySentCount.Load(), showsUpBirthdaySkippedCount.Load(), showsUpBirthdayFailedCount.Load(),
			showsUpMilestoneSentCount.Load(), showsUpMilestoneSkippedCount.Load(),
			showsUpWelcomeBackSentCount.Load(), showsUpWelcomeBackSkippedCount.Load()) +
		chatSummaryStatsSection() +
		chatEmbedStatsSection() +
		chatCaptionStatsSection() +
		chatDaysStatsSection()
}
