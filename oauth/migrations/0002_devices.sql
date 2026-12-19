-- The device authorization grant (RFC 8628): a request an agent made,
-- waiting for a person to approve it by its user code.
CREATE TABLE oauth_devices (
  hash        BLOB PRIMARY KEY,
  user_hash   BLOB NOT NULL UNIQUE,
  client_id   TEXT NOT NULL,
  client_name TEXT NOT NULL,
  resource    TEXT NOT NULL,
  requested   TEXT NOT NULL CHECK (requested IN ('read', 'write')),
  expires_at  TEXT NOT NULL,
  polled_at   TEXT,
  status      TEXT NOT NULL
    CHECK (status IN ('waiting', 'approved', 'denied', 'taken')),
  connection  TEXT NOT NULL DEFAULT ''
);

CREATE INDEX oauth_devices_expires ON oauth_devices (expires_at);

-- The device request an approval answers, its hash in hex; '' for the
-- code flow.
ALTER TABLE oauth_pending ADD COLUMN device TEXT NOT NULL DEFAULT '';
