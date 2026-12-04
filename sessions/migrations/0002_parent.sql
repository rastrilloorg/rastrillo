-- rastrillo: post-adoption
-- A copy minted for a credential held elsewhere (MintFor, the vault's
-- Enrol) names the session it copies, so revoking that session ends
-- the copy too.
ALTER TABLE sessions ADD COLUMN parent_hash TEXT NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS sessions_parent ON sessions (parent_hash);
