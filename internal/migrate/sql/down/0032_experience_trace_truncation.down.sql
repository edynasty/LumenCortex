CREATE TEMP TABLE experience_trace_truncation_guard(safe INTEGER CHECK(safe=1));
INSERT INTO experience_trace_truncation_guard SELECT NOT EXISTS(
  SELECT 1 FROM cognition_nodes
  WHERE kind='experience'
    AND (json_type(json,'$.experience.origin.trace.stepsTruncated') IS NOT NULL
      OR json_type(json,'$.experience.origin.trace.checksTruncated') IS NOT NULL));
DROP TABLE experience_trace_truncation_guard;
