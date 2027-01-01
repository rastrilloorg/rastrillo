-- Text compares byte for byte.
CREATE TABLE rastrillo_outbox (
  id          BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  kind        TEXT COLLATE "C" NOT NULL,
  key         TEXT COLLATE "C" NOT NULL,
  owner       TEXT COLLATE "C",
  payload     TEXT COLLATE "C" NOT NULL,
  state       TEXT COLLATE "C" NOT NULL CHECK (state IN
              ('queued', 'sending', 'sent', 'failed', 'held', 'cancelled')),
  attempts    INTEGER NOT NULL DEFAULT 0,
  due_at      BIGINT NOT NULL,
  lease_until BIGINT,
  manual      INTEGER NOT NULL DEFAULT 0,
  last_error  TEXT COLLATE "C",
  created_at  BIGINT NOT NULL,
  finished_at BIGINT
);
CREATE UNIQUE INDEX rastrillo_outbox_kind_key
  ON rastrillo_outbox (kind, key);
CREATE INDEX rastrillo_outbox_due ON rastrillo_outbox (due_at)
  WHERE state = 'queued';
CREATE INDEX rastrillo_outbox_finished ON rastrillo_outbox (finished_at)
  WHERE state IN ('sent', 'cancelled');
CREATE INDEX rastrillo_outbox_lease ON rastrillo_outbox (lease_until)
  WHERE state = 'sending';
