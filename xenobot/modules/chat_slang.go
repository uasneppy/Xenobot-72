package modules

import (
	"context"
	"strings"

	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/lorebook"
	"github.com/uasneppy/Xenobot-72/xenobot/db/slang"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
)

// Group slang (Phase 56): a lore run may also suggest words the group uses in its own way. A suggestion waits
// in chat_slang_proposals for an admin and reaches no prompt; only the Lorebook page reads it.

// chatSlangDeleteWaiting deletes the group's waiting suggestions (the refused terms stay); a variable only so
// a test can make the delete fail. Group slang Off, Lore Off, Message log Off and Conversations Off use it.
var chatSlangDeleteWaiting = slang.DeleteWaiting

// chatSlangWanted reports whether the group's Group slang switch is on; an unreadable setting is off.
func chatSlangWanted(ctx context.Context, chatID int64) bool {
	pres, err := presenceSettingsGet(ctx, chatID)
	return err == nil && pres.LoreEnabled && pres.SlangEnabled
}

// chatSlangPropose filters one run's suggestions and stores what is left. It never fails the run: the lore is
// already written. The repository reads the switches again inside its transaction, skips what is already
// waiting or refused and keeps at most slang.MaxWaiting.
func chatSlangPropose(ctx context.Context, chatID int64, terms []chatprompt.SlangTerm, names []string) {
	book, err := lorebook.GetFresh(ctx, chatID)
	if err != nil {
		log.WithField("chat_id", chatID).Debugf("[Chat] the lorebook could not be read for slang: %s", aiUsageErrClass(err))
		return
	}
	items := chatSlangAccept(terms, names, book.Entries)
	if len(items) == 0 {
		return
	}
	if _, err := slang.Propose(ctx, chatID, items); err != nil {
		log.WithField("chat_id", chatID).Warnf("[Chat] the slang suggestions could not be stored: %s", aiUsageErrClass(err))
	}
}

// chatSlangAccept keeps the suggestions that pass the lore filters on both the term and the meaning and whose
// term is no lorebook title or key. A term with a comma would become two lorebook keys, so it is dropped.
func chatSlangAccept(terms []chatprompt.SlangTerm, names []string, entries []lorebook.Entry) []slang.Item {
	taken := make(map[string]struct{}, len(entries))
	for _, e := range entries {
		taken[slang.Fold(e.Title)] = struct{}{}
		for _, key := range e.Keys {
			taken[slang.Fold(key)] = struct{}{}
		}
	}
	var out []slang.Item
	for _, t := range terms {
		if strings.Contains(t.Term, ",") || !chatLoreAcceptable(t.Term, names) || !chatLoreAcceptable(t.Meaning, names) {
			continue
		}
		if _, dup := taken[slang.Fold(t.Term)]; dup {
			continue
		}
		out = append(out, slang.Item{Term: t.Term, Meaning: t.Meaning})
	}
	return out
}
