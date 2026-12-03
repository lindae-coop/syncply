package pairing

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/lindae-coop/syncply/internal/store"
)

func sampleState() *State {
	t0 := time.Date(2026, 11, 20, 10, 30, 0, 123456789, time.UTC)
	return &State{
		Users: map[string]*UserState{
			"alice": {Secret: "ABCDEFGH", LastOTPCounter: 59_000_123, Devices: []Device{
				{ID: "ZZZ-2", Name: "portátil", AddedAt: t0, TokenHash: "h2"},
				{ID: "AAA-1", Name: "sobremesa", AddedAt: t0.Add(time.Hour), TokenHash: "h1"},
			}},
			"bob":   {Failures: 3, LockedUntil: t0.Add(5 * time.Minute), Devices: []Device{}},
			"carol": {Secret: "XYZ"},
		},
		Folders: []string{"sftpgo-folder-comun", "sftpgo-home-alice"},
	}
}

// normalize iguala nil e baleiro nas listas de equipos (JSON e SQL difiren).
func normalize(s *State) *State {
	for _, us := range s.Users {
		if len(us.Devices) == 0 {
			us.Devices = nil
		}
	}
	return s
}

func openDB(t *testing.T) SQLStore {
	t.Helper()
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "syncply.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return SQLStore{db.DB}
}

func TestSQLStoreRoundTrip(t *testing.T) {
	ctx := context.Background()
	q := openDB(t)
	empty, err := q.Load(ctx)
	if err != nil || !empty.empty() {
		t.Fatalf("BD nova: %+v %v", empty, err)
	}
	want := sampleState()
	if err := q.Save(ctx, want); err != nil {
		t.Fatal(err)
	}
	got, err := q.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(normalize(got), normalize(sampleState())) {
		t.Fatalf("diferente:\n%+v\n%+v", got, want)
	}

	// Gardar outra vez substitúe (sen restos do anterior).
	want.Users = map[string]*UserState{"dan": {Secret: "S"}}
	want.Folders = nil
	if err := q.Save(ctx, want); err != nil {
		t.Fatal(err)
	}
	got, _ = q.Load(ctx)
	if len(got.Users) != 1 || got.Users["dan"] == nil || len(got.Folders) != 0 {
		t.Fatalf("restos: %+v", got)
	}
}

func TestSQLStoreDuplicateDeviceRollsBack(t *testing.T) {
	ctx := context.Background()
	q := openDB(t)
	q.Save(ctx, sampleState())
	bad := sampleState()
	bad.Users["carol"].Devices = []Device{{ID: "AAA-1", Name: "x", TokenHash: "h"}}
	if err := q.Save(ctx, bad); err == nil {
		t.Fatal("aceptou un equipo en dous usuarios")
	}
	got, _ := q.Load(ctx)
	if !reflect.DeepEqual(normalize(got), normalize(sampleState())) {
		t.Fatal("un Save fallido cambiou o estado")
	}
}
