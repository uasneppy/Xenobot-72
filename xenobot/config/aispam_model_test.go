//go:build testtools

package config

import (
	"strings"
	"testing"

	logrustest "github.com/sirupsen/logrus/hooks/test"
)

func TestAISpamModel(t *testing.T) {
	for name, tc := range map[string]struct {
		set, want string
		warns     bool
	}{
		"unset":   {set: "", want: "jev-latest"},
		"pinned":  {set: "jev-1.13.0", want: "jev-1.13.0"},
		"trimmed": {set: " jev-1.13.0 ", want: "jev-1.13.0"},
		"longest": {set: strings.Repeat("m", 64), want: strings.Repeat("m", 64)},
		"long":    {set: strings.Repeat("m", 65), want: "jev-latest", warns: true},
		"symbols": {set: "sk-FAKE/pasted secret", want: "jev-latest", warns: true},
	} {
		t.Run(name, func(t *testing.T) {
			hook := logrustest.NewGlobal()
			defer hook.Reset()
			setRequiredConfigEnv(t)
			t.Setenv("AISPAM_MODEL", tc.set)

			cfg, err := LoadConfig()
			if err != nil {
				t.Fatalf("LoadConfig() error = %v", err)
			}
			if cfg.AISpamModel != tc.want {
				t.Errorf("AISpamModel = %q, want %q", cfg.AISpamModel, tc.want)
			}
			warned := false
			for _, entry := range hook.AllEntries() {
				if strings.Contains(entry.Message, "AISPAM_MODEL") {
					warned = true
					if strings.Contains(entry.Message, tc.set) {
						t.Errorf("the warning carries the rejected value: %q", entry.Message)
					}
				}
			}
			if warned != tc.warns {
				t.Errorf("warned = %v, want %v", warned, tc.warns)
			}
		})
	}
}
