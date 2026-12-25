//go:build testtools

package modules

import (
	"context"
	"runtime"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/uasneppy/Xenobot-72/xenobot/db/backup"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/keyword_matcher"
)

// allocatedBy returns the bytes f allocates.
func allocatedBy(f func()) uint64 {
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	f()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

// A file is judged before it is unfolded, so none costs many times its own size.
func TestImportFilesAreBounded(t *testing.T) {
	const size = 4 * 1024 * 1024
	files := map[string]struct {
		name, data string
		parse      func(name string, data []byte) error
	}{
		"ban list of one row": {"bans.csv", "id\n" + strings.Repeat(",", size), parseBans},
		"ban list of one object": {
			"bans.json", `[{"id":1,"x":[[]` + strings.Repeat(",[]", size/3) + `]}]`, parseBans,
		},
		"ban list with a list as ID": {
			"bans.json", `[{"id":[[]` + strings.Repeat(",[]", size/3) + `],"reason":[[]` + strings.Repeat(",[]", size/3) + `]}]`, parseBans,
		},
		"backup of empty lists": {
			"b.json", `{"version":"1","data":{"rules":[[]` + strings.Repeat(",[]", size/3) + `]}}`,
			func(_ string, data []byte) error { _, err := backup.BackupFormatFromJSON(data); return err },
		},
	}
	for name, file := range files {
		t.Run(name, func(t *testing.T) {
			data := []byte(file.data)
			var err error
			if used := allocatedBy(func() { err = file.parse(file.name, data) }); used > 48<<20 {
				t.Errorf("reading %d bytes allocated %d MB (err %v)", len(data), used>>20, err)
			}
		})
	}
}

// clearImportAttempt ends the pause after userID's last import file.
func clearImportAttempt(userID int64) {
	key := importAttemptKeyOf(userID)
	if client := cache.GetRedisClient(); client != nil {
		client.Del(context.Background(), key)
	}
	if m := cache.GetMarshal(); m != nil {
		_ = m.Delete(context.Background(), key)
	}
}

func parseBans(name string, data []byte) error {
	_, err := parseFedBanFile(name, data)
	return err
}

func TestFedBanJSONFields(t *testing.T) {
	bans, err := parseFedBanFile("b.json", []byte(`[{"user_id":"42","reason":"a"},{"id":7,"reason":5},{"id":1.0},{"id":"x"},{"user_id":null,"id":9},{"id":-3}]`))
	if err != nil {
		t.Fatal(err)
	}
	want := map[int64]string{42: "a", 7: "", 1: ""}
	for _, ban := range bans {
		if reason, ok := want[ban.UserID]; ok && reason == ban.Reason {
			delete(want, ban.UserID)
		}
	}
	if len(want) != 0 {
		t.Errorf("missing %v in %+v", want, bans)
	}
}

func TestBlacklistReasonIsNeverAFormat(t *testing.T) {
	if got := blacklistFillReason("Blacklisted word: '%s'", "boom"); got != "Blacklisted word: 'boom'" {
		t.Errorf("default reason = %q", got)
	}
	hostile := strings.Repeat("%1000000[1]s", 400)
	if got := blacklistFillReason(hostile, "boom"); utf8.RuneCountInString(got) > blacklistReasonMax+4 {
		t.Errorf("reason grew to %d characters", utf8.RuneCountInString(got))
	}
}

func TestKeywordMatcherMemory(t *testing.T) {
	words := make([]string, 400)
	for i := range words {
		words[i] = strings.Repeat(string(rune('а'+i%32)), 1+i/32) + strings.Repeat("я", 80)
	}
	if used := allocatedBy(func() {
		keyword_matcher.GetNamedCache("memory-test").GetOrCreateMatcher(1, words).Matches("hello")
	}); used > 4<<20 {
		t.Errorf("400 words took %d MB", used>>20)
	}
}

// One person's import files are spaced out and only one is read at a time.
func TestTakeImportFile(t *testing.T) {
	withChatRedis(t)
	release, _, ok := takeImportFile(880001)
	if !ok {
		t.Fatal("the first file was refused")
	}
	if _, wait, ok := takeImportFile(880002); ok || wait <= 0 {
		t.Error("a second file was read beside the first")
	}
	release()
	if _, _, ok := takeImportFile(880001); ok {
		t.Error("the same person's next file was not made to wait")
	}
	again, _, ok := takeImportFile(880003)
	if !ok {
		t.Fatal("the slot was not given back")
	}
	again()
}

func TestPendingImportsAreCapped(t *testing.T) {
	pendingMu.Lock()
	saved := pendingImports
	pendingImports = make(map[int64]pendingImportState)
	pendingMu.Unlock()
	t.Cleanup(func() { pendingMu.Lock(); pendingImports = saved; pendingMu.Unlock() })
	for chat := int64(1); chat <= pendingImportsMax+3; chat++ {
		if _, err := storePendingImport(chat, &backup.BackupFormat{}, nil); err != nil {
			t.Fatal(err)
		}
	}
	if len(pendingImports) != pendingImportsMax {
		t.Errorf("%d backups held, want %d", len(pendingImports), pendingImportsMax)
	}
	if _, ok := pendingImports[pendingImportsMax+3]; !ok {
		t.Error("the newest backup was dropped")
	}
}
