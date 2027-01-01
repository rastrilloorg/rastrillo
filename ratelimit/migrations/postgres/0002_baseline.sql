-- Everything SQLite's migrations have made by 0002, compared byte for byte.
-- The id is what SQLite has as rowid.
CREATE TABLE rastrillo_ratelimit_hits (
  id      BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  bucket  TEXT COLLATE "C" NOT NULL,
  at      TEXT COLLATE "C" NOT NULL,
  attempt TEXT COLLATE "C" NOT NULL,
  expires TEXT COLLATE "C"
);
CREATE INDEX rastrillo_ratelimit_hits_bucket_at
  ON rastrillo_ratelimit_hits (bucket, at);
CREATE INDEX rastrillo_ratelimit_hits_expires
  ON rastrillo_ratelimit_hits (expires);
