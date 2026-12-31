# Holiday greetings: design

Approved by the owner on 2026-12-31 ("Build, public memories").

**Why.** A group should be congratulated on its country's holidays by somebody who was there all year, not by a
calendar bot. The owner's example: New Year in Ukraine at 00:00, naming people and what is known about them.

**Goals.** One warm AI-written greeting per holiday, in Xenobot-72's voice and the group's language, naming up to 6
recently active people with something true and specific about each, then everybody else.

**Non-goals.** Tagging anybody, waking phones, per-member countries, moon-dated calendars (India, Indonesia; later).

**Must never happen.** A private member note (`/memories`) in a greeting; somebody named who used `/forgetme`, opted out
or left; illness, loss, money or conflict brought up; congratulations on a day of mourning; the same holiday twice; a
greeting more than 30 minutes late.

## Approaches
1. **On the ritual lane, with our own holiday table (chosen).** Reuses claims, budgets, the word guard and shutdown.
   The text is written up to 10 minutes early and kept in Redis, so it lands on the minute.
2. The `rickar/cal` library: outdated for Ukraine (Christmas on 7 January, Defenders Day on 14 October) and Mondays
   instead of Easter. Rejected.
3. Asking the model which holiday it is: it can invent one. Rejected.

## Behaviour
- Private settings: Presence, Gestures, Rituals & Digest, **Holidays**: a switch (off by default, needs Conversations)
  and a country out of UA PL DE CZ GB US CA FR ES PT BR. `can_change_info`, as the page around it.
- New Year at 00:00 in the group's timezone; every other holiday at 09:00. Silent, link previews off, to the ritual topic.
- Sources: the message log of the last 7 days, daily memory points marked fit to be said in front of everybody (30
  days; a year for New Year), group lore. Each only while its own switch is on. With little of it: a short warm
  greeting without personal details.
- Not in a Staff Group, during `/quiet` or a lockdown. Quiet chats are greeted too.
- Festive days only. Days of mourning and remembrance are not in the table.
- The two settings travel in the presence backup.
