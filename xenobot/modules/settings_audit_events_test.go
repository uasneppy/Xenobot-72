//go:build testtools

package modules

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/backup"
	"github.com/uasneppy/Xenobot-72/xenobot/db/lang"
	"github.com/uasneppy/Xenobot-72/xenobot/db/logchannels"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/warns"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/ratelimit"
)

func TestSettingsAuditBackupPosts(t *testing.T) {
	defer raidPosts.wait()
	ctx := context.Background()
	e := newAuditEnv(t)
	LoadBackup(e.dispatcher)
	cleanupBackupPageChat(t, e.chat.Id)
	// The cleanup drops the chat's row and with it the language.
	if err := lang.ChangeGroupLanguage(e.chat.Id, "en"); err != nil {
		t.Fatal(err)
	}
	if err := logchannels.Set(e.chat.Id, e.chat.Title, e.channel); err != nil {
		t.Fatal(err)
	}
	allMask := settingsBackupFormatMask(settingsBackupAllMask)
	modules := []string{"rules", "warns"}
	t.Cleanup(func() { db.DB.Where("chat_id = ?", e.chat.Id).Delete(&models.WarnSettings{}) })

	t.Run("export on the page", func(t *testing.T) {
		defer raidPosts.wait()
		e.t = t
		post := e.onePost(t, func() { e.press("a", "be", "m", allMask) })
		wantIn(t, post, "💾 Backup\n", "Backup exported", "<b>• Modules:</b> all\n")
	})
	t.Run("import on the page", func(t *testing.T) {
		defer raidPosts.wait()
		e.t = t
		bkp, err := backup.ExportChatData(e.chat.Id, e.chat.Title, e.owner.Id, modules)
		if err != nil {
			t.Fatal(err)
		}
		token, err := settingsBackupPutImportToken(ctx, settingsBackupImportRecord{
			UserID: e.owner.Id, ChatID: e.chat.Id, Modules: modules, Backup: bkp,
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := lang.ChangeGroupLanguage(e.chat.Id, "uk"); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = lang.ChangeGroupLanguage(e.chat.Id, "en") })
		post := e.onePost(t, func() { e.press("a", "bj", "k", token) })
		wantIn(t, post, "Правила, Попередження\n")
		e.noPost(t, func() { e.press("a", "bj", "k", token) })
	})
	t.Run("export and confirmed reset by command", func(t *testing.T) {
		defer raidPosts.wait()
		e.t = t
		ratelimit.GetBackupRateLimiter().ReleaseExport(e.chat.Id)
		post := e.onePost(t, func() { e.send(e.owner, "/export") })
		wantIn(t, post, "Backup exported", "Owner")
		token, err := storePendingReset(e.chat.Id, []string{"logchannels", "rules"})
		if err != nil {
			t.Fatal(err)
		}
		data := encodeCallbackData("backup", map[string]string{
			"a": backupActionConfirmReset, "c": strconv.FormatInt(e.chat.Id, 10), "t": token,
		})
		// The reset removes the log channel link, and the post still reaches it.
		post = e.onePost(t, func() { e.pressRaw(e.chat, e.owner, e.updateID(), data) })
		wantIn(t, post, "Settings reset", "<b>• Modules:</b> Log Channel, Rules\n")
		if row := logchannels.Get(e.chat.Id); row != nil && row.LogChannelID != 0 {
			t.Fatalf("the reset left the channel: %+v", row)
		}
		if err := logchannels.Set(e.chat.Id, e.chat.Title, e.channel); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("import confirmed by command, then a reset on the page", func(t *testing.T) {
		defer raidPosts.wait()
		e.t = t
		if err := warns.SetWarnLimit(e.chat.Id, 4); err != nil {
			t.Fatal(err)
		}
		bkp, err := backup.ExportChatData(e.chat.Id, e.chat.Title, e.owner.Id, []string{"warns"})
		if err != nil {
			t.Fatal(err)
		}
		// The command imports a parsed file, not the export's structs.
		raw, err := bkp.ToJSON()
		if err != nil {
			t.Fatal(err)
		}
		parsed := &backup.BackupFormat{}
		if err := json.Unmarshal(raw, parsed); err != nil {
			t.Fatal(err)
		}
		token, err := storePendingImport(e.chat.Id, parsed, []string{"warns"})
		if err != nil {
			t.Fatal(err)
		}
		data := encodeCallbackData("backup", map[string]string{
			"a": backupActionConfirmImport, "c": strconv.FormatInt(e.chat.Id, 10), "t": token,
		})
		post := e.onePost(t, func() { e.pressRaw(e.chat, e.owner, e.updateID(), data) })
		wantIn(t, post, "Backup imported", "<b>• Modules:</b> Warnings\n")

		reset, err := settingsBackupPutResetToken(ctx, settingsBackupResetRecord{UserID: e.owner.Id, ChatID: e.chat.Id, Modules: []string{"rules"}})
		if err != nil {
			t.Fatal(err)
		}
		post = e.onePost(t, func() { e.press("a", "bu", "k", reset) })
		wantIn(t, post, "Settings reset", "<b>• Modules:</b> Rules\n")
	})
}

func TestSettingsAuditCopyPostsInTheTargetOnly(t *testing.T) {
	ctx := context.Background()
	e := newAuditEnv(t)
	target := e.addChat()
	e.fake.setMember(target.Id, e.owner.Id, staffFakeMember{Status: "creator"})
	e.fake.setCreator(target.Id, e.owner.Id)
	e.fake.setBotRole(target.Id, staffRoleAdmin)
	targetChannel := uniqueModuleChatID()
	if err := lang.ChangeGroupLanguage(target.Id, "en"); err != nil {
		t.Fatal(err)
	}
	if err := logchannels.Set(target.Id, target.Title, targetChannel); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.DB.Where("chat_id = ?", target.Id).Delete(&models.LogChannel{}) })

	token, err := settingsCopyPutToken(ctx, settingsCopyTokenRecord{UserID: e.owner.Id, SourceChatID: e.chat.Id, TargetChatID: target.Id})
	if err != nil {
		t.Fatal(err)
	}
	e.press("a", "cy", "k", token)

	var posts []string
	for _, sent := range e.fake.sentTo(targetChannel) {
		posts = append(posts, fmt.Sprint(sent.Params["text"]))
	}
	if len(posts) != 1 {
		t.Fatalf("target posts = %q, last answer %v", posts, e.lastAnswer())
	}
	wantIn(t, posts[0], "Settings copied here from another group", "Owner")
	if source := strconv.FormatInt(e.chat.Id, 10); strings.Contains(posts[0], source) {
		t.Errorf("the source group is named: %s", posts[0])
	}
	if own := e.posts(); len(own) != 0 {
		t.Errorf("source posts = %q", own)
	}
}
