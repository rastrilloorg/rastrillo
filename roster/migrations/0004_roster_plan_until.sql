-- When the stored plan stops granting unless a newer snapshot says
-- otherwise, in Unix seconds. 0 means no deadline.
ALTER TABLE roster_state ADD COLUMN plan_until INTEGER NOT NULL DEFAULT 0;
