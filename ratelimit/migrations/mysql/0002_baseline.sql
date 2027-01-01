-- Everything SQLite's migrations have made by 0002, compared byte for byte.
-- The id is what SQLite has as rowid. A key too long for the column is
-- stored as its SHA-256.
CREATE TABLE rastrillo_ratelimit_hits (
  id      BIGINT       NOT NULL AUTO_INCREMENT PRIMARY KEY,
  bucket  VARCHAR(400) NOT NULL,
  at      VARCHAR(64)  NOT NULL,
  attempt VARCHAR(64)  NOT NULL,
  expires VARCHAR(64),
  INDEX rastrillo_ratelimit_hits_bucket_at (bucket, at),
  INDEX rastrillo_ratelimit_hits_expires (expires)
) ENGINE = InnoDB ROW_FORMAT = DYNAMIC CHARACTER SET utf8mb4
  COLLATE utf8mb4_0900_bin;
