package xenopersona

import (
	"slices"
	"strings"
)

// FactSheetEntry describes one enabled Xenobot-72 help module, its key slash
// commands, and any private-chat /settings pages or toggles it owns.
type FactSheetEntry struct {
	Module   string
	Commands []string
	Settings []string
}

var factSheetCoreCommands = []string{"/start", "/help", "/about", "/donate"}

var factSheetEntries = []FactSheetEntry{
	{
		Module:   "Admin",
		Commands: []string{"/adminlist"},
	},
	{
		Module:   "AISpam",
		Commands: []string{"/aispam"},
	},
	{
		Module:   "Antiflood",
		Commands: []string{"/setflood"},
	},
	{
		Module:   "AntiRaid",
		Commands: []string{"/autoantiraid"},
	},
	{
		Module:   "Approvals",
		Commands: []string{"/approve"},
	},
	{
		Module:   "Backup",
		Commands: []string{"/export", "/import"},
	},
	{
		Module:   "Bans",
		Commands: []string{"/ban", "/kick"},
	},
	{
		Module:   "Blacklists",
		Commands: []string{"/addblacklist"},
	},
	{
		Module:   "Captcha",
		Commands: []string{"/captcha"},
	},
	{
		Module:   "Chat",
		Commands: []string{"/ask", "/xeno", "/unrollshort", "/unrolllong", "/judge", "/modlog", "/referendum", "/inspect", "/reboot", "/remember", "/forgetme", "/aiforget", "/memories"},
		Settings: []string{"conversations", "messagelog", "Usage (Access & trust)"},
	},
	{
		Module:   "Connections",
		Commands: []string{"/connect"},
	},
	{
		Module:   "Disabling",
		Commands: []string{"/disable"},
	},
	{
		Module:   "Federations",
		Commands: []string{"/fban"},
	},
	{
		Module:   "Filters",
		Commands: []string{"/filter"},
	},
	{
		Module:   "Formatting",
		Commands: []string{"/markdownhelp"},
	},
	{
		Module:   "Greetings",
		Commands: []string{"/welcome"},
	},
	{
		Module:   "History",
		Commands: []string{"/history", "/why"},
	},
	{
		Module:   "Languages",
		Commands: []string{"/lang"},
	},
	{
		Module:   "Lockdown",
		Commands: []string{"/lockdown", "/unlockdown"},
	},
	{
		Module:   "Locks",
		Commands: []string{"/lock", "/unlock"},
	},
	{
		Module:   "LogChannels",
		Commands: []string{"/setlog"},
	},
	{
		Module:   "Misc",
		Commands: []string{"/stat", "/info"},
	},
	{
		Module:   "Mutes",
		Commands: []string{"/mute"},
	},
	{
		Module:   "Notes",
		Commands: []string{"/save", "/get"},
	},
	{
		Module:   "Pins",
		Commands: []string{"/pin", "/unpin"},
	},
	{
		Module:   "Presence",
		Commands: []string{"/setarchive", "/unsetarchive", "/setritual", "/unsetritual", "/features", "/birthday", "/quiet"},
		Settings: []string{"Presence", "Personality", "Speaking up", "Remembers", "Group slang", "Gestures", "Rituals & Digest", "Holidays", "Community & Birthdays"},
	},
	{
		Module:   "Purges",
		Commands: []string{"/purge", "/del"},
	},
	{
		Module:   "Reactions",
		Commands: []string{"/addreaction"},
	},
	{
		Module:   "Reports",
		Commands: []string{"/report"},
	},
	{
		Module:   "Rules",
		Commands: []string{"/rules", "/setrules"},
	},
	{
		Module:   "Settings",
		Commands: []string{"/settings"},
	},
	{
		Module:   "Staff",
		Commands: []string{"/staff"},
	},
	{
		Module:   "Warns",
		Commands: []string{"/warn"},
	},
}

type factSheetData struct {
	modules  []string
	commands []string
	text     string
}

var compiledFactSheet = buildFactSheet()

func buildFactSheet() factSheetData {
	modules := make([]string, 0, len(factSheetEntries))
	var aiCmds []string
	var modCmds []string
	modCmds = append(modCmds, factSheetCoreCommands...)

	seenCmd := make(map[string]struct{}, 64)
	allCmds := make([]string, 0, 64)
	for _, cmd := range factSheetCoreCommands {
		seenCmd[cmd] = struct{}{}
		allCmds = append(allCmds, cmd)
	}

	var aiSettings []string
	for _, entry := range factSheetEntries {
		modules = append(modules, entry.Module)
		if entry.Module == "Chat" || entry.Module == "Presence" {
			aiCmds = append(aiCmds, entry.Commands...)
			aiSettings = append(aiSettings, entry.Settings...)
		} else {
			modCmds = append(modCmds, entry.Commands...)
		}
		for _, cmd := range entry.Commands {
			if _, ok := seenCmd[cmd]; !ok {
				seenCmd[cmd] = struct{}{}
				allCmds = append(allCmds, cmd)
			}
		}
	}

	slices.Sort(modules)

	var b strings.Builder
	b.WriteString("# Xenobot-72 Capabilities and Commands\n\n")
	b.WriteString("Modules: ")
	b.WriteString(strings.Join(modules, ", "))
	b.WriteString(".\n\n")
	b.WriteString("AI commands: ")
	b.WriteString(strings.Join(aiCmds, ", "))
	b.WriteString(". Reactions: 🤓 translate, 🫡 remind, 🏆 highlight.\n")
	b.WriteString("AI settings: ")
	b.WriteString(strings.Join(aiSettings, ", "))
	b.WriteString(" are in private /settings, not commands.\n\n")
	b.WriteString("Other commands: ")
	b.WriteString(strings.Join(modCmds, ", "))
	b.WriteString(".\n\n")
	b.WriteString("/why tells a member privately what was done and why.\n\n")
	b.WriteString("Days page (owner's switch): daily memory of past days, and group plans.\n\n")
	b.WriteString("Only /remember or \"remember ...\" to you saves a note, only an admin's /quiet or \"be quiet\" silences you; never claim another reply did.\n\n")
	b.WriteString("Command accuracy rule: never invent commands, flags or settings missing here. If unsure, point to /help or /settings.")

	return factSheetData{
		modules:  modules,
		commands: allCmds,
		text:     b.String(),
	}
}

// FactSheetModuleNames returns a sorted copy of all enabled Xenobot-72 help
// modules covered by the static capability fact sheet.
func FactSheetModuleNames() []string {
	return slices.Clone(compiledFactSheet.modules)
}

// FactSheetCommands returns a copy of all verified slash commands listed in
// the static capability fact sheet.
func FactSheetCommands() []string {
	return slices.Clone(compiledFactSheet.commands)
}

// FactSheetText returns the fixed code-owned Xenobot-72 capability, command,
// and settings fact sheet embedded in static system prompts.
func FactSheetText() string {
	return compiledFactSheet.text
}
