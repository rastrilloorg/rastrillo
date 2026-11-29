-- The account's plan and when it last lapsed, as the last applied
-- snapshot named them. Empty and 0 mean no plan named and never lapsed.
ALTER TABLE roster_state ADD COLUMN plan TEXT NOT NULL DEFAULT '';
ALTER TABLE roster_state ADD COLUMN lapsed_at INTEGER NOT NULL DEFAULT 0;
