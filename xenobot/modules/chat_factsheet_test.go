//go:build testtools

package modules

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2/ext"

	"github.com/uasneppy/Xenobot-72/xenobot/utils/helpers"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/lexguard"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/xenopersona"
)

var factSheetSlashCmdRe = regexp.MustCompile(`(?:^|[\s(\"'«` + "`" + `])(/([a-z][a-z0-9_]*))`)

// TestXenopersonaFactSheetMatchesRegistry verifies that xenopersona's code-owned
// capability fact sheet stays aligned with DefaultHelpRegistry(), helpers.IsBotCommand,
// and lexguard zero-false-positive guarantees across both static language variants.
func TestXenopersonaFactSheetMatchesRegistry(t *testing.T) {
	withRealLocales(t)
	registry := withFreshHelpRegistry(t)
	previousDisable := append([]string(nil), helpers.DisableCmds...)
	t.Cleanup(func() { helpers.DisableCmds = previousDisable })
	dispatcher := ext.NewDispatcher(&ext.DispatcherOpts{MaxRoutines: -1})
	LoadAllModules(dispatcher)
	LoadHelp(dispatcher)

	wantModules := listModulesFrom(registry)
	gotModules := xenopersona.FactSheetModuleNames()
	slices.Sort(gotModules)
	if !slices.Equal(gotModules, wantModules) {
		t.Fatalf("FactSheetModuleNames() = %v, want %v", gotModules, wantModules)
	}
	if len(gotModules) != 32 {
		t.Fatalf("enabled module count = %d, want 32 (%v)", len(gotModules), gotModules)
	}

	sheet := xenopersona.FactSheetText()
	sheetCmds := xenopersona.FactSheetCommands()
	if len(sheetCmds) == 0 {
		t.Fatal("FactSheetCommands() must not be empty")
	}

	sheetSlashSet := make(map[string]struct{})
	for _, m := range factSheetSlashCmdRe.FindAllStringSubmatch(sheet, -1) {
		sheetSlashSet[m[1]] = struct{}{}
	}

	factCmdNames := make(map[string]struct{}, len(sheetCmds))
	for _, raw := range sheetCmds {
		name := strings.TrimPrefix(raw, "/")
		if name == "" || !helpers.IsBotCommand(name) {
			t.Errorf("FactSheetCommands() entry %q is not a registered bot command", raw)
		}
		if _, ok := sheetSlashSet["/"+name]; !ok {
			t.Errorf("FactSheetCommands() entry %q does not appear as a delimited slash token in FactSheetText()", raw)
		}
		factCmdNames[name] = struct{}{}
	}

	for _, tc := range []struct {
		name string
		text string
	}{
		{name: "en", text: xenopersona.StaticSystemText()},
		{name: "uk", text: xenopersona.StaticSystemTextFor("uk")},
	} {
		if res := lexguard.Check(tc.text); res.Blocked {
			t.Errorf("%s StaticSystemText blocked by lexguard: cat=%s tier=%s", tc.name, res.Category, res.Tier)
		}
		for _, m := range factSheetSlashCmdRe.FindAllStringSubmatch(tc.text, -1) {
			cmd := m[2]
			if !helpers.IsBotCommand(cmd) {
				t.Errorf("%s StaticSystemText mentions unregistered slash command /%s (%q)", tc.name, cmd, m[0])
			}
		}
	}

	if res := lexguard.Check(sheet); res.Blocked {
		t.Errorf("FactSheetText() blocked by lexguard: cat=%s tier=%s", res.Category, res.Tier)
	}

	chatOpts := registry.AltHelpOptions["Chat"]
	if len(chatOpts) == 0 {
		t.Fatal("AltHelpOptions[Chat] must not be empty")
	}
	for _, opt := range chatOpts {
		if helpers.IsBotCommand(opt) {
			if _, ok := factCmdNames[opt]; !ok {
				t.Errorf("Chat command %q from AltHelpOptions[Chat] missing from FactSheetCommands()", opt)
			}
		}
	}
	for _, topic := range []string{"conversations", "messagelog", "memories"} {
		if _, ok := sheetSlashSet["/"+topic]; ok {
			t.Errorf("non-command Chat help topic %q must not appear as /%s in FactSheetText()", topic, topic)
		}
	}
}
