-- Do not silently discard saved history when reverting to a pre-display binary.
CREATE TEMP TABLE display_thoughts_guard (safe INTEGER CHECK(safe=1));
INSERT INTO display_thoughts_guard SELECT NOT EXISTS(SELECT 1 FROM session_messages WHERE reasoning_text <> '');
DROP TABLE display_thoughts_guard;
ALTER TABLE session_messages DROP COLUMN reasoning_text;
