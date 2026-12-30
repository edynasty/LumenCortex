-- Never expose private Sessions to an older admission path or lose an
-- operation's pinned identity, including after its transcript was erased.
CREATE TEMP TABLE bot_chat_guard (safe INTEGER CHECK(safe=1));
INSERT INTO bot_chat_guard SELECT NOT EXISTS(SELECT 1 FROM bot_chats)
 AND NOT EXISTS(SELECT 1 FROM bot_turns WHERE chat_id IS NOT NULL);
DROP TABLE bot_chat_guard;
DROP TRIGGER IF EXISTS bot_watch_source_fenced;
DROP INDEX idx_bot_chat_input;
ALTER TABLE bot_turns DROP COLUMN input_seq;
ALTER TABLE bot_turns DROP COLUMN chat_id;
DROP TRIGGER bot_chat_private;
DROP TABLE bot_chats;
