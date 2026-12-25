//go:build testtools

package modules

import (
	"context"
	"strings"
	"testing"

	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

// An undo that puts an earlier restriction or a shorter ban back is not posted as a lift.
func TestLogStaffUndoNamesWhatItPutBack(t *testing.T) {
	s := newLogSite(t)
	until := s.now.Unix() + 3600
	for _, c := range []struct {
		name       string
		undone     staffActionKind
		reason     staffReason
		word, lift staffActionKind
		until      bool
	}{
		{"restriction restored", staffKindMute, staffReasonUndoneRestrictionRestored, staffKindMute, staffKindUnmute, true},
		{"ban restored", staffKindBan, staffReasonUndoneBanRestored, staffKindBan, staffKindUnban, true},
		{"mute lifted", staffKindMute, staffReasonUndoneUnmuted, staffKindUnmute, staffKindMute, false},
		{"ban lifted", staffKindBan, staffReasonUndoneUnbanned, staffKindUnban, staffKindBan, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			before := len(logPostsTo(s.client, s.channel))
			card := &staffActionCard{Kind: staffKindUndo, UndoKind: c.undone, Issuer: 5, Target: 7}
			postStaffUndoLog(context.Background(), s.bot, card, &models.StaffAction{IssuerUserID: 6}, until,
				staffGroupResult{Link: models.StaffGroupLink{GroupChatID: s.chat.Id}, Reason: c.reason})
			posts := logPostsTo(s.client, s.channel)[before:]
			if len(posts) != 1 {
				t.Fatalf("posts = %q", posts)
			}
			tr := staffChatTranslator(s.chat.Id)
			action := "• " + logWord(tr, "log_l_action", nil) + ":</b> " + staffActionName(tr, c.word) + "\n"
			hasUntil := strings.Contains(posts[0], logWord(tr, "log_l_until", nil)+":")
			if !strings.Contains(posts[0], action) || hasUntil != c.until {
				t.Errorf("post lacks %q, or its end date is wrong:\n%s", action, posts[0])
			}
		})
	}
}
