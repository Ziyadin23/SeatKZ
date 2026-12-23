package httpapi_test

import (
	"maps"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/Ziyadin23/SeatKZ/internal/accounts"
)

func TestCreateClub(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	dana := a.student("Dana")

	res := dana.do("POST", "/api/v1/clubs", `{"name":"  Шахмат клубы "}`)
	club := found[clubBody](t, res, 201)
	if club.Name != "Шахмат клубы" {
		t.Errorf("name: %q", club.Name)
	}
	// Whoever creates a club runs it.
	me := dana.do("GET", "/api/v1/me", "")
	if !strings.Contains(string(me.body), `"clubs":[{"id":"`+club.ID.String()+`","name":"Шахмат клубы"}]`) {
		t.Errorf("me: %s", me.body)
	}
	got := found[clubBody](t, dana.do("GET", clubPath(club.ID), ""), 200)
	if got.names() != "Dana" || got.Organizers[0].ID != dana.id || got.Organizers[0].TelegramUsername != nil {
		t.Errorf("organizers: %+v", got.Organizers)
	}

	// Names differ by more than case, in any script.
	for _, taken := range []string{"ШАХМАТ КЛУБЫ", "chess CLUB", " Chess Club "} {
		expect(t, taken, dana.do("POST", "/api/v1/clubs", `{"name":"`+taken+`"}`), 409, "club_name_taken")
	}

	for what, body := range map[string]string{
		"no name":     `{}`,
		"null":        `null`,
		"one letter":  `{"name":"a"}`,
		"spaces":      `{"name":"   a   "}`,
		"81 letters":  `{"name":"` + strings.Repeat("ә", 81) + `"}`,
		"a zero byte": `{"name":"ab\u0000"}`,
	} {
		expectFields(t, what, dana.do("POST", "/api/v1/clubs", body), "name")
	}
	for _, body := range []string{``, `{"name":`, `{"name":7}`, `{"name":"Debate","founder":"x"}`} {
		expect(t, body, dana.do("POST", "/api/v1/clubs", body), 400, "invalid_request")
	}
	expect(t, "visitor", a.visitor().do("POST", "/api/v1/clubs", `{"name":"Debate"}`), 401, "unauthenticated")
	expect(t, "visitor, bad body", a.visitor().do("POST", "/api/v1/clubs", `{`), 401, "unauthenticated")
	if n := a.number(`SELECT count(*) FROM clubs`); n != 2 {
		t.Errorf("%d clubs, want the first one and Dana's", n)
	}
	// Two and eighty characters are fine.
	dana.createClub("IT")
	dana.createClub(strings.Repeat("ә", 80))
}

func TestAtMostFiveClubs(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	dana, aliya := a.student("Dana"), a.student("Aliya")

	// Running somebody else's club doesn't use up any of your own.
	theirs := aliya.createClub("Debate")
	a.exec(`INSERT INTO club_organizers (club_id, user_id) VALUES ($1, $2)`, theirs, dana.id)
	for i := range 5 {
		dana.createClub("Club " + strconv.Itoa(i))
	}
	res := dana.do("POST", "/api/v1/clubs", `{"name":"One too many"}`)
	expect(t, "sixth", res, 409, "too_many_clubs")
	// What is wrong with the request comes before what the state forbids.
	expectFields(t, "sixth, bad name", dana.do("POST", "/api/v1/clubs", `{"name":"a"}`), "name")
	// The limit is for each person.
	aliya.createClub("One more")
}

func TestFiveClubsAlsoWhenAskedAtOnce(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	dana := a.student("Dana")
	for i := range 4 {
		dana.createClub("Club " + strconv.Itoa(i))
	}
	create := func(name string) func() response {
		return func() response { return dana.do("POST", "/api/v1/clubs", `{"name":"`+name+`"}`) }
	}

	answers := a.atOnce(`SELECT 1 FROM users WHERE id = $1 FOR UPDATE`, dana.id,
		create("Fifth"), create("Sixth"), create("Seventh"))

	if got := statuses(t, answers); !maps.Equal(got, map[string]int{"ok": 1, "too_many_clubs": 2}) {
		t.Errorf("answers: %v", got)
	}
	if n := a.number(`SELECT count(*) FROM clubs WHERE created_by = $1`, dana.id); n != 5 {
		t.Errorf("%d clubs, want 5", n)
	}
}

