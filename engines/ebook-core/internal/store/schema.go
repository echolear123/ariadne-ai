package store

import (
	"database/sql"
	"fmt"

	"ariadne/ebook-core/internal/apperr"
)

const (
	metadataSchemaVersion = 1
	ftsSchemaVersion      = 1
	applicationID         = 0x41524941 // 'ARIA'
)

const metadataSchemaV1 = `
CREATE TABLE library_info (
  key   TEXT PRIMARY KEY,
  value TEXT NOT NULL
);

CREATE TABLE books (
  id            INTEGER PRIMARY KEY AUTOINCREMENT,
  title         TEXT NOT NULL,
  sort          TEXT NOT NULL DEFAULT '',
  author_sort   TEXT NOT NULL DEFAULT '',
  timestamp     TEXT NOT NULL,
  last_modified TEXT NOT NULL,
  pubdate       TEXT,
  series_index  REAL NOT NULL DEFAULT 1.0,
  isbn          TEXT,
  path          TEXT NOT NULL,
  uuid          TEXT NOT NULL UNIQUE,
  cover         TEXT,
  rating        INTEGER NOT NULL DEFAULT 0 CHECK (rating BETWEEN 0 AND 5),
  flags         INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX books_title_idx     ON books(sort);
CREATE INDEX books_timestamp_idx ON books(timestamp);
CREATE INDEX books_isbn_idx      ON books(isbn);

CREATE TABLE authors (
  id   INTEGER PRIMARY KEY AUTOINCREMENT,
  name TEXT NOT NULL COLLATE NOCASE UNIQUE,
  sort TEXT NOT NULL DEFAULT ''
);
CREATE TABLE books_authors_link (
  book     INTEGER NOT NULL REFERENCES books(id)  ON DELETE CASCADE,
  author   INTEGER NOT NULL REFERENCES authors(id) ON DELETE CASCADE,
  position INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (book, author)
);
CREATE INDEX books_authors_link_author_idx ON books_authors_link(author);

CREATE TABLE tags (
  id   INTEGER PRIMARY KEY AUTOINCREMENT,
  name TEXT NOT NULL COLLATE NOCASE UNIQUE
);
CREATE TABLE books_tags_link (
  book INTEGER NOT NULL REFERENCES books(id) ON DELETE CASCADE,
  tag  INTEGER NOT NULL REFERENCES tags(id)  ON DELETE CASCADE,
  PRIMARY KEY (book, tag)
);
CREATE INDEX books_tags_link_tag_idx ON books_tags_link(tag);

CREATE TABLE publishers (
  id   INTEGER PRIMARY KEY AUTOINCREMENT,
  name TEXT NOT NULL COLLATE NOCASE UNIQUE
);
CREATE TABLE books_publishers_link (
  book      INTEGER NOT NULL REFERENCES books(id)      ON DELETE CASCADE,
  publisher INTEGER NOT NULL REFERENCES publishers(id) ON DELETE CASCADE,
  PRIMARY KEY (book, publisher)
);

CREATE TABLE series (
  id   INTEGER PRIMARY KEY AUTOINCREMENT,
  name TEXT NOT NULL COLLATE NOCASE UNIQUE,
  sort TEXT NOT NULL DEFAULT ''
);
CREATE TABLE books_series_link (
  book   INTEGER PRIMARY KEY REFERENCES books(id) ON DELETE CASCADE,
  series INTEGER NOT NULL REFERENCES series(id) ON DELETE CASCADE
);
CREATE INDEX books_series_link_series_idx ON books_series_link(series);

CREATE TABLE languages (
  id   INTEGER PRIMARY KEY AUTOINCREMENT,
  code TEXT NOT NULL COLLATE NOCASE UNIQUE,
  name TEXT NOT NULL DEFAULT ''
);
CREATE TABLE books_languages_link (
  book     INTEGER NOT NULL REFERENCES books(id)     ON DELETE CASCADE,
  language INTEGER NOT NULL REFERENCES languages(id) ON DELETE CASCADE,
  PRIMARY KEY (book, language)
);

CREATE TABLE identifiers (
  id    INTEGER PRIMARY KEY AUTOINCREMENT,
  book  INTEGER NOT NULL REFERENCES books(id) ON DELETE CASCADE,
  type  TEXT NOT NULL COLLATE NOCASE,
  value TEXT NOT NULL,
  UNIQUE (book, type, value)
);
CREATE INDEX identifiers_lookup_idx ON identifiers(type, value);

CREATE TABLE comments (
  book INTEGER PRIMARY KEY REFERENCES books(id) ON DELETE CASCADE,
  text TEXT NOT NULL DEFAULT ''
);

CREATE TABLE formats (
  id       INTEGER PRIMARY KEY AUTOINCREMENT,
  book     INTEGER NOT NULL REFERENCES books(id) ON DELETE CASCADE,
  format   TEXT NOT NULL COLLATE NOCASE,
  name     TEXT NOT NULL,
  size     INTEGER NOT NULL DEFAULT 0,
  sha256   TEXT NOT NULL,
  added_at TEXT NOT NULL,
  UNIQUE (book, format)
);
CREATE INDEX formats_sha256_idx ON formats(sha256);

CREATE TABLE custom_columns (
  id          INTEGER PRIMARY KEY AUTOINCREMENT,
  label       TEXT NOT NULL UNIQUE,
  name        TEXT NOT NULL,
  datatype    TEXT NOT NULL CHECK (datatype IN ('text','comments','int','float','bool','datetime','series','enumeration')),
  display     TEXT NOT NULL DEFAULT '{}',
  is_multiple INTEGER NOT NULL DEFAULT 0 CHECK (is_multiple IN (0,1)),
  normalized  INTEGER NOT NULL DEFAULT 0 CHECK (normalized IN (0,1))
);
`

