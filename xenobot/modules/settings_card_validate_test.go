//go:build testtools

package modules

import (
	"testing"
)

// TestSettingsCardFieldsValidatedInStepOne holds SET-01: the Lift Yes (ly), the Unlink Yes
// (uy), the Access Yes (ay), the Staff Group Link pick (lk) and the Staff Group panel pager
// (pg) refuse a missing or malformed field of their own in step 1, as an invalid request with
// no getChatMember, no getChat and no edit.
func TestSettingsCardFieldsValidatedInStepOne(t *testing.T) {
	const menuMsgID = 6611
	env := newSettingsEnv(t)

	forged := []struct {
		name   string
		fields []string
	}{
		{name: "ly without r", fields: []string{"a", "ly", "e", "99999999"}},
		{name: "ly with r=abc", fields: []string{"a", "ly", "e", "99999999", "r", "abc"}},
		{name: "ly with r=0", fields: []string{"a", "ly", "e", "99999999", "r", "0"}},
		{name: "ly with e=x", fields: []string{"a", "ly", "e", "x", "r", "5"}},
		{name: "ly without e", fields: []string{"a", "ly", "r", "5"}},
		{name: "uy with l=0", fields: []string{"a", "uy", "e", "99999999", "l", "0"}},
		{name: "uy with l=-1", fields: []string{"a", "uy", "e", "99999999", "l", "-1"}},
		{name: "uy with e=x", fields: []string{"a", "uy", "e", "x", "l", "5"}},
		{name: "uy without l", fields: []string{"a", "uy", "e", "99999999"}},
		{name: "ay with e=x", fields: []string{"a", "ay", "e", "x"}},
		{name: "ay without e", fields: []string{"a", "ay"}},
		{name: "ay with e=0", fields: []string{"a", "ay", "e", "0"}},
		{name: "lk with an empty s", fields: []string{"a", "lk", "s", ""}},
		{name: "lk with s=0", fields: []string{"a", "lk", "s", "0"}},
		{name: "lk with s=abc", fields: []string{"a", "lk", "s", "abc"}},
		{name: "lk with an 11-digit s", fields: []string{"a", "lk", "s", "12345678901"}},
		{name: "pg with v=zz", fields: []string{"a", "pg", "v", "zz"}},
		{name: "pg without v", fields: []string{"a", "pg"}},
		{name: "pg with a 4-digit v", fields: []string{"a", "pg", "v", "1000"}},
	}
	for _, tc := range forged {
		t.Run(tc.name, func(t *testing.T) {
			data := encodeCallbackData(settingsCallbackNamespace, env.groupFields(env.admin, tc.fields...))
			if data == "" {
				t.Fatalf("forged press %v did not encode", tc.fields)
			}
			before := settingsMenuMarkOf(env)
			env.pressRaw(env.chat, env.admin, menuMsgID, data)
			settingsMenuWantRefused(t, env, before, "common_callback_invalid_request", true)
		})
	}

	t.Run("lk without s and pg with a page still reach the pipeline", func(t *testing.T) {
		for _, fields := range [][]string{{"a", "lk"}, {"a", "pg", "v", "2"}} {
			data := encodeCallbackData(settingsCallbackNamespace, env.groupFields(env.admin, fields...))
			before := settingsMenuMarkOf(env)
			env.pressRaw(env.chat, env.admin, menuMsgID, data)
			if after := settingsMenuMarkOf(env); after.members == before.members {
				t.Errorf("press %v made no getChatMember, want the live check of the pipeline", fields)
			}
		}
	})
}
