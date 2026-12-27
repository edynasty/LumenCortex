-- Neither active nor historical marks may be silently discarded.
CREATE TEMP TABLE context_marks_guard (safe INTEGER CHECK(safe=1));
INSERT INTO context_marks_guard SELECT NOT EXISTS(SELECT 1 FROM session_context_marks);
DROP TABLE context_marks_guard;
DROP TABLE session_context_marks;
