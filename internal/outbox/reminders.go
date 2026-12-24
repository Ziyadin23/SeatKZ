package outbox

import "context"

// reminderKey is the dedupe key of a reminder, built from a registration r and its
// event e. It contains the start time: a reminder is for one start time.
const reminderKey = `'event_reminder:' || r.id || ':' || floor(extract(epoch FROM e.starts_at))::bigint`

// remind writes a reminder for everyone who holds a seat for an event that starts
// within a day. Somebody who got the seat less than a day before the start has only
// just been told, and isn't reminded.
//
// Running it again changes nothing, because of the dedupe key. The key contains the
// start time, so an event that moves gets new reminders. Events aren't locked: a
// seat given up a moment later is caught when the message is relayed. The ORDER BY
// makes two processes insert in the same order, so they can't deadlock.
func (o *Outbox) remind(ctx context.Context) (bool, error) {
	tag, err := o.pool.Exec(ctx, `
		INSERT INTO notifications (kind, user_id, event_id, registration_id, dedupe_key)
		SELECT 'event_reminder', r.user_id, r.event_id, r.id, `+reminderKey+`
		  FROM events e
		  JOIN registrations r ON r.event_id = e.id
		 WHERE e.cancelled_at IS NULL
		   AND e.starts_at > now()
		   AND e.starts_at <= now() + interval '24 hours'
		   AND r.status = 'confirmed'
		   AND r.confirmed_at < e.starts_at - interval '24 hours'
		 ORDER BY r.id
		ON CONFLICT DO NOTHING`)
	if err != nil {
		return false, err
	}
	if n := tag.RowsAffected(); n > 0 {
		o.log.Info("reminders created", "count", n)
	}
	return false, nil
}
