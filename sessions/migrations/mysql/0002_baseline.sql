-- Everything SQLite's migrations have made by 0002. The collation compares
-- byte for byte, as SQLite does: with MySQL's own, two people could share
-- a session's subject. SQLite has neither of the last two indexes: without
-- them a server would lock every session to end one person's, or to sweep.
CREATE TABLE rastrillo_sessions (
  token_hash  VARCHAR(64) NOT NULL PRIMARY KEY,
  subject     TEXT        NOT NULL,
  method      TEXT        NOT NULL DEFAULT (''),
  auth_time   VARCHAR(64) NOT NULL DEFAULT '',
  created_at  VARCHAR(64) NOT NULL,
  expires_at  VARCHAR(64) NOT NULL,
  parent_hash VARCHAR(64) NOT NULL DEFAULT '',
  INDEX rastrillo_sessions_parent (parent_hash),
  INDEX rastrillo_sessions_subject (subject(255)),
  INDEX rastrillo_sessions_expires (expires_at)
) ENGINE = InnoDB ROW_FORMAT = DYNAMIC CHARACTER SET utf8mb4
  COLLATE utf8mb4_0900_bin;
