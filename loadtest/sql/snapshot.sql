-- What the rush left, kept so that the second check can compare with it, and the
-- choice of who cancels: 30 students with a seat, in an order that depends only on
-- their names.
CREATE TABLE loadtest.before AS
    SELECT r.id, r.status, r.queue_number, u.name
      FROM registrations r
      JOIN users u ON u.id = r.user_id
     WHERE r.event_id = :'event';

CREATE TABLE loadtest.cancellers AS
    SELECT name FROM loadtest.before WHERE status = 'confirmed' ORDER BY md5(name) LIMIT 30;

SELECT string_agg(name, ',') FROM loadtest.cancellers;
