-- An execution admitted by a native child may carry a bounded recovery witness: relative path locators and digests of the
-- workspace before the effect, never contents or arguments. It is written once with the admission and is immutable after it.
ALTER TABLE derived_origins ADD COLUMN inspection_pre_json TEXT
  CHECK (inspection_pre_json IS NULL OR (kind = 'execution' AND length(CAST(inspection_pre_json AS BLOB)) <= 16384
    AND json_valid(inspection_pre_json) AND json_type(inspection_pre_json) = 'object'));
CREATE TRIGGER derived_inspection_immutable BEFORE UPDATE OF inspection_pre_json ON derived_origins
BEGIN SELECT RAISE(ABORT, 'immutable inspection witness'); END;
