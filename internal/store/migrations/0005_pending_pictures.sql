CREATE TABLE pending_pictures (
	write_id TEXT NOT NULL,
	number   INTEGER NOT NULL,
	jpeg     BLOB NOT NULL,
	PRIMARY KEY (write_id, number)
);

CREATE TRIGGER pending_pictures_ended AFTER UPDATE OF status ON pending_writes
WHEN NEW.status NOT IN ('pending', 'running')
BEGIN
	DELETE FROM pending_pictures WHERE write_id = NEW.id;
END;

CREATE TRIGGER pending_pictures_dropped AFTER DELETE ON pending_writes
BEGIN
	DELETE FROM pending_pictures WHERE write_id = OLD.id;
END;
