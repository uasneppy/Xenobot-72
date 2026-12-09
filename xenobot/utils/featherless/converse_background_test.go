package featherless

import "testing"

func TestFeatherlessBackgroundPrefix(t *testing.T) {
	user := func(bg string, images []Image) any {
		return buildConverseBody("m", ConverseRequest{Static: "S", Background: bg, User: "U", MaxTokens: 10, Images: images}).Messages[1].Content
	}
	if got := user("", nil); got != "U" {
		t.Fatalf("empty = %v", got)
	}
	if got := user("  \n", nil); got != "U" {
		t.Fatalf("blank = %v", got)
	}
	if got := user("B", nil); got != "B\n\nU" {
		t.Fatalf("with = %q", got)
	}
	img := []Image{{MIMEType: "image/png", Data: []byte{1}}}
	parts := user("B", img).([]contentPart)
	if len(parts) != 3 || parts[0].Text != "B" || parts[1].Text != "U" {
		t.Fatalf("parts = %+v", parts)
	}
	if blank := user(" ", img).([]contentPart); len(blank) != 2 || blank[0].Text != "U" {
		t.Fatalf("blank parts = %+v", blank)
	}
	if plain := user("", img).([]contentPart); len(plain) != 2 || plain[0].Text != "U" {
		t.Fatalf("plain parts = %+v", plain)
	}
}
