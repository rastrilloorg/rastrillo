CREATE TABLE rastrillo_outbox (
  id          INTEGER PRIMARY KEY AUTOINCREMENT,
  kind        TEXT NOT NULL,
  key         TEXT NOT NULL,
  owner       TEXT,
  payload     TEXT NOT NULL,
  state       TEXT NOT NULL CHECK (state IN
              ('queued', 'sending', 'sent', 'failed', 'held', 'cancelled')),
  attempts    INTEGER NOT NULL DEFAULT 0,
  due_at      INTEGER NOT NULL,
  lease_until INTEGER,
  manual      INTEGER NOT NULL DEFAULT 0,
  last_error  TEXT,
  created_at  INTEGER NOT NULL,
  finished_at INTEGER
);

CREATE UNIQUE INDEX rastrillo_outbox_kind_key
  ON rastrillo_outbox (kind, key);

CREATE INDEX rastrillo_outbox_due ON rastrillo_outbox (due_at)
  WHERE state = 'queued';

CREATE INDEX rastrillo_outbox_finished ON rastrillo_outbox (finished_at)
  WHERE state IN ('sent', 'cancelled');

CREATE INDEX rastrillo_outbox_lease ON rastrillo_outbox (lease_until)
  WHERE state = 'sending';
