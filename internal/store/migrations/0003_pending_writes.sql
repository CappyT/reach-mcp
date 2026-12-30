CREATE TABLE pending_writes (
	id         TEXT PRIMARY KEY,
	token_hash BLOB NOT NULL UNIQUE,
	client     TEXT NOT NULL,
	tool       TEXT NOT NULL,
	account    TEXT NOT NULL,
	args       TEXT NOT NULL,
	summary    TEXT NOT NULL,
	status     TEXT NOT NULL,
	result     TEXT NOT NULL DEFAULT '',
	expires_at INTEGER NOT NULL
);
