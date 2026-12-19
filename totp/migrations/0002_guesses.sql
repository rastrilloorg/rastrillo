-- Every code guess draws on its account's budget, whichever door it
-- came through. ready_at is when the budget is full again, in Unix
-- milliseconds; no row reads as full.
CREATE TABLE IF NOT EXISTS totp_guesses (
  account  TEXT PRIMARY KEY,
  ready_at INTEGER NOT NULL
);