const ftsSchemaV1 = `
CREATE TABLE books_text (
  id              INTEGER PRIMARY KEY AUTOINCREMENT,
  book            INTEGER NOT NULL,
  format          TEXT NOT NULL COLLATE NOCASE,
  format_size     INTEGER NOT NULL DEFAULT 0,
  format_hash     TEXT NOT NULL DEFAULT '',
  text_hash       TEXT NOT NULL DEFAULT '',
  searchable_text TEXT NOT NULL DEFAULT '',
  err_msg         TEXT NOT NULL DEFAULT '',
  updated_at      TEXT NOT NULL,
  UNIQUE (book, format)
);
CREATE INDEX books_text_book_idx ON books_text(book);

CREATE VIRTUAL TABLE books_fts USING fts5(
  searchable_text,
  content = 'books_text',
  content_rowid = 'id',
  tokenize = 'trigram'
);

CREATE TABLE dirtied_formats (
  book        INTEGER NOT NULL,
  format      TEXT NOT NULL COLLATE NOCASE,
  in_progress INTEGER NOT NULL DEFAULT 0 CHECK (in_progress IN (0,1)),
  queued_at   TEXT NOT NULL,
  PRIMARY KEY (book, format)
);

CREATE TRIGGER books_text_ai AFTER INSERT ON books_text BEGIN
  INSERT INTO books_fts(rowid, searchable_text) VALUES (new.id, new.searchable_text);
END;
CREATE TRIGGER books_text_ad AFTER DELETE ON books_text BEGIN
  INSERT INTO books_fts(books_fts, rowid, searchable_text) VALUES ('delete', old.id, old.searchable_text);
END;
CREATE TRIGGER books_text_au AFTER UPDATE ON books_text BEGIN
  INSERT INTO books_fts(books_fts, rowid, searchable_text) VALUES ('delete', old.id, old.searchable_text);
  INSERT INTO books_fts(rowid, searchable_text) VALUES (new.id, new.searchable_text);
END;
`

func migrateMetadata(db *sql.DB) error {
	var version int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return apperr.DB("failed to read metadata schema version", map[string]any{"error": err.Error()})
	}
	if version > metadataSchemaVersion {
		return apperr.DB("metadata.db schema version is newer than supported", map[string]any{
			"supported_version": metadataSchemaVersion,
			"found_version":     version,
		})
	}
	if version == metadataSchemaVersion {
		return nil
	}
	tx, err := db.Begin()
	if err != nil {
		return apperr.DB("failed to begin metadata migration", map[string]any{"error": err.Error()})
	}
	defer tx.Rollback()
	if _, err := tx.Exec(fmt.Sprintf("PRAGMA application_id = %d", applicationID)); err != nil {
		return apperr.DB("failed to set application_id", map[string]any{"error": err.Error()})
	}
	if _, err := tx.Exec(metadataSchemaV1); err != nil {
		return apperr.DB("failed to create metadata schema", map[string]any{"error": err.Error()})
	}
	if _, err := tx.Exec(fmt.Sprintf("PRAGMA user_version = %d", metadataSchemaVersion)); err != nil {
		return apperr.DB("failed to set metadata user_version", map[string]any{"error": err.Error()})
	}
	if err := tx.Commit(); err != nil {
		return apperr.DB("failed to commit metadata migration", map[string]any{"error": err.Error()})
	}
	return nil
}

func migrateFTS(db *sql.DB) error {
	var version int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return apperr.DB("failed to read FTS schema version", map[string]any{"error": err.Error()})
	}
	if version > ftsSchemaVersion {
		return apperr.DB("full-text-search.db schema version is newer than supported", map[string]any{
			"supported_version": ftsSchemaVersion,
			"found_version":     version,
		})
	}
	if version == ftsSchemaVersion {
		return nil
	}
	tx, err := db.Begin()
	if err != nil {
		return apperr.DB("failed to begin FTS migration", map[string]any{"error": err.Error()})
	}
	defer tx.Rollback()
	if _, err := tx.Exec(ftsSchemaV1); err != nil {
		return apperr.DB("failed to create FTS schema", map[string]any{"error": err.Error()})
	}
	if _, err := tx.Exec(fmt.Sprintf("PRAGMA user_version = %d", ftsSchemaVersion)); err != nil {
		return apperr.DB("failed to set FTS user_version", map[string]any{"error": err.Error()})
	}
	if err := tx.Commit(); err != nil {
		return apperr.DB("failed to commit FTS migration", map[string]any{"error": err.Error()})
	}
	return nil
}
