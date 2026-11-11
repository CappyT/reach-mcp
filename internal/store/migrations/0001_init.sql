CREATE TABLE platform_state (
	platform   TEXT PRIMARY KEY,
	state      BLOB NOT NULL,
	updated_at INTEGER NOT NULL
);

CREATE TABLE accounts (
	platform    TEXT NOT NULL,
	name        TEXT NOT NULL,
	dead_since  INTEGER,
	dead_reason TEXT,
	PRIMARY KEY (platform, name)
);
