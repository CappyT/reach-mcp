package store

import (
	"errors"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	rstore "github.com/CappyT/go-reddit/store"
	"github.com/CappyT/go-reddit/transport"
)

func TestPlatformStateSurvivesReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "reach.db")
	id, err := transport.NewIdentity()
	if err != nil {
		t.Fatal(err)
	}
	want := &rstore.State{
		Identity: id,
		AnonLoid: "anon-loid",
		Accounts: map[string]rstore.Account{
			"JDoe42": {
				Username:      "JDoe42",
				AccountID:     "t2_1w72",
				SessionCookie: "reddit_session=cookie",
				Loid:          "user-loid",
				Token:         &rstore.CachedToken{AccessToken: "jwt", ExpiresAt: time.Date(2026, 11, 12, 0, 0, 0, 0, time.UTC)},
				UpdatedAt:     time.Date(2026, 11, 11, 0, 0, 0, 0, time.UTC),
			},
		},
	}

	first, err := Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	if err := first.PlatformState("reddit").Save(t.Context(), want); err != nil {
		t.Fatalf("Save: %v", err)
	}
	first.Close()

	d := open(t, path)
	got, err := d.PlatformState("reddit").Load(t.Context())
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("loaded state = %+v, want %+v", got, want)
	}
	other, err := d.PlatformState("linkedin").Load(t.Context())
	if err != nil || !reflect.DeepEqual(other, &rstore.State{}) {
		t.Errorf("another Platform loads %+v, %v; want an empty state", other, err)
	}
}

func TestPlatformStateRemembersAFailedSave(t *testing.T) {
	d, err := Open(t.Context(), filepath.Join(t.TempDir(), "reach.db"))
	if err != nil {
		t.Fatal(err)
	}
	ps := d.PlatformState("reddit")
	d.Close()
	if err := ps.Save(t.Context(), &rstore.State{}); !errors.Is(err, ErrNotSaved) {
		t.Fatalf("Save on a closed database = %v, want ErrNotSaved", err)
	}
	if ps.SaveFailedAt().IsZero() {
		t.Error("SaveFailedAt is zero after a failed save")
	}
}
