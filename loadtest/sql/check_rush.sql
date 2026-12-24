-- After the rush: what is in the tables, whatever the API answered.
-- :event is the rush event. 500 students, 100 seats.
WITH live AS (
    SELECT r.user_id, r.status, r.queue_number, u.name
      FROM registrations r
      JOIN users u ON u.id = r.user_id
     WHERE r.event_id = :'event' AND r.status <> 'cancelled'
), per_student AS (
    SELECT name, count(*) AS n FROM live GROUP BY user_id, name
), event AS (
    SELECT confirmed_count, waitlist_count FROM events WHERE id = :'event'
), checks (nr, what, expected, found) AS (
    VALUES
    (1, 'students with a seat', 100,
        (SELECT count(*) FROM live WHERE status = 'confirmed')),
    (2, 'students in line', 400,
        (SELECT count(*) FROM live WHERE status = 'waitlisted')),
    (3, 'seats taken, says the counter on the event', 100,
        (SELECT confirmed_count FROM event)),
    (4, 'students in line, says the counter on the event', 400,
        (SELECT waitlist_count FROM event)),
    (5, 'students with two live registrations', 0,
        (SELECT count(*) FROM per_student WHERE n > 1)),
    (6, 'of the 500 students, those with exactly one', 500,
        (SELECT count(*) FROM per_student WHERE n = 1 AND name LIKE 'Student %')),
    (7, 'live registrations of anybody else', 0,
        (SELECT count(*) FROM live WHERE name NOT LIKE 'Student %')),
    (8, 'with a seat, but queued after someone in line', 0,
        (SELECT count(*) FROM live
          WHERE status = 'confirmed'
            AND queue_number > (SELECT min(queue_number) FROM live WHERE status = 'waitlisted'))),
    (9, 'cancelled registrations', 0,
        (SELECT count(*) FROM registrations WHERE event_id = :'event' AND status = 'cancelled')),
    (10, 'messages written (nobody has moved up yet)', 0,
        (SELECT count(*) FROM notifications))
)
SELECT nr, what, expected, found,
       CASE WHEN found = expected THEN 'pass' ELSE 'FAIL' END AS result
  FROM checks
 ORDER BY nr;