func TestOneNameForTwoPeopleAtOnce(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	answers := make(chan response, 8)
	for i := range cap(answers) {
		s := a.student("Student " + strconv.Itoa(i))
		go func() { answers <- s.do("POST", "/api/v1/clubs", `{"name":"Robotics"}`) }()
	}
	var all []response
	for range cap(answers) {
		all = append(all, <-answers)
	}
	if got := statuses(t, all); !maps.Equal(got, map[string]int{"ok": 1, "club_name_taken": 7}) {
		t.Errorf("answers: %v", got)
	}
}

func TestGetClub(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	boss, dana := a.student("Organizer"), a.student("Dana")
	a.exec(`UPDATE users SET telegram_username = 'Dana_K' WHERE id = $1`, dana.id)
	a.exec(`INSERT INTO club_organizers (club_id, user_id) VALUES ($1, $2)`, a.club, dana.id)

	club := found[clubBody](t, boss.do("GET", clubPath(a.club), ""), 200)
	if club.ID != a.club || club.Name != "Chess Club" || club.names() != "Organizer, Dana" {
		t.Errorf("%+v", club)
	}
	if u := club.Organizers[1].TelegramUsername; u == nil || *u != "Dana_K" {
		t.Errorf("username: %v", u)
	}

	expect(t, "visitor", a.visitor().do("GET", clubPath(a.club), ""), 401, "unauthenticated")
	expect(t, "a student", a.student("Aliya").do("GET", clubPath(a.club), ""), 403, "forbidden")
	expect(t, "unknown", boss.do("GET", clubPath(uuid.New()), ""), 404, "club_not_found")
	expect(t, "not a UUID", boss.do("GET", "/api/v1/clubs/chess", ""), 404, "club_not_found")
}

func TestAddOrganizer(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	boss, aliya := a.student("Organizer"), a.student("Aliya")
	a.exec(`UPDATE users SET telegram_username = 'Aliya_K' WHERE id = $1`, aliya.id)
	path := clubPath(a.club) + "/organizers"
	add := func(as student, username string) response {
		return as.do("POST", path, `{"telegramUsername":"`+username+`"}`)
	}

	expect(t, "before", aliya.do("GET", clubPath(a.club), ""), 403, "forbidden")
	// With or without the @, in any case, and again changes nothing.
	for _, username := range []string{"@aliya_k", "ALIYA_K", "Aliya_K", "  @Aliya_K "} {
		club := found[clubBody](t, add(boss, username), 200)
		if club.names() != "Organizer, Aliya" {
			t.Errorf("after adding %q: %s", username, club.names())
		}
	}
	expect(t, "after", aliya.do("GET", clubPath(a.club), ""), 200, "")

	expect(t, "nobody has it", add(boss, "@nobody"), 404, "user_not_found")
	// A % or _ is not a pattern.
	expect(t, "a pattern", add(boss, "%"), 404, "user_not_found")
	for what, body := range map[string]string{
		"no field":    `{}`,
		"empty":       `{"telegramUsername":""}`,
		"only an @":   `{"telegramUsername":" @ "}`,
		"too long":    `{"telegramUsername":"` + strings.Repeat("a", 65) + `"}`,
		"a zero byte": `{"telegramUsername":"a\u0000"}`,
	} {
		expectFields(t, what, boss.do("POST", path, body), "telegramUsername")
	}
	for _, body := range []string{``, `{"telegramUsername":1}`, `{"username":"aliya_k"}`} {
		expect(t, body, boss.do("POST", path, body), 400, "invalid_request")
	}

	expect(t, "visitor", add(a.visitor(), "aliya_k"), 401, "unauthenticated")
	expect(t, "a student", add(a.student("Dana"), "aliya_k"), 403, "forbidden")
	unknown := clubPath(uuid.New()) + "/organizers"
	expect(t, "unknown club", boss.do("POST", unknown, `{"telegramUsername":"x"}`), 404, "club_not_found")
}

