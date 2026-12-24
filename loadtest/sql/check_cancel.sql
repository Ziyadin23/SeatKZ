-- After 30 cancellations and 50 new registrations at once. loadtest.before is the
-- event as the rush left it, loadtest.cancellers is who pressed Cancel.
WITH now_is AS (
    SELECT r.id, r.user_id, r.status, r.queue_number, u.name
      FROM registrations r
      JOIN users u ON u.id = r.user_id
     WHERE r.event_id = :'event'
), newcomers AS (
    SELECT * FROM now_is WHERE id NOT IN (SELECT id FROM loadtest.before)
), first_in_line AS (
    SELECT id FROM loadtest.before WHERE status = 'waitlisted' ORDER BY queue_number LIMIT 30
), moved_up AS (
    SELECT n.id
      FROM now_is n
      JOIN loadtest.before b ON b.id = n.id
     WHERE b.status = 'waitlisted' AND n.status = 'confirmed'
), messages AS (
    SELECT registration_id, count(*) AS n
      FROM notifications
     WHERE kind = 'seat_promoted'
     GROUP BY registration_id
), event AS (
    SELECT confirmed_count, waitlist_count FROM events WHERE id = :'event'
), checks (nr, what, expected, found) AS (
    VALUES
    (1, 'students with a seat', 100,
        (SELECT count(*) FROM now_is WHERE status = 'confirmed')),
    (2, 'seats taken, says the counter on the event', 100,
        (SELECT confirmed_count FROM event)),
    (3, 'students in line (400 - 30 moved up + 50 new)', 420,
        (SELECT count(*) FROM now_is WHERE status = 'waitlisted')),
    (4, 'students in line, says the counter on the event', 420,
        (SELECT waitlist_count FROM event)),
    (5, 'cancelled registrations', 30,
        (SELECT count(*) FROM now_is WHERE status = 'cancelled')),
    (6, 'of them, seat holders who pressed Cancel', 30,
        (SELECT count(*) FROM now_is n
           JOIN loadtest.before b ON b.id = n.id AND b.status = 'confirmed'
          WHERE n.status = 'cancelled' AND n.name IN (SELECT name FROM loadtest.cancellers))),
    (7, 'moved up from the line', 30,
        (SELECT count(*) FROM moved_up)),
    (8, 'moved up without being among the first 30 in line', 0,
        (SELECT count(*) FROM moved_up WHERE id NOT IN (SELECT id FROM first_in_line))),
    (9, 'among the first 30 in line, but not moved up', 0,
        (SELECT count(*) FROM first_in_line WHERE id NOT IN (SELECT id FROM moved_up))),
    (10, 'kept the seat they had (100 - 30)', 70,
        (SELECT count(*) FROM now_is n
           JOIN loadtest.before b ON b.id = n.id
          WHERE b.status = 'confirmed' AND n.status = 'confirmed')),
    (11, 'newcomers who are now in line', 50,
        (SELECT count(DISTINCT user_id) FROM newcomers WHERE status = 'waitlisted')),
    (12, 'newcomers ahead of someone who was already waiting', 0,
        (SELECT count(*) FROM newcomers
          WHERE queue_number < (SELECT max(queue_number) FROM loadtest.before
                                 WHERE status = 'waitlisted'))),
    (13, 'messages "you got a seat"', 30,
        (SELECT coalesce(sum(n), 0) FROM messages)),
    (14, 'of those who moved up, with exactly one message', 30,
        (SELECT count(*) FROM messages WHERE n = 1 AND registration_id IN (SELECT id FROM moved_up))),
    (15, 'messages to anybody else, or of another kind', 0,
        (SELECT count(*) FROM notifications
          WHERE kind <> 'seat_promoted' OR registration_id NOT IN (SELECT id FROM moved_up))),
    (16, 'students with two live registrations', 0,
        (SELECT count(*) FROM (SELECT user_id FROM now_is WHERE status <> 'cancelled'
                                GROUP BY user_id HAVING count(*) > 1) AS twice))
)
SELECT nr, what, expected, found,
       CASE WHEN found = expected THEN 'pass' ELSE 'FAIL' END AS result
  FROM checks
 ORDER BY nr;
