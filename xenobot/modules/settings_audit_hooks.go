package modules

import "github.com/PaulSonOfLars/gotgbot/v2"

// settingsAuditActor is the person behind a press or a typed reply, judged by their live member
// record in the group being configured.
func settingsAuditActor(user gotgbot.User, member gotgbot.MergedChatMember) logActor {
	if member.IsAnonymous {
		return logActor{Anonymous: true}
	}
	return logActorFrom(user)
}

// audit begins the log of a press on the page of key; nil for a page with no audit.
func (p *settingsPress) audit(key string) *settingsAudit {
	return settingsAuditBegin(p.b, p.group, settingsAuditActor(p.query.From, p.member), key)
}

// beginAudit begins the log of a typed reply that is about to write. An editor definition of a page
// with many messages logs as its owner page.
func (r *settingsInputReply) beginAudit() {
	page := r.wait.Page
	if r.def.Key != "" {
		page = r.def.ownerPage()
	}
	r.audit = settingsAuditBegin(r.b, &r.group, settingsAuditActor(*r.user, r.member), page)
}
