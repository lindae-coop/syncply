package files

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeScan struct {
	mu    sync.Mutex
	calls []string
}

func (f *fakeScan) Scan(_ context.Context, folder, sub string) error {
	f.mu.Lock()
	f.calls = append(f.calls, folder+":"+sub)
	f.mu.Unlock()
	return nil
}

func (f *fakeScan) wait(t *testing.T, want string) {
	t.Helper()
	for range 100 {
		f.mu.Lock()
		ok := slices.Contains(f.calls, want)
		f.mu.Unlock()
		if ok {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("sen escaneo %q: %v", want, f.calls)
}

type env struct {
	s    *Service
	scan *fakeScan
	res  Resource
	out  string // directorio fóra do recurso
}

func newEnv(t *testing.T) *env {
	t.Helper()
	base := t.TempDir()
	res := Resource{SyncthingID: "f1", Path: filepath.Join(base, "recurso"), Write: true}
	out := filepath.Join(base, "fora")
	for _, d := range []string{res.Path, out, filepath.Join(res.Path, "docs"), filepath.Join(res.Path, ".stversions")} {
		os.MkdirAll(d, 0o755)
	}
	os.WriteFile(filepath.Join(out, "segredo"), []byte("non"), 0o644)
	os.WriteFile(filepath.Join(res.Path, "docs", "a.txt"), []byte("ola"), 0o644)
	os.WriteFile(filepath.Join(res.Path, ".stfolder"), nil, 0o644)
	os.WriteFile(filepath.Join(res.Path, ".syncthing.x.tmp"), nil, 0o644)
	os.WriteFile(filepath.Join(res.Path, "~syncthing~y.tmp"), nil, 0o644)
	os.WriteFile(filepath.Join(res.Path, "b.sync-conflict-20261202-101010-ABCDEFG.txt"), nil, 0o644)
	os.Symlink(out, filepath.Join(res.Path, "fuga"))
	os.Symlink(filepath.Join(out, "segredo"), filepath.Join(res.Path, "fuga.txt"))
	sc := &fakeScan{}
	s := New(sc)
	s.logf = t.Logf
	return &env{s: s, scan: sc, res: res, out: out}
}

func names(es []Entry) []string {
	var out []string
	for _, e := range es {
		out = append(out, e.Name)
	}
	return out
}

func TestCleanPathAndNames(t *testing.T) {
	for _, p := range []string{"..", "a/../b", "a//b", "./a", ".stversions/x", "a/.stfolder", "x/.syncthing.a.tmp", "a\x00"} {
		if _, err := CleanPath(p); err == nil {
			t.Errorf("CleanPath(%q) aceptado", p)
		}
	}
	for in, want := range map[string]string{"": "", "/": "", "/a/b/": "a/b", "a b/ç.txt": "a b/ç.txt"} {
		if got, err := CleanPath(in); err != nil || got != want {
			t.Errorf("CleanPath(%q) = %q, %v", in, got, err)
		}
	}
	for _, n := range []string{"", ".", "..", "a/b", `a\b`, "a:b", "a?", "fin.", "fin ", "tab\t", ".stfolder", "~syncthing~x", strings.Repeat("a", 201)} {
		if CheckName(n) == nil {
			t.Errorf("CheckName(%q) aceptado", n)
		}
	}
	for _, n := range []string{"Informe 2026.pdf", ".bashrc", "ñandú", "a.sync-conflict-x"} {
		if err := CheckName(n); err != nil {
			t.Errorf("CheckName(%q): %v", n, err)
		}
	}
}

func TestListHidesInternalsAndLinks(t *testing.T) {
	e := newEnv(t)
	es, err := e.s.List(e.res, "")
	if err != nil {
		t.Fatal(err)
	}
	if got := names(es); !slices.Equal(got, []string{"docs", "b.sync-conflict-20261202-101010-ABCDEFG.txt"}) {
		t.Fatalf("listaxe: %v", got)
	}
	if !es[1].Conflict || !es[0].Dir {
		t.Fatalf("marcas: %+v", es)
	}
	for _, p := range []string{"fuga", "fuga/segredo", "../fora", ".stversions"} {
		if _, err := e.s.List(e.res, p); err == nil {
			t.Errorf("List(%q) aceptado", p)
		}
	}
	if _, err := e.s.List(e.res, "docs/a.txt"); !errors.Is(err, ErrNotDir) {
		t.Errorf("List dun ficheiro: %v", err)
	}
}

func TestOpenStaysInside(t *testing.T) {
	e := newEnv(t)
	f, fi, err := e.s.Open(e.res, "docs/a.txt")
	if err != nil || fi.Size() != 3 {
		t.Fatal(err)
	}
	f.Close()
	for _, p := range []string{"fuga.txt", "fuga/segredo", "../fora/segredo", "docs", ".stfolder", ""} {
		if f, _, err := e.s.Open(e.res, p); err == nil {
			f.Close()
			t.Errorf("Open(%q) aceptado", p)
		}
	}
	// Unha ligazón nunha carpeta intermedia tampouco serve.
	os.Symlink(e.out, filepath.Join(e.res.Path, "docs", "dentro"))
	if f, _, err := e.s.Open(e.res, "docs/dentro/segredo"); err == nil {
		f.Close()
		t.Error("seguiu unha ligazón intermedia cara a fóra")
	}
}

func TestUploadNeverOverwrites(t *testing.T) {
	e := newEnv(t)
	got := []string{}
	for _, body := range []string{"un", "dous", "tres"} {
		n, err := e.s.Upload(e.res, "docs", "a.txt", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, n)
	}
	if !slices.Equal(got, []string{"a (2).txt", "a (3).txt", "a (4).txt"}) {
		t.Fatalf("nomes: %v", got)
	}
	if b, _ := os.ReadFile(filepath.Join(e.res.Path, "docs", "a.txt")); string(b) != "ola" {
		t.Fatal("sobrescribiu o orixinal")
	}
	if b, _ := os.ReadFile(filepath.Join(e.res.Path, "docs", "a (3).txt")); string(b) != "dous" {
		t.Fatal("contido")
	}
	e.scan.wait(t, "f1:docs/a (2).txt")
	// Sen temporais.
	des, _ := os.ReadDir(filepath.Join(e.res.Path, "docs"))
	for _, d := range des {
		if strings.HasPrefix(d.Name(), ".syncthing") {
			t.Fatalf("quedou o temporal %s", d.Name())
		}
	}
	if n, err := e.s.Upload(e.res, "", ".bashrc", strings.NewReader("x")); err != nil || n != ".bashrc" {
		t.Fatal(n, err)
	}
	if n, _ := e.s.Upload(e.res, "", ".bashrc", strings.NewReader("x")); n != ".bashrc (2)" {
		t.Fatal(n)
	}
	for _, c := range [][2]string{{"fuga", "x"}, {"", "../x"}, {"", ".stfolder"}, {"non-existe", "x"}, {"docs/a.txt", "x"}} {
		if _, err := e.s.Upload(e.res, c[0], c[1], strings.NewReader("x")); err == nil {
			t.Errorf("Upload(%q, %q) aceptado", c[0], c[1])
		}
	}
	if _, err := os.Stat(filepath.Join(e.out, "x")); err == nil {
		t.Fatal("escribiu fóra do recurso")
	}
}

// Unha subida que falla a medias non deixa nada.
func TestUploadFailureCleansUp(t *testing.T) {
	e := newEnv(t)
	_, err := e.s.Upload(e.res, "docs", "b.txt", io.MultiReader(strings.NewReader("metade"), errReader{}))
	if err == nil {
		t.Fatal("esperaba erro")
	}
	des, _ := os.ReadDir(filepath.Join(e.res.Path, "docs"))
	if len(des) != 1 {
		t.Fatalf("restos: %v", des)
	}
}

type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, errors.New("conexión cortada") }

func TestMkdirRenameMove(t *testing.T) {
	e := newEnv(t)
	s, res := e.s, e.res
	if err := s.Mkdir(res, "", "Nova"); err != nil {
		t.Fatal(err)
	}
	if err := s.Mkdir(res, "", "Nova"); !errors.Is(err, ErrExists) {
		t.Fatalf("Mkdir repetido: %v", err)
	}
	if err := s.Rename(res, "docs/a.txt", "b.txt"); err != nil {
		t.Fatal(err)
	}
	if err := s.Move(res, "docs/b.txt", "Nova"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(res.Path, "Nova", "b.txt")); err != nil {
		t.Fatal(err)
	}
	e.scan.wait(t, "f1:Nova")
	s.Upload(res, "docs", "b.txt", strings.NewReader("outro"))
	if err := s.Move(res, "docs/b.txt", "Nova"); !errors.Is(err, ErrExists) {
		t.Fatalf("mover sobre un existente: %v", err)
	}
	if err := s.Rename(res, "docs/b.txt", "../b.txt"); err == nil {
		t.Fatal("renomeou fóra da carpeta")
	}
	if err := s.Move(res, "Nova", "Nova/sub"); err == nil {
		t.Fatal("moveu unha carpeta dentro de si mesma")
	}
	s.Mkdir(res, "Nova", "sub")
	if err := s.Move(res, "Nova", "Nova/sub"); err == nil {
		t.Fatal("moveu unha carpeta dentro dunha subcarpeta súa")
	}
	if err := s.Move(res, "docs", "fuga"); err == nil {
		t.Fatal("moveu a unha ligazón cara a fóra")
	}
	if err := s.Rename(res, "fuga", "outra"); err == nil {
		t.Fatal("renomeou unha ligazón")
	}
	if err := s.Move(res, "docs/b.txt", ""); err != nil {
		t.Fatal(err)
	}
}

func TestReadOnly(t *testing.T) {
	e := newEnv(t)
	ro := e.res
	ro.Write = false
	if _, err := e.s.List(ro, "docs"); err != nil {
		t.Fatal(err)
	}
	for name, err := range map[string]error{
		"mkdir":  e.s.Mkdir(ro, "", "x"),
		"rename": e.s.Rename(ro, "docs/a.txt", "x"),
		"move":   e.s.Move(ro, "docs/a.txt", ""),
		"upload": func() error { _, err := e.s.Upload(ro, "", "x", strings.NewReader("")); return err }(),
		"trash":  func() error { _, err := e.s.Trash(ro, "docs/a.txt"); return err }(),
	} {
		if !errors.Is(err, ErrReadOnly) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestTrashAndPurge(t *testing.T) {
	e := newEnv(t)
	s, res := e.s, e.res
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	dst, err := s.Trash(res, "docs/a.txt")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(dst, ".stversions/papeleira/20261202-100000-") || !strings.HasSuffix(dst, "/docs/a.txt") {
		t.Fatalf("destino: %s", dst)
	}
	if b, err := os.ReadFile(filepath.Join(res.Path, dst)); err != nil || string(b) != "ola" {
		t.Fatal("non está na papeleira", err)
	}
	if _, err := os.Stat(filepath.Join(res.Path, "docs", "a.txt")); err == nil {
		t.Fatal("segue no sitio")
	}
	e.scan.wait(t, "f1:docs")
	// A carpeta enteira tamén.
	now = now.Add(20 * 24 * time.Hour)
	if _, err := s.Trash(res, "docs"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Trash(res, "fuga"); err == nil {
		t.Fatal("borrou unha ligazón")
	}
	if _, err := s.Trash(res, ""); err == nil {
		t.Fatal("borrou a raíz")
	}
	// A papeleira non se ve nin se pode tocar desde fóra.
	if _, err := s.List(res, TrashDir); err == nil {
		t.Fatal("a papeleira vese")
	}

	now = now.Add(15 * 24 * time.Hour) // primeiro borrado: 35 d; segundo: 15 d
	n, err := s.PurgeTrash(res, 30*24*time.Hour)
	if err != nil || n != 1 {
		t.Fatalf("purga: %d %v", n, err)
	}
	des, _ := os.ReadDir(filepath.Join(res.Path, TrashDir))
	if len(des) != 1 || !strings.HasPrefix(des[0].Name(), "20261222") {
		t.Fatalf("queda: %v", des)
	}
	if _, err := os.Stat(filepath.Join(e.out, "segredo")); err != nil {
		t.Fatal("a purga tocou fóra do recurso")
	}
	if n, err := s.PurgeTrash(Resource{Path: filepath.Join(t.TempDir(), "non-existe")}, time.Hour); n != 0 || err != nil {
		t.Fatal(n, err)
	}
}

func TestZip(t *testing.T) {
	e := newEnv(t)
	os.MkdirAll(filepath.Join(e.res.Path, "docs", "sub"), 0o755)
	os.WriteFile(filepath.Join(e.res.Path, "docs", "sub", ".bashrc"), []byte("b"), 0o644)
	os.WriteFile(filepath.Join(e.res.Path, "docs", ".stignore"), []byte("x"), 0o644)
	for _, c := range []struct {
		dir  string
		want []string
	}{
		{"docs", []string{"docs/a.txt", "docs/sub/", "docs/sub/.bashrc"}},
		{"", []string{"todo/b.sync-conflict-20261202-101010-ABCDEFG.txt", "todo/docs/", "todo/docs/a.txt", "todo/docs/sub/", "todo/docs/sub/.bashrc"}},
	} {
		var buf bytes.Buffer
		top := "docs"
		if c.dir == "" {
			top = "todo"
		}
		if err := e.s.Zip(context.Background(), e.res, c.dir, top, &buf); err != nil {
			t.Fatal(err)
		}
		zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, f := range zr.File {
			got = append(got, f.Name)
		}
		slices.Sort(got)
		if !slices.Equal(got, c.want) {
			t.Errorf("zip de %q: %v", c.dir, got)
		}
	}
	if err := e.s.Zip(context.Background(), e.res, "fuga", "x", io.Discard); err == nil {
		t.Fatal("zip dunha ligazón")
	}
}

func TestCreatesMissingResource(t *testing.T) {
	s := New(nil)
	res := Resource{Path: filepath.Join(t.TempDir(), "novo"), Write: true}
	if es, err := s.List(res, ""); err != nil || len(es) != 0 {
		t.Fatal(es, err)
	}
}
