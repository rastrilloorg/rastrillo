-- Text compares byte for byte. MySQL has no partial indexes, so state leads
-- the indexes that SQLite keeps to one state.
CREATE TABLE rastrillo_outbox (
  id          BIGINT       NOT NULL AUTO_INCREMENT PRIMARY KEY,
  kind        VARCHAR(64)  NOT NULL,
  `key`       VARCHAR(200) NOT NULL,
  owner       TEXT,
  payload     LONGTEXT     NOT NULL,
  state       VARCHAR(16)  NOT NULL CHECK (state IN
              ('queued', 'sending', 'sent', 'failed', 'held', 'cancelled')),
  attempts    INT          NOT NULL DEFAULT 0,
  due_at      BIGINT       NOT NULL,
  lease_until BIGINT,
  `manual`    INT          NOT NULL DEFAULT 0,
  last_error  TEXT,
  created_at  BIGINT       NOT NULL,
  finished_at BIGINT,
  UNIQUE INDEX rastrillo_outbox_kind_key (kind, `key`),
  INDEX rastrillo_outbox_due (state, due_at),
  INDEX rastrillo_outbox_finished (state, finished_at),
  INDEX rastrillo_outbox_lease (state, lease_until)
) ENGINE = InnoDB ROW_FORMAT = DYNAMIC CHARACTER SET utf8mb4
  COLLATE utf8mb4_0900_bin;
