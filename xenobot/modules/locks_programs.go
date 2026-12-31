package modules

import (
	"slices"
	"strings"
	"unicode"

	"github.com/PaulSonOfLars/gotgbot/v2"
)

// The programs lock: a file that runs or installs something. It is judged by the sender's file name
// and MIME type alone, never by the content, so archives stay.

// lockProgramExtensions are the last extensions of programs, installers and scripts.
var lockProgramExtensions = strings.Fields("exe scr bat cmd com pif cpl msi msix msp appx ps1 psm1 vbs vbe js jse " +
	"wsf wsh hta lnk reg jar apk apks xapk apkm dmg pkg deb rpm appimage ipa")

// lockProgramTypes are the MIME types of programs.
var lockProgramTypes = []string{
	"application/vnd.android.package-archive", "application/x-msdownload", "application/x-msdos-program",
	"application/x-ms-installer", "application/x-msi",
}

// lockPrograms reports a message that carries a program as a file, also in a poll or a rich message.
func lockPrograms(msg *gotgbot.Message) bool {
	if msg.Document != nil && isProgramFile(*msg.Document) {
		return true
	}
	if slices.ContainsFunc(moderationPollMedia(msg.Poll), func(m *gotgbot.PollMedia) bool {
		return m.Document != nil && isProgramFile(*m.Document)
	}) {
		return true
	}
	return slices.ContainsFunc(moderationRichOf(msg).documents, isProgramFile)
}

// isProgramFile reports a document with a program's extension or MIME type. Control and invisible
// characters, which a sender puts in a name to disguise it, are removed before the name is read, and
// so are trailing dots and spaces, which Windows drops when it saves a file.
func isProgramFile(doc gotgbot.Document) bool {
	mimeType, _, _ := strings.Cut(doc.MimeType, ";")
	if slices.Contains(lockProgramTypes, strings.ToLower(strings.TrimSpace(mimeType))) {
		return true
	}
	name := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Bidi_Control, r) {
			return -1
		}
		return r
	}, doc.FileName)
	name = strings.TrimRightFunc(name, func(r rune) bool { return r == '.' || unicode.IsSpace(r) })
	dot := strings.LastIndexByte(name, '.')
	return dot >= 0 && slices.Contains(lockProgramExtensions, strings.ToLower(name[dot+1:]))
}
