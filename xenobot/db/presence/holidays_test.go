//go:build testtools

package presence

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

func TestHolidaySettings(t *testing.T) {
	ctx := context.Background()
	chatID := newChat(t)

	got, err := Get(ctx, chatID)
	if err != nil || got.HolidaysEnabled || got.HolidayCountry != "" || rowCount(t, chatID) != 0 {
		t.Fatalf("defaults = %+v, %v", got, err)
	}
	for _, code := range []string{"", "xx", "UA"} {
		if err := SetHolidayCountry(ctx, chatID, code, 7); !errors.Is(err, ErrInvalidValue) {
			t.Errorf("SetHolidayCountry(%q) = %v", code, err)
		}
	}
	if rowCount(t, chatID) != 0 {
		t.Error("a refused write created a row")
	}
	if err := SetHolidayCountry(ctx, chatID, "ua", 7); err != nil {
		t.Fatal(err)
	}
	if err := SetHolidaysEnabled(ctx, chatID, true, 7); err != nil {
		t.Fatal(err)
	}
	got, err = Get(ctx, chatID)
	if err != nil || !got.HolidaysEnabled || got.HolidayCountry != "ua" {
		t.Fatalf("after the writes = %+v, %v", got, err)
	}
	if err := SetHolidaysEnabled(ctx, chatID, false, 7); err != nil {
		t.Fatal(err)
	}
	got, err = Get(ctx, chatID)
	if err != nil || got.HolidaysEnabled || got.HolidayCountry != "ua" {
		t.Fatalf("off keeps the country = %+v, %v", got, err)
	}
	if normalizeSettings(Settings{HolidayCountry: "xx"}).HolidayCountry != "" {
		t.Error("an unknown stored code must read empty")
	}
	if err := db.DB.Model(&models.ChatPresence{}).Where("chat_id = ?", chatID).Update("holiday_country", "xx").Error; err == nil {
		t.Error("the check must refuse an unknown code")
	}
}

func TestListHolidayChats(t *testing.T) {
	ctx := context.Background()
	ids := []int64{newChat(t), newChat(t), newChat(t), newChat(t)}
	slices.Sort(ids)
	on, noCountry, off, second := ids[0], ids[1], ids[2], ids[3]
	for _, step := range []error{
		SetHolidaysEnabled(ctx, on, true, 1), SetHolidayCountry(ctx, on, "ua", 1),
		SetHolidaysEnabled(ctx, noCountry, true, 1),
		SetHolidayCountry(ctx, off, "pl", 1),
		SetHolidaysEnabled(ctx, second, true, 1), SetHolidayCountry(ctx, second, "br", 1),
	} {
		if step != nil {
			t.Fatal(step)
		}
	}
	if err := db.DB.Model(&models.ChatPresence{}).Where("chat_id = ?", second).Update("ritual_thread_id", 9).Error; err != nil {
		t.Fatal(err)
	}
	got, err := ListHolidayChats(ctx, on-1, 1)
	if err != nil || !slices.Equal(got, []HolidayChat{{ChatID: on, Country: "ua"}}) {
		t.Fatalf("first page = %+v, %v", got, err)
	}
	got, err = ListHolidayChats(ctx, on, 1)
	if err != nil || !slices.Equal(got, []HolidayChat{{ChatID: second, Country: "br", ThreadID: 9}}) {
		t.Fatalf("second page = %+v, %v", got, err)
	}
	if _, err := ListHolidayChats(ctx, on, 0); !errors.Is(err, ErrInvalidValue) {
		t.Errorf("limit 0 = %v", err)
	}
}
