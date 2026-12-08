-- Phase 47 review fix (WR-03): the time a member's birthday was last saved, in unix seconds. The greeting
-- compares it with the member's forget marker, so a /forgetme (or a seen leave) whose birthday delete failed
-- still holds the greeting back, while a date the member saved again afterwards is greeted. It is a
-- moment of saving and says nothing about the member's age. A row written before this column reads 0, which
-- the greeting treats as "any forget marker counts".

ALTER TABLE chat_member_birthdays
    ADD COLUMN IF NOT EXISTS set_unix BIGINT NOT NULL DEFAULT 0;
