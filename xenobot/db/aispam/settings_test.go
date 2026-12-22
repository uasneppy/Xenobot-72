//go:build testtools

package aispam

import (
	"context"
	"testing"

	"github.com/vmihailenco/msgpack/v5"

	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

// A value an older build cached has no DeleteImages field and reads as off.
func TestCachedSettingsWithoutPictures(t *testing.T) {
	old, err := msgpack.Marshal(struct {
		ChatID  int64
		Enabled bool
	}{1, true})
	if err != nil {
		t.Fatal(err)
	}
	var got models.AISpamSettings
	if err := msgpack.Unmarshal(old, &got); err != nil || !got.Enabled || got.DeleteImages {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestSetDeleteImagesKeepsTheFilterSwitch(t *testing.T) {
	ctx := context.Background()
	const chatID = int64(-1009918005201)
	if err := SetAISpamEnabled(chatID, true); err != nil {
		t.Fatal(err)
	}
	if err := SetDeleteImages(ctx, chatID, true); err != nil {
		t.Fatal(err)
	}
	if err := SetAISpamEnabled(chatID, false); err != nil {
		t.Fatal(err)
	}
	s, err := LoadSettings(ctx, chatID)
	if err != nil || s.Enabled || !s.DeleteImages {
		t.Fatalf("got %+v, %v", s, err)
	}
}
