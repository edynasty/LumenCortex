CREATE TEMP TABLE proposal_deadline_guard(safe INTEGER CHECK(safe=1));
INSERT INTO proposal_deadline_guard SELECT NOT EXISTS(
 SELECT 1 FROM task_states s, json_each(s.json,'$.tasks') t
 WHERE s.version=(SELECT MAX(v.version) FROM task_states v WHERE v.session_id=s.session_id)
 AND json_extract(t.value,'$.state')='proposed'
 AND (COALESCE(json_extract(t.value,'$.workUnitId'),'')='' OR json_type(t.value,'$.bounds')='object'));
DROP TABLE proposal_deadline_guard;
