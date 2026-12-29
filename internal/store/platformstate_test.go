package store

import (
	"errors"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	lstore "github.com/CappyT/go-linkedin/store"
	ltransport "github.com/CappyT/go-linkedin/transport"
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
	if err := NewPlatformState[rstore.State](first, "reddit").Save(t.Context(), want); err != nil {
		t.Fatalf("Save: %v", err)
	}
	first.Close()

	d := open(t, path)
	got, err := NewPlatformState[rstore.State](d, "reddit").Load(t.Context())
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("loaded state = %+v, want %+v", got, want)
	}
	other, err := NewPlatformState[lstore.State](d, "linkedin").Load(t.Context())
	if err != nil || !reflect.DeepEqual(other, &lstore.State{}) {
		t.Errorf("another Platform loads %+v, %v; want an empty state", other, err)
	}
}

func TestPlatformStatesOfTwoPlatformsShareADatabase(t *testing.T) {
	d := open(t, filepath.Join(t.TempDir(), "reach.db"))
	reddit := NewPlatformState[rstore.State](d, "reddit")
	linkedin := NewPlatformState[lstore.State](d, "linkedin")
	wantReddit := &rstore.State{AnonLoid: "anon-loid"}
	wantLinkedIn := &lstore.State{
		Identity: ltransport.Identity{UDID: "fake-udid"},
		Accounts: map[string]lstore.Account{"main": {Username: "main", MemberID: "ACoAAFAKE", Liat: "fake-cookie"}},
	}
	if err := reddit.Save(t.Context(), wantReddit); err != nil {
		t.Fatal(err)
	}
	if err := linkedin.Save(t.Context(), wantLinkedIn); err != nil {
		t.Fatal(err)
	}
	if got, err := reddit.Load(t.Context()); err != nil || !reflect.DeepEqual(got, wantReddit) {
		t.Errorf("reddit state = %+v, %v; want %+v", got, err, wantReddit)
	}
	if got, err := linkedin.Load(t.Context()); err != nil || !reflect.DeepEqual(got, wantLinkedIn) {
		t.Errorf("linkedin state = %+v, %v; want %+v", got, err, wantLinkedIn)
	}
}

func TestPlatformStateRemembersAFailedSave(t *testing.T) {
	d, err := Open(t.Context(), filepath.Join(t.TempDir(), "reach.db"))
	if err != nil {
		t.Fatal(err)
	}
	ps := NewPlatformState[rstore.State](d, "reddit")
	d.Close()
	if err := ps.Save(t.Context(), &rstore.State{}); !errors.Is(err, ErrNotSaved) {
		t.Fatalf("Save on a closed database = %v, want ErrNotSaved", err)
	}
	if ps.SaveFailedAt().IsZero() {
		t.Error("SaveFailedAt is zero after a failed save")
	}
}
