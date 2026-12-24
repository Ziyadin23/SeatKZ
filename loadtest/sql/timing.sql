-- Only after PATCHES="timing": where the time of each registration for the rush
-- event went, and whether the lock was given in the order the requests arrived.
-- loadtest.timing holds the API's "seat timing" log lines. Their moments are
-- microseconds since the API started. :event is the rush event.
CREATE VIEW loadtest.seat AS
    SELECT substring(line FROM 'arrived_us=(\d+)')::bigint AS arrived,
           substring(line FROM 'ready_us=(\d+)')::bigint AS ready,
           substring(line FROM 'locked_us=(\d+)')::bigint AS locked,
           substring(line FROM 'done_us=(\d+)')::bigint AS done,
           substring(line FROM 'wrote=(\w+)')::boolean AS wrote,
           substring(line FROM 'status=(\w+)') AS status
      FROM loadtest.timing
     WHERE substring(line FROM ' event=(\S+)') = :'event';

\echo
\echo 'Where the time went, medians in ms'
SELECT CASE WHEN wrote THEN 'new registration' ELSE 'repeat press' END AS what,
       count(*) AS n,
       round((percentile_cont(0.5) WITHIN GROUP (ORDER BY ready - arrived) / 1000)::numeric, 1)
           AS "for a turn and a connection",
       round((percentile_cont(0.5) WITHIN GROUP (ORDER BY locked - ready) / 1000)::numeric, 1)
           AS "for the lock",
       round((percentile_cont(0.5) WITHIN GROUP (ORDER BY done - locked) / 1000)::numeric, 1)
           AS "lock held"
  FROM loadtest.seat
 GROUP BY wrote
 ORDER BY wrote DESC;

-- One row per student: the press that wrote the registration. The lock is held
-- until the commit, so the moments it was got are the order of the queue.
\echo
\echo 'Fairness: the order the lock was given, against the order of arrival in Register'
WITH r AS (
    SELECT arrived, locked, status, row_number() OVER (ORDER BY arrived) AS nth_to_arrive
      FROM loadtest.seat
     WHERE wrote
), passed AS (
    SELECT x.nth_to_arrive, x.status, count(y.locked) AS got_ahead
      FROM r x
      LEFT JOIN r y ON y.arrived > x.arrived AND y.locked < x.locked
     GROUP BY x.nth_to_arrive, x.status
)
SELECT count(*) FILTER (WHERE nth_to_arrive <= 100 AND status = 'waitlisted')
           AS "of the first 100 to arrive, in line",
       count(*) FILTER (WHERE got_ahead > 0) AS "overtaken by a later one",
       max(got_ahead) AS "most who got ahead of one"
  FROM passed;
