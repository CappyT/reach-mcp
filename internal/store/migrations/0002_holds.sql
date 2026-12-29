CREATE TABLE holds (
	platform TEXT NOT NULL,
	name     TEXT NOT NULL,
	until_ms INTEGER NOT NULL,
	PRIMARY KEY (platform, name)
);
