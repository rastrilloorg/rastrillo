CREATE TABLE IF NOT EXISTS ratelimit_hits (
  bucket  TEXT NOT NULL,
  at      TEXT NOT NULL,
  attempt TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS ratelimit_hits_bucket_at
  ON ratelimit_hits (bucket, at);
