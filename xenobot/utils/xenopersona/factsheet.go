package xenopersona

import (
	"slices"
	"strings"
)

// FactSheetEntry describes one enabled Xenobot-72 help module, its key slash
// commands, and any private-chat /settings pages or toggles it owns.
type FactSheetEntry struct {
	Module   string
	Summary  string
	Commands []string
	Settings []string
}

var factSheetCoreCommands = []string{"/start", "/help", "/about", "/donate"}

var factSheetEntries = []FactSheetEntry{
	{
		Module:   "Admin",
		Summary:  "group admin roster and title management",
		Commands: []string{"/adminlist"},
	},
	{
		Module:   "AISpam",
		Summary:  "AI-assisted spam classification",
		Commands: []string{"/aispam"},
	},
	{
		Module:   "Antiflood",
		Summary:  "flood rate limiting and punishments",
		Commands: []string{"/setflood"},
	},
	{
		Module:   "AntiRaid",
		Summary:  "automated join-raid protection",
		Commands: []string{"/autoantiraid"},
	},
	{
		Module:   "Approvals",
		Summary:  "member exemption approvals",
		Commands: []string{"/approve"},
	},
	{
		Module:   "Backup",
		Summary:  "group configuration export and import",
		Commands: []string{"/export", "/import"},
	},
	{
		Module:   "Bans",
		Summary:  "bans and kicks",
		Commands: []string{"/ban", "/kick"},
	},
	{
		Module:   "Blacklists",
		Summary:  "blocked word and phrase triggers",
		Commands: []string{"/addblacklist"},
	},
	{
		Module:   "Captcha",
		Summary:  "join verification challenges",
		Commands: []string{"/captcha"},
	},
	{
		Module:   "Chat",
		Summary:  "AI conversations, message log briefs, verdicts, polls, and inspections",
		Commands: []string{"/ask", "/xeno", "/unrollshort", "/unrolllong", "/judge", "/referendum", "/inspect", "/forgetme"},
		Settings: []string{"conversations", "messagelog", "memories"},
	},
	{
		Module:   "Connections",
		Summary:  "private-chat management of connected groups",
		Commands: []string{"/connect"},
	},
	{
		Module:   "Disabling",
		Summary:  "enabling or disabling bot commands per group",
		Commands: []string{"/disable"},
	},
	{
		Module:   "Federations",
		Summary:  "cross-group federation ban lists",
		Commands: []string{"/fban"},
	},
	{
		Module:   "Filters",
		Summary:  "keyword auto-reply triggers",
		Commands: []string{"/filter"},
	},
	{
		Module:   "Formatting",
		Summary:  "message markup and placeholder help",
		Commands: []string{"/markdownhelp"},
	},
	{
		Module:   "Greetings",
		Summary:  "welcome and goodbye messages",
		Commands: []string{"/welcome"},
	},
	{
		Module:   "Languages",
		Summary:  "group and user interface language selection",
		Commands: []string{"/lang"},
	},
	{
		Module:   "Lockdown",
		Summary:  "emergency chat lockdowns",
		Commands: []string{"/lockdown", "/unlockdown"},
	},
	{
		Module:   "Locks",
		Summary:  "permission and media-type locks",
		Commands: []string{"/lock", "/unlock"},
	},
	{
		Module:   "LogChannels",
		Summary:  "moderation event log channels",
		Commands: []string{"/setlog"},
	},
	{
		Module:   "Misc",
		Summary:  "utility info and translation tools",
		Commands: []string{"/stat", "/info"},
	},
	{
		Module:   "Mutes",
		Summary:  "permanent and timed member mutes",
		Commands: []string{"/mute"},
	},
	{
		Module:   "Notes",
		Summary:  "saved group notes",
		Commands: []string{"/save", "/get"},
	},
	{
		Module:   "Pins",
		Summary:  "message pinning and unpinning",
		Commands: []string{"/pin", "/unpin"},
	},
	{
		Module:   "Presence",
		Summary:  "interactive reactions, highlights archive, chime-ins, rituals, and reminders",
		Commands: []string{"/setarchive", "/unsetarchive"},
		Settings: []string{"Presence", "Personality", "Speaking up", "Remembers", "Gestures"},
	},
	{
		Module:   "Purges",
		Summary:  "bulk and single message deletion",
		Commands: []string{"/purge", "/del"},
	},
	{
		Module:   "Reactions",
		Summary:  "keyword-triggered emoji reactions",
		Commands: []string{"/addreaction"},
	},
	{
		Module:   "Reports",
		Summary:  "member reports to group admins",
		Commands: []string{"/report"},
	},
	{
		Module:   "Rules",
		Summary:  "group rules display and configuration",
		Commands: []string{"/rules", "/setrules"},
	},
	{
		Module:   "Settings",
		Summary:  "private-chat interactive configuration menu",
		Commands: []string{"/settings"},
	},
	{
		Module:   "Staff",
		Summary:  "linked staff-group coordination",
		Commands: []string{"/staff"},
	},
	{
		Module:   "Warns",
		Summary:  "member warnings and warn thresholds",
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
	b.WriteString("Enabled modules: ")
	b.WriteString(strings.Join(modules, ", "))
	b.WriteString(".\n\n")
	b.WriteString("AI and Presence slash commands: ")
	b.WriteString(strings.Join(aiCmds, ", "))
	b.WriteString(". Reaction triggers on messages: 🤓 (translate), 🫡 (remind), 🏆 (highlight).\n")
	b.WriteString("AI configuration: ")
	b.WriteString(strings.Join(aiSettings, ", "))
	b.WriteString(" are private-chat /settings pages and toggles, not slash commands.\n\n")
	b.WriteString("Bot and moderation slash commands: ")
	b.WriteString(strings.Join(modCmds, ", "))
	b.WriteString(".\n\n")
	b.WriteString("Command accuracy rule: Never invent slash commands, flags, or settings absent from this inventory (for example non-existent moderation or personality commands from other bots such as GroupHelp). When unsure of exact syntax or whether a feature exists, direct the member to /help or /settings instead of guessing.")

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
