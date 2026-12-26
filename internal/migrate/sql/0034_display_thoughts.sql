-- Accepted public stream text is display-only; never add it to message JSON.
ALTER TABLE session_messages ADD COLUMN reasoning_text TEXT NOT NULL DEFAULT ''
  CHECK(reasoning_text = '' OR (role = 'assistant' AND length(CAST(reasoning_text AS BLOB)) <= 65536));
