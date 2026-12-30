//go:build testtools

package modules

import (
	"strings"
	"sync/atomic"
	"testing"

	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/metrics"
)

// TestShowsUpStats: the developer /stats carries the Shows Up counters (P39-23, and since Phase 47 the community line) under a heading in the developer's
// language, right after the conversation section's follow-up line and before the web captcha's section, numbers only,
// and Shows Up counter increments mirror into Prometheus.
func TestShowsUpStats(t *testing.T) {
	withRealLocales(t)
	counters := []*atomic.Int64{
		&chatTranslateDoneCount, &chatTranslateSameCount, &chatTranslateShedCount, &chatTranslateCappedCount, &chatTranslateFailedCount,
		&showsUpRemindMadeCount, &showsUpRemindSentCount, &showsUpRemindDroppedCount, &showsUpRemindDeferredCount, &showsUpRemindCancelledCount,
		&showsUpBanterSentCount, &showsUpBanterMissedCount, &showsUpBanterDroppedCount,
		&showsUpRitualSentCount, &showsUpRitualSilentCount, &showsUpRitualSkippedCount, &showsUpRitualFailedCount,
		&showsUpBirthdaySentCount, &showsUpBirthdaySkippedCount, &showsUpBirthdayFailedCount,
		&showsUpMilestoneSentCount, &showsUpMilestoneSkippedCount,
		&showsUpWelcomeBackSentCount, &showsUpWelcomeBackSkippedCount,
		&chatSummaryDoneCount, &chatSummarySameCount, &chatSummaryShedCount, &chatSummaryCappedCount, &chatSummaryFailedCount,
		&chatEmbedStoredCount, &chatEmbedDoneCount, &chatEmbedShedCount, &chatEmbedCappedCount, &chatEmbedFailedCount,
		&chatCaptionDoneCount, &chatCaptionSameCount, &chatCaptionShedCount, &chatCaptionCappedCount, &chatCaptionFailedCount,
		&chatDaysNotesCount, &chatDaysClosedCount, &chatDaysFailedCount, &chatDaysShedCount, &chatDaysCappedCount,
	}
	for i, counter := range counters {
		saved := counter.Load()
		counter.Store(int64(101 + i))
		t.Cleanup(func() { counter.Store(saved) })
	}
	const body = "\n        translate: done 101, same 102, shed 103, capped 104, failed 105" +
		"\n        reminders: made 106, sent 107, dropped 108, deferred 109, cancelled 110" +
		"\n        stickers and GIFs: sent 111, missed 112, dropped 113" +
		"\n        rituals: sent 114, silent 115, skipped 116, failed 117" +
		"\n        community: birthdays sent 118, skipped 119, failed 120; milestones sent 121, skipped 122; welcome-backs sent 123, skipped 124" +
		"\n        summary: done 125, same 126, shed 127, capped 128, failed 129" +
		"\n        embed: stored 130, done 131, shed 132, capped 133, failed 134" +
		"\n        captions: done 135, same 136, shed 137, capped 138, failed 139" +
		"\n        days: notes 140, closed 141, failed 142, shed 143, capped 144"

	t.Run("every counter under the heading of the developer's language", func(t *testing.T) {
		for _, code := range []string{"en", "uk"} {
			tr := i18n.MustNewTranslator(code)
			heading, err := tr.GetString("showsup_stats_heading")
			if err != nil || strings.TrimSpace(heading) == "" {
				t.Fatalf("%s: showsup_stats_heading = %q, %v", code, heading, err)
			}
			want := "\n    <b>" + strings.TrimSpace(heading) + "</b>" + body
			if got := chatShowsUpStatsSection(tr); got != want {
				t.Fatalf("%s:\n got %q\nwant %q", code, got, want)
			}
		}
		if got := chatShowsUpStatsSection(nil); got != "\n    <b>"+showsUpStatsFallbackHeading+"</b>"+body {
			t.Fatalf("no translator: %q", got)
		}
	})

	t.Run("the owner's /stats shows it after the follow-ups and before the web captcha", func(t *testing.T) {
		text := ownerStatsText(t)
		section := chatShowsUpStatsSection(i18n.MustNewTranslator("uk"))
		at := strings.Index(text, section)
		if at < 0 || strings.Count(text, section) != 1 {
			t.Fatalf("the /stats text holds the Shows Up section %d times, want once:\n%s", strings.Count(text, section), text)
		}
		if followups := strings.Index(text, "<b>Follow-ups:</b>"); followups < 0 || followups > at {
			t.Fatalf("the Shows Up section is not after the follow-ups line:\n%s", text)
		}
		if web := strings.Index(text, captchaWebStatsSection()); web < at+len(section) {
			t.Fatalf("the web captcha section does not follow the Shows Up section:\n%s", text)
		}
	})

	t.Run("counters mirror into Prometheus metrics", func(t *testing.T) {
		beforeMetric := testutil.ToFloat64(metrics.ShowsUpEvents.WithLabelValues("translate", "done"))
		beforeAtomic := chatTranslateDoneCount.Load()
		showsUpCount(&chatTranslateDoneCount, "translate", "done")
		if got := chatTranslateDoneCount.Load(); got != beforeAtomic+1 {
			t.Fatalf("atomic count = %d, want %d", got, beforeAtomic+1)
		}
		if got := testutil.ToFloat64(metrics.ShowsUpEvents.WithLabelValues("translate", "done")); got != beforeMetric+1 {
			t.Fatalf("Prometheus metric = %v, want %v", got, beforeMetric+1)
		}
	})
}
