package httpapi_test

import (
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// The rush of docs/PLAN.md as the server meets it: 500 logged-in students, 100
// seats, everyone's button pressed twice at the same moment.
func TestRushOverHTTP(t *testing.T) {
	t.Parallel()
	const students, seats = 500, 100
	a := newApp(t)
	event := a.event(seats)
	path := "/api/v1/events/" + event.String() + "/registration"

	logins := make([]student, students)
	var wg sync.WaitGroup
	for i := range logins {
		wg.Go(func() { logins[i] = a.student(fmt.Sprintf("Student %d", i)) })
	}
	wg.Wait()
	if t.Failed() {
		t.FailNow()
	}

	answers := make([]response, 2*students) // answers[2i] and [2i+1] are one student's
	regs := make([]registration, 2*students)
	start := make(chan struct{})
	var began time.Time
	var again atomic.Int64
	for i := range answers {
		req := logins[i/2].request("POST", path, "")
		wg.Go(func() {
			<-start
			answers[i] = a.send(req) // send checks it against openapi.yaml
			// On a slow machine the line outlasts the server's time limit, and the last
			// ones are told "busy". Like the website, they press again: nothing may have
			// happened the first time.
			for answers[i].status == 503 && time.Since(began) < time.Minute {
				again.Add(1)
				answers[i] = logins[i/2].do("POST", path, "")
			}
		})
	}
	began = time.Now()
	close(start)
	wg.Wait()
	t.Logf("%d presses answered in %v, with %d repeats after \"busy\"",
		len(answers), time.Since(began).Round(time.Millisecond), again.Load())

	statuses := map[int]int{}
	var positions []int
	for i, res := range answers {
		statuses[res.status]++
		if res.status != 200 && res.status != 201 {
			continue
		}
		decode(t, res, &regs[i])
		if res.status == 201 && regs[i].WaitlistPosition != nil {
			positions = append(positions, *regs[i].WaitlistPosition)
		}
	}
	if statuses[201] != students || statuses[200] != students {
		t.Errorf("statuses: %v, want %d of 201 and %d of 200", statuses, students, students)
	}
	for i := 0; i < len(regs); i += 2 {
		if regs[i].ID != regs[i+1].ID {
			t.Errorf("student %d got two registrations: %s and %s", i/2, regs[i].ID, regs[i+1].ID)
			break
		}
	}
	slices.Sort(positions)
	if len(positions) != students-seats || positions[0] != 1 || positions[len(positions)-1] != students-seats ||
		len(slices.Compact(positions)) != students-seats {
		t.Errorf("places in line are not 1 to %d", students-seats)
	}

	// From the rows, not the counters.
	var confirmed, waiting, rows, people, ordered int
	a.scan(`
		SELECT count(*) FILTER (WHERE status = 'confirmed'),
		       count(*) FILTER (WHERE status = 'waitlisted'),
		       count(*), count(DISTINCT user_id),
		       (coalesce(max(queue_number) FILTER (WHERE status = 'confirmed'), 0)
		        < coalesce(min(queue_number) FILTER (WHERE status = 'waitlisted'), 0))::int
		  FROM registrations WHERE event_id = $1 AND status <> 'cancelled'`, event)(
		&confirmed, &waiting, &rows, &people, &ordered)
	if confirmed != seats || waiting != students-seats || rows != students || people != students {
		t.Errorf("%d confirmed, %d waiting, %d live rows for %d people", confirmed, waiting, rows, people)
	}
	if ordered != 1 {
		t.Error("someone with a seat queued after someone who is waiting")
	}
	if n := a.number(`SELECT count(*) FROM events WHERE id = $1 AND confirmed_count = $2 AND waitlist_count = $3`,
		event, confirmed, waiting); n != 1 {
		t.Error("the counters don't match the rows")
	}
}
