-- A legacy pin alone cannot establish a reusable Task State head. NULL means
-- uninitialized or invalidated; zero is a valid inclusive transcript floor.
ALTER TABLE sessions ADD COLUMN context_base_seq INTEGER NULL CHECK(context_base_seq>=0);
