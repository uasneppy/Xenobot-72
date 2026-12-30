//go:build testtools

package modules

import "testing"

// An answer in the reply tags has already lost everything outside them, so planning words inside the
// tags are part of the answer: the reasoning filter must not delete them.
func TestChatTaggedReplyIsNotFilteredForReasoning(t *testing.T) {
	const text = "Maybe add some salt. I should avoid pepper, though."
	env := newChatEnv(t)
	alice := env.member("Alice")
	env.provider.script(chatAnswerText("<reply>" + text + "</reply>"))
	env.deliver(env.mention(alice, "how is the soup?"))

	sends := env.sends()
	if len(sends) != 1 || sends[0] != text {
		t.Fatalf("sends = %q, want the tagged answer as written", sends)
	}
}
