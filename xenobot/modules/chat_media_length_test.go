//go:build testtools

package modules

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
)

func chatTestWAV(seconds int) []byte {
	b := []byte("RIFF\x00\x00\x00\x00WAVEfmt ")
	b = binary.LittleEndian.AppendUint32(b, 16)
	for _, v := range []uint16{1, 1} {
		b = binary.LittleEndian.AppendUint16(b, v)
	}
	b = binary.LittleEndian.AppendUint32(b, 8000)
	b = binary.LittleEndian.AppendUint32(b, 1<<30) // a byte rate that lies
	b = binary.LittleEndian.AppendUint16(b, 1)
	b = binary.LittleEndian.AppendUint16(b, 8)
	b = append(b, "data\x01\x00\x00\x00"...) // and a data size that lies
	return append(b, make([]byte, 8000*seconds)...)
}

func TestChatAudioSeconds(t *testing.T) {
	mp3 := bytes.Repeat(append([]byte{0xFF, 0xFB, 0x90, 0x00}, make([]byte, 413)...), 100) // 128 kbit/s, 44.1 kHz
	adts := bytes.Repeat(append([]byte{0xFF, 0xF1, 0x50, 0x80, 0x02, 0x00, 0x00}, make([]byte, 9)...), 100)
	flac := append([]byte("fLaC\x80\x00\x00\x22"), make([]byte, 10)...)
	flac = append(flac, 0x0A, 0xC4, 0x42, 0xF0, 0x00, 0x06, 0xBA, 0xA8, 0, 0, 0, 0) // 44100 Hz, 441000 samples
	mvhd := append([]byte("\x00\x00\x00\x18ftypM4A \x00\x00\x00\x6cmvhd"), make([]byte, 12)...)
	mvhd = append(mvhd, 0, 0, 0x03, 0xE8, 0, 0, 0x4E, 0x20) // 1000 a second, 20000
	mvhd = append(mvhd, make([]byte, 80)...)
	vorbis := []byte("OggS\x00\x02\x80\xBB\x00\x00\x00\x00\x00\x00" + strings.Repeat("\x00", 12) + "\x01\x10\x01vorbis\x00\x00\x00\x00\x01\x80\xBB\x00\x00")
	for _, tc := range []struct {
		name string
		data []byte
		want float64
	}{
		{"opus", chatTestOggOf("x", 1000), 20},
		{"vorbis", vorbis, 1},
		{"mp3", mp3, 100 * 1152.0 / 44100},
		{"mp3 behind a tag", append([]byte("ID3\x04\x00\x00\x00\x00\x00\x04abcd"), mp3...), 100 * 1152.0 / 44100},
		{"aac", adts, 100 * 1024.0 / 44100},
		{"wav", chatTestWAV(7), 7},
		{"flac", flac, 10},
		{"m4a", mvhd, 20},
	} {
		mime := chatSniffAudio(tc.data)
		got, ok := chatAudioSeconds(mime, tc.data)
		if !ok || math.Abs(got-tc.want) > 0.05 {
			t.Errorf("%s (%s) = %.2f s, known %v; want %.2f", tc.name, mime, got, ok, tc.want)
		}
	}
	for name, data := range map[string][]byte{
		"an empty ogg": []byte("OggS\x00\x02"), "a tag alone": []byte("ID3\x04\x00\x00\x00\x00\x00\x00"),
		"noise": append([]byte("ID3\x04\x00\x00\x00\x00\x00\x00"), bytes.Repeat([]byte("noise"), 100)...),
		"aiff":  []byte("FORM\x00\x00\x00\x00AIFFCOMM"),
	} {
		if got, ok := chatAudioSeconds(chatSniffAudio(data), data); ok {
			t.Errorf("%s has a known length of %.2f s", name, got)
		}
	}
}

func chatTestPDF(pages int, compressed bool) []byte {
	var objects strings.Builder
	fmt.Fprintf(&objects, "<</Type/Pages/Kids[2 0 R]/Count %d>>\n", pages)
	for range pages {
		objects.WriteString("<</Type /Page /Parent 1 0 R>>\n")
	}
	// Bookmarks have a count that says nothing about pages.
	const outline = "<</Type/Outlines/First 9 0 R/Count 400>>\n"
	if !compressed {
		return []byte("%PDF-1.4\n" + outline + objects.String())
	}
	var packed bytes.Buffer
	w := zlib.NewWriter(&packed)
	_, _ = w.Write([]byte(objects.String()))
	_ = w.Close()
	return []byte("%PDF-1.5\n" + outline + "<</Type/ObjStm/N 9/First 40/Filter/FlateDecode/DecodeParms<</Columns 4>>/Length 99>>\r\nstream\r\n" + packed.String() + "\nendstream\n")
}

func TestChatPDFPages(t *testing.T) {
	for _, compressed := range []bool{false, true} {
		for _, pages := range []int{8, 12, 500} {
			if got := chatPDFPages(chatTestPDF(pages, compressed)); got != pages {
				t.Errorf("compressed %v: %d pages counted, want %d", compressed, got, pages)
			}
		}
	}
	if got := chatPDFPages([]byte("%PDF-1.7\nnothing to see")); got != 0 {
		t.Errorf("a file with no page has %d", got)
	}
}

// P09-2: what reaches a provider is bounded by its real length, not by what the sender's client said.
func TestChatDownloadRefusesLongMedia(t *testing.T) {
	env := newChatInspectEnv(t)
	for name, tc := range map[string]struct {
		kind chatMediaKind
		data []byte
		want int
	}{
		"a short clip":   {chatMediaAudio, chatTestOggOf("s", 1000), 1},
		"a long clip":    {chatMediaAudio, chatTestOggOf("l", 20000), 0},
		"unknown length": {chatMediaAudio, []byte("OggS\x00\x02 no packets"), 0},
		"a short PDF":    {chatMediaPDF, chatTestPDF(chatMaxPDFPages, true), 1},
		"a long PDF":     {chatMediaPDF, chatTestPDF(chatMaxPDFPages+1, true), 0},
		"a hidden PDF":   {chatMediaPDF, []byte("%PDF-1.7\n/Encrypt"), 0},
	} {
		env.files["files/doc"] = tc.data
		got := chatDownloadMedia(t.Context(), env.bot, env.chatID, 7, chatconv.ProviderGoogle, []chatMediaRef{{FileID: "doc", Kind: tc.kind, Audio: chatAudioFile}})
		if len(got.Attachments) != tc.want {
			t.Errorf("%s: %d attachments, want %d", name, len(got.Attachments), tc.want)
		}
	}
}
