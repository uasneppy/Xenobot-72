package main

import (
	"maps"
	"os"
	"path/filepath"
	"testing"
)

func TestParseCommands_MultiCommand(t *testing.T) {
	tmpDir := t.TempDir()

	goFile := filepath.Join(tmpDir, "blacklists.go")
	content := `package modules

var blacklistsModule = moduleStruct{moduleName: "blacklists"}

func LoadBlacklists(dispatcher) {
	helpers.MultiCommand(dispatcher, []string{"remallbl", "rmallbl"}, blacklistsModule.rmAllBlacklists)
}
`
	if err := os.WriteFile(goFile, []byte(content), 0644); err != nil {
		t.Fatalf("Failed to write temp file: %v", err)
	}

	commands, err := parseCommands(tmpDir)
	if err != nil {
		t.Fatalf("parseCommands returned error: %v", err)
	}

	if len(commands) < 2 {
		t.Fatalf("Expected at least 2 commands (remallbl, rmallbl), got %d", len(commands))
	}

	foundCmds := make(map[string]bool)
	for _, cmd := range commands {
		foundCmds[cmd.Name] = true
		if cmd.Module != "blacklists" {
			t.Errorf("Expected module 'blacklists', got '%s' for command '%s'", cmd.Module, cmd.Name)
		}
	}

	if !foundCmds["remallbl"] {
		t.Error("Expected command 'remallbl' not found")
	}
	if !foundCmds["rmallbl"] {
		t.Error("Expected command 'rmallbl' not found")
	}
}

func TestParseCommands_BotCommandShim(t *testing.T) {
	tmpDir := t.TempDir()

	goFile := filepath.Join(tmpDir, "rules.go")
	content := `package modules

var rulesModule = moduleStruct{moduleName: "Rules"}

func LoadRules(dispatcher) {
	dispatcher.AddHandler(helpers.NewBotCommand("rules", rulesModule.sendRules))
	helpers.AddCmdToDisableable("rules")
	dispatcher.AddHandler(helpers.NewBotCommand("ping", func(b *gotgbot.Bot, ctx *ext.Context) error { return nil }))
	dispatcher.AddHandler(handlers.NewCommand("legacy", rulesModule.legacy))
}
`
	if err := os.WriteFile(goFile, []byte(content), 0644); err != nil {
		t.Fatalf("Failed to write temp file: %v", err)
	}

	commands, err := parseCommands(tmpDir)
	if err != nil {
		t.Fatalf("parseCommands returned error: %v", err)
	}

	found := make(map[string]Command)
	for _, cmd := range commands {
		found[cmd.Name] = cmd
	}
	rules, ok := found["rules"]
	if !ok {
		t.Fatalf("command 'rules' registered through the shim was not found: %+v", commands)
	}
	if rules.Module != "rules" || rules.Handler != "sendRules" || !rules.Disableable {
		t.Errorf("rules = %+v, want module rules, handler sendRules, disableable", rules)
	}
	if ping, ok := found["ping"]; !ok || ping.Handler != "anonymous" {
		t.Errorf("ping = %+v (found %v), want the func form found as anonymous", ping, ok)
	}
	if _, ok := found["legacy"]; ok {
		t.Error("a registration that bypasses the shim must not be listed: the guard test rejects it")
	}
}

// A wrapped command says it is disableable in its descriptor, whatever comes before the field.
func TestParseCommands_DescriptorDisableable(t *testing.T) {
	tmpDir := t.TempDir()
	content := `package modules

var historyModule = moduleStruct{moduleName: "History"}

var historyDesc = helpers.CommandDescriptor{
	Name: "history",
	RequiredChecks: []helpers.CheckFunc{
		helpers.CheckDisabled("history"),
	},
	Disableable: true,
}

var whyDesc = helpers.CommandDescriptor{Name: "why"}

var (
	judgeDesc = helpers.CommandDescriptor{
		Name:        "judge",
		Disableable: true,
	}
)

func LoadHistory(dispatcher) {
	helpers.WrapCommand(dispatcher, historyDesc, historyModule.history)
	helpers.WrapCommand(dispatcher, whyDesc, historyModule.why)
	helpers.WrapCommand(dispatcher, judgeDesc, historyModule.judge)
}
`
	if err := os.WriteFile(filepath.Join(tmpDir, "history.go"), []byte(content), 0644); err != nil {
		t.Fatalf("Failed to write temp file: %v", err)
	}
	commands, err := parseCommands(tmpDir)
	if err != nil {
		t.Fatalf("parseCommands returned error: %v", err)
	}
	got := map[string]bool{}
	for _, cmd := range commands {
		got[cmd.Name] = cmd.Disableable
	}
	want := map[string]bool{"history": true, "why": false, "judge": true}
	if !maps.Equal(got, want) {
		t.Errorf("disableable = %v, want %v", got, want)
	}
}

func TestParseMessageWatchers_Basic(t *testing.T) {
	tmpDir := t.TempDir()

	goFile := filepath.Join(tmpDir, "antispam.go")
	content := `package modules

var antispamModule = moduleStruct{moduleName: "antispam"}

func LoadAntispam(dispatcher) {
	dispatcher.AddHandlerToGroup(handlers.NewMessage(anyFilter, antispamModule.checkSpam), 5)
}
`
	if err := os.WriteFile(goFile, []byte(content), 0644); err != nil {
		t.Fatalf("Failed to write temp file: %v", err)
	}

	watchers, err := parseMessageWatchers(tmpDir)
	if err != nil {
		t.Fatalf("parseMessageWatchers returned error: %v", err)
	}

	if len(watchers) != 1 {
		t.Fatalf("Expected 1 watcher, got %d", len(watchers))
	}

	w := watchers[0]
	if w.Handler != "checkSpam" {
		t.Errorf("Expected handler 'checkSpam', got '%s'", w.Handler)
	}
	if w.Module != "antispam" {
		t.Errorf("Expected module 'antispam', got '%s'", w.Module)
	}
	if w.HandlerGroup != 5 {
		t.Errorf("Expected handler group 5, got %d", w.HandlerGroup)
	}
}
