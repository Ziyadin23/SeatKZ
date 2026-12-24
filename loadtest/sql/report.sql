-- Two tables about the rush, from what k6 measured (loadtest.points). run.sh runs it
-- right after the rush.
CREATE VIEW loadtest.k6 AS
    SELECT line->>'metric' AS metric,
           (line->'data'->>'value')::numeric AS value,
           line->'data'->'tags' AS tags
      FROM loadtest.points;

-- The rush lasts from the instant of the press until the last student had an answer.
CREATE VIEW loadtest.rush_length AS
    SELECT max(value) AS ms FROM loadtest.k6 WHERE metric = 'lt_done_ms';

\echo
\echo 'The rush: 1000 requests from 500 students, times in ms'
SELECT count(*) FILTER (WHERE tags->>'status' = '201') AS "new (201)",
       count(*) FILTER (WHERE tags->>'status' = '200') AS "repeat (200)",
       count(*) FILTER (WHERE tags->>'status' NOT IN ('200', '201')) AS errors,
       count(*) FILTER (WHERE tags->>'connected' = 'true') AS "had to connect",
       (SELECT round(max(value) - min(value)) FROM loadtest.k6 WHERE metric = 'lt_fired_ms') AS "all pressed within",
       (SELECT round(percentile_cont(0.5) WITHIN GROUP (ORDER BY value)::numeric)
          FROM loadtest.k6 WHERE metric = 'lt_student_ms') AS "answer: median",
       (SELECT round(percentile_cont(0.95) WITHIN GROUP (ORDER BY value)::numeric)
          FROM loadtest.k6 WHERE metric = 'lt_student_ms') AS "95%",
       (SELECT round(max(value)) FROM loadtest.k6 WHERE metric = 'lt_student_ms') AS slowest,
       (SELECT round(ms) FROM loadtest.rush_length) AS "all 500 done"
  FROM loadtest.k6
 WHERE metric = 'lt_press_ms';

-- "Before" is what had been answered before the press; "during" is every request
-- that was under way at some moment of the rush.
\echo
\echo 'The rest of the site, before and during the rush, times in ms'
WITH other AS (
    SELECT o.tags->>'kind' AS kind,
           CASE WHEN (o.tags->>'sent')::numeric + o.value < 0 THEN 'before'
                WHEN (o.tags->>'sent')::numeric < r.ms THEN 'during'
           END AS phase,
           o.value AS ms,
           o.tags->>'status' AS status
      FROM loadtest.k6 o, loadtest.rush_length r
     WHERE o.metric = 'lt_other_ms'
)
SELECT CASE kind WHEN 'list' THEN 'list of events'
                 WHEN 'page' THEN 'another event''s page'
                 ELSE 'registering for another event' END AS request,
       count(*) FILTER (WHERE phase = 'before') AS "n before",
       round(percentile_cont(0.5) WITHIN GROUP (ORDER BY ms) FILTER (WHERE phase = 'before')::numeric, 1) AS "median before",
       round(percentile_cont(0.95) WITHIN GROUP (ORDER BY ms) FILTER (WHERE phase = 'before')::numeric, 1) AS "95% before",
       count(*) FILTER (WHERE phase = 'during') AS "n during",
       round(percentile_cont(0.5) WITHIN GROUP (ORDER BY ms) FILTER (WHERE phase = 'during')::numeric, 1) AS "median during",
       round(percentile_cont(0.95) WITHIN GROUP (ORDER BY ms) FILTER (WHERE phase = 'during')::numeric, 1) AS "95% during",
       count(*) FILTER (WHERE status NOT IN ('200', '201')) AS errors
  FROM other
 WHERE phase IS NOT NULL
 GROUP BY kind
 ORDER BY kind;
