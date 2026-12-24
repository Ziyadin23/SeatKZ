package clubs_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/google/uuid"

	"github.com/Ziyadin23/SeatKZ/internal/accounts"
	"github.com/Ziyadin23/SeatKZ/internal/clubs"
	"github.com/Ziyadin23/SeatKZ/internal/testdb"
)

// The rules are tested through HTTP in internal/httpapi, races included. Here is
// what another caller of this package relies on.
func TestClubsAndTheirOrganizers(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	pool := testdb.New(t)
	logins, s := accounts.New(pool), clubs.New(pool)
	dana, err := logins.UpsertTelegramUser(ctx, 1, "dana", "Dana")
	if err != nil {
		t.Fatal(err)
	}
	aliya, err := logins.UpsertTelegramUser(ctx, 2, "aliya", "Aliya")
	if err != nil {
		t.Fatal(err)
	}

	club, err := s.Create(ctx, dana.ID, " Chess Club ")
	if err != nil || club.Name != "Chess Club" || club.ID == uuid.Nil || club.Organizers != nil {
		t.Fatalf("%+v %v", club, err)
	}
	refused := func(what string, got, want error) {
		t.Helper()
		if !errors.Is(got, want) {
			t.Errorf("%s: %v, want %v", what, got, want)
		}
	}
	_, err = s.Create(ctx, aliya.ID, "CHESS club")
	refused("same name", err, clubs.ErrNameTaken)
	_, err = s.Create(ctx, aliya.ID, "x")
	refused("short name", err, clubs.ErrInvalidName)
	_, err = s.Create(ctx, aliya.ID, "\u200b\u200b\u200b")
	refused("invisible name", err, clubs.ErrInvalidName)
	// Names that differ only in the white space between their words look the same.
	for _, name := range []string{"Chess  Club", "Chess\u00a0Club", "chess\tclub", "Chess\nClub"} {
		_, err = s.Create(ctx, aliya.ID, name)
		refused(fmt.Sprintf("same name as %q", name), err, clubs.ErrNameTaken)
	}

	refused("organizer", s.CheckOrganizer(ctx, club.ID, dana.ID), nil)
	refused("stranger", s.CheckOrganizer(ctx, club.ID, aliya.ID), clubs.ErrNotOrganizer)
	refused("no club", s.CheckOrganizer(ctx, uuid.New(), dana.ID), clubs.ErrClubNotFound)
	_, err = s.Get(ctx, uuid.New())
	refused("get no club", err, clubs.ErrClubNotFound)

	_, err = s.AddOrganizer(ctx, club.ID, aliya.ID, "aliya")
	refused("added by a stranger", err, clubs.ErrNotOrganizer)
	_, err = s.AddOrganizer(ctx, uuid.New(), dana.ID, "aliya")
	refused("added to no club", err, clubs.ErrClubNotFound)
	_, err = s.AddOrganizer(ctx, club.ID, dana.ID, "@")
	refused("no name", err, clubs.ErrInvalidUsername)
	_, err = s.AddOrganizer(ctx, club.ID, dana.ID, "arman")
	refused("unknown name", err, clubs.ErrUserNotFound)

	// "Copy link" in Telegram gives the first of these. Adding her again changes nothing.
	for _, link := range []string{"https://t.me/Aliya", " t.me/aliya "} {
		if _, err := s.AddOrganizer(ctx, club.ID, dana.ID, link); err != nil {
			t.Errorf("%q: %v", link, err)
		}
	}
	_, err = s.AddOrganizer(ctx, club.ID, dana.ID, "https://t.me/")
	refused("a link to nobody", err, clubs.ErrInvalidUsername)

	got, err := s.AddOrganizer(ctx, club.ID, dana.ID, "@ALIYA")
	want := []clubs.Organizer{
		{ID: dana.ID, Name: "Dana", TelegramUsername: "dana"},
		{ID: aliya.ID, Name: "Aliya", TelegramUsername: "aliya"},
	}
	if err != nil || got.ID != club.ID || got.Name != "Chess Club" || len(got.Organizers) != 2 ||
		got.Organizers[0] != want[0] || got.Organizers[1] != want[1] {
		t.Fatalf("%+v %v", got, err)
	}

	got, err = s.RemoveOrganizer(ctx, club.ID, aliya.ID, dana.ID)
	if err != nil || len(got.Organizers) != 1 || got.Organizers[0] != want[1] {
		t.Fatalf("%+v %v", got, err)
	}
	_, err = s.RemoveOrganizer(ctx, club.ID, dana.ID, aliya.ID)
	refused("removed by someone who has left", err, clubs.ErrNotOrganizer)
	_, err = s.RemoveOrganizer(ctx, club.ID, aliya.ID, aliya.ID)
	refused("the last one leaves", err, clubs.ErrLastOrganizer)
}
