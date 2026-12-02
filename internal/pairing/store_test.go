package pairing

import (
	"context"
	"os"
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

func TestImportJSONState(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")

	// Sen state.json: nada.
	q := openDB(t)
	if err := ImportJSONState(ctx, path, q); err != nil {
		t.Fatal(err)
	}

	if err := (JSONStore{path}).Save(ctx, sampleState()); err != nil {
		t.Fatal(err)
	}
	if err := ImportJSONState(ctx, path, q); err != nil {
		t.Fatal(err)
	}
	got, _ := q.Load(ctx)
	if !reflect.DeepEqual(normalize(got), normalize(sampleState())) {
		t.Fatalf("importado diferente: %+v", got)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("state.json segue no sitio")
	}
	if _, err := os.Stat(path + ImportedSuffix); err != nil {
		t.Fatal(err)
	}

	// Un state.json novo cunha BD con datos non se importa nin se move.
	other := &State{Users: map[string]*UserState{"eve": {Secret: "E"}}}
	(JSONStore{path}).Save(ctx, other)
	if err := ImportJSONState(ctx, path, q); err != nil {
		t.Fatal(err)
	}
	got, _ = q.Load(ctx)
	if got.Users["eve"] != nil {
		t.Fatal("sobrescribiu a BD")
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal("moveu un state.json que non importou")
	}
}

// Un state.json real de v0.5.x (formato do JSON) impórtase tal cal.
func TestImportJSONStateFormat(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "state.json")
	os.WriteFile(path, []byte(`{
  "users": {
    "alice": {
      "secret": "JBSWY3DPEHPK3PXP",
      "lastOtpCounter": 59012345,
      "failures": 0,
      "devices": [
        {"id": "MFZWI3D-BONSGYC", "name": "portátil", "addedAt": "2026-11-21T09:12:33.123456Z", "tokenHash": "abc"}
      ]
    },
    "bob": {"lastOtpCounter": 0, "failures": 2, "lockedUntil": "2026-11-22T10:00:00Z", "devices": null}
  },
  "folders": ["sftpgo-home-alice"]
}`), 0o600)
	q := openDB(t)
	if err := ImportJSONState(ctx, path, q); err != nil {
		t.Fatal(err)
	}
	got, _ := q.Load(ctx)
	a := got.Users["alice"]
	if a == nil || a.Secret != "JBSWY3DPEHPK3PXP" || a.LastOTPCounter != 59012345 || len(a.Devices) != 1 ||
		a.Devices[0].Name != "portátil" || a.Devices[0].AddedAt.Nanosecond() != 123456000 {
		t.Fatalf("alice: %+v", a)
	}
	if b := got.Users["bob"]; b == nil || b.Failures != 2 || !b.LockedUntil.Equal(time.Date(2026, 11, 22, 10, 0, 0, 0, time.UTC)) {
		t.Fatalf("bob: %+v", b)
	}
	if !reflect.DeepEqual(got.Folders, []string{"sftpgo-home-alice"}) {
		t.Fatalf("carpetas: %v", got.Folders)
	}
}