// Telegram usernames move between people.
func TestAddOrganizerFindsWhoeverHadTheUsernameLast(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	logins := accounts.New(a.pool)
	if _, err := logins.UpsertTelegramUser(a.ctx, 1, "captain", "Old Captain"); err != nil {
		t.Fatal(err)
	}
	if _, err := logins.UpsertTelegramUser(a.ctx, 2, "Captain", "New Captain"); err != nil {
		t.Fatal(err)
	}
	res := a.student("Organizer").do("POST", clubPath(a.club)+"/organizers", `{"telegramUsername":"@captain"}`)
	if club := found[clubBody](t, res, 200); club.names() != "Organizer, New Captain" {
		t.Errorf("organizers: %s", club.names())
	}
}

func TestRemoveOrganizer(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	boss, aliya := a.student("Organizer"), a.student("Aliya")
	a.exec(`INSERT INTO club_organizers (club_id, user_id) VALUES ($1, $2)`, a.club, aliya.id)
	remove := func(as student, who string) response {
		return as.do("DELETE", clubPath(a.club)+"/organizers/"+who, "")
	}

	expect(t, "visitor", remove(a.visitor(), aliya.id.String()), 401, "unauthenticated")
	expect(t, "a student", remove(a.student("Dana"), aliya.id.String()), 403, "forbidden")
	unknown := clubPath(uuid.New()) + "/organizers/" + aliya.id.String()
	expect(t, "unknown club", boss.do("DELETE", unknown, ""), 404, "club_not_found")

	// Removing someone who isn't an organizer succeeds and changes nothing.
	for _, who := range []string{uuid.NewString(), "somebody"} {
		if club := found[clubBody](t, remove(boss, who), 200); club.names() != "Organizer, Aliya" {
			t.Errorf("after removing %s: %s", who, club.names())
		}
	}
	if club := found[clubBody](t, remove(boss, aliya.id.String()), 200); club.names() != "Organizer" {
		t.Errorf("after removing Aliya: %s", club.names())
	}
	expect(t, "removed", aliya.do("GET", clubPath(a.club), ""), 403, "forbidden")
	expect(t, "the last one", remove(boss, boss.id.String()), 409, "last_organizer")

	// Leaving is allowed while someone else stays.
	a.exec(`INSERT INTO club_organizers (club_id, user_id) VALUES ($1, $2)`, a.club, aliya.id)
	if club := found[clubBody](t, remove(boss, boss.id.String()), 200); club.names() != "Aliya" {
		t.Errorf("after leaving: %s", club.names())
	}
	expect(t, "left", boss.do("GET", clubPath(a.club), ""), 403, "forbidden")
}

func TestOrganizersRemovingEachOtherAtOnce(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	boss, aliya := a.student("Organizer"), a.student("Aliya")
	a.exec(`INSERT INTO club_organizers (club_id, user_id) VALUES ($1, $2)`, a.club, aliya.id)
	remove := func(as, who student) func() response {
		return func() response { return as.do("DELETE", clubPath(a.club)+"/organizers/"+who.id.String(), "") }
	}

	answers := a.atOnce(`SELECT 1 FROM clubs WHERE id = $1 FOR UPDATE`, a.club,
		remove(boss, aliya), remove(aliya, boss))

	// The one who comes second is no organizer any more.
	if got := statuses(t, answers); !maps.Equal(got, map[string]int{"ok": 1, "forbidden": 1}) {
		t.Errorf("answers: %v", got)
	}
	if n := a.number(`SELECT count(*) FROM club_organizers WHERE club_id = $1`, a.club); n != 1 {
		t.Errorf("%d organizers left, want 1", n)
	}
}

func TestTheLastOrganizersLeavingAtOnce(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	boss, aliya := a.student("Organizer"), a.student("Aliya")
	a.exec(`INSERT INTO club_organizers (club_id, user_id) VALUES ($1, $2)`, a.club, aliya.id)
	leave := func(s student) func() response {
		return func() response { return s.do("DELETE", clubPath(a.club)+"/organizers/"+s.id.String(), "") }
	}

	answers := a.atOnce(`SELECT 1 FROM clubs WHERE id = $1 FOR UPDATE`, a.club, leave(boss), leave(aliya))

	if got := statuses(t, answers); !maps.Equal(got, map[string]int{"ok": 1, "last_organizer": 1}) {
		t.Errorf("answers: %v", got)
	}
	if n := a.number(`SELECT count(*) FROM club_organizers WHERE club_id = $1`, a.club); n != 1 {
		t.Errorf("%d organizers left, want 1", n)
	}
}
