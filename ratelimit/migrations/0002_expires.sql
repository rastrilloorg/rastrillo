-- Each count records when its own window ends, so a limiter's Sweep
-- deletes only counts that no longer count anywhere, never a longer
-- window's. Counts from before this column have none; Sweep deletes
-- them by the sweeping limiter's window, as it did before.
ALTER TABLE ratelimit_hits ADD COLUMN expires TEXT;

CREATE INDEX IF NOT EXISTS ratelimit_hits_expires
  ON ratelimit_hits (expires);
