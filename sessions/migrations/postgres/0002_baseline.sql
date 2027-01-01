-- Everything SQLite's migrations have made by 0002. "C" compares byte for
-- byte, as SQLite does, which has neither of the last two indexes. That of
-- subjects is a hash, since the other kind refuses a long one.
CREATE TABLE rastrillo_sessions (
  token_hash  TEXT COLLATE "C" NOT NULL PRIMARY KEY,
  subject     TEXT COLLATE "C" NOT NULL,
  method      TEXT COLLATE "C" NOT NULL DEFAULT '',
  auth_time   TEXT COLLATE "C" NOT NULL DEFAULT '',
  created_at  TEXT COLLATE "C" NOT NULL,
  expires_at  TEXT COLLATE "C" NOT NULL,
  parent_hash TEXT COLLATE "C" NOT NULL DEFAULT ''
);
CREATE INDEX rastrillo_sessions_parent ON rastrillo_sessions (parent_hash);
CREATE INDEX rastrillo_sessions_subject
  ON rastrillo_sessions USING hash (subject);
CREATE INDEX rastrillo_sessions_expires ON rastrillo_sessions (expires_at);
