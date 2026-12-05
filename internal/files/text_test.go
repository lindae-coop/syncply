package files

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReplace(t *testing.T) {
	e := newEnv(t)
	p := filepath.Join(e.res.Path, "docs", "a.txt")
	os.Chmod(p, 0o600)
	b, fi, err := e.s.ReadAll(e.res, "docs/a.txt", 100)
	if err != nil || string(b) != "ola" || fi.Size() != 3 {
		t.Fatal(b, err)
	}
	if _, _, err := e.s.ReadAll(e.res, "docs/a.txt", 2); !errors.Is(err, ErrTooBig) {
		t.Fatalf("límite: %v", err)
	}
	base := Hash(b)
	if err := e.s.Replace(e.res, "docs/a.txt", base, []byte("novo")); err != nil {
		t.Fatal(err)
	}
	e.scan.wait(t, "f1:docs/a.txt")
	if got, _ := os.ReadFile(p); string(got) != "novo" {
		t.Fatalf("contido: %q", got)
	}
	if fi, _ := os.Stat(p); fi.Mode().Perm() != 0o600 {
		t.Fatalf("permisos: %v", fi.Mode())
	}
	// A versión anterior, na papeleira.
	old, _ := filepath.Glob(filepath.Join(e.res.Path, TrashDir, "*", "docs", "a.txt"))
	if len(old) != 1 {
		t.Fatalf("papeleira: %v", old)
	}
	if got, _ := os.ReadFile(old[0]); string(got) != "ola" {
		t.Fatalf("versión anterior: %q", got)
	}
	// Coa versión vella como base: conflito e non se toca.
	if err := e.s.Replace(e.res, "docs/a.txt", base, []byte("pisado")); !errors.Is(err, ErrChanged) {
		t.Fatalf("conflito: %v", err)
	}
	if got, _ := os.ReadFile(p); string(got) != "novo" {
		t.Fatalf("sobrescribiu: %q", got)
	}
	// Sen temporais.
	des, _ := os.ReadDir(filepath.Join(e.res.Path, "docs"))
	for _, d := range des {
		if strings.HasPrefix(d.Name(), ".syncthing.web") {
			t.Fatal("quedou un temporal")
		}
	}
	// Só lectura, ligazóns cara a fóra, internos.
	ro := e.res
	ro.Write = false
	if err := e.s.Replace(ro, "docs/a.txt", Hash([]byte("novo")), nil); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("só lectura: %v", err)
	}
	if err := e.s.Replace(e.res, "fuga.txt", Hash([]byte("non")), []byte("x")); err == nil {
		t.Fatal("escribiu fóra polo enlace")
	}
	if got, _ := os.ReadFile(filepath.Join(e.out, "segredo")); string(got) != "non" {
		t.Fatal("cambiou o de fóra")
	}
	if err := e.s.Replace(e.res, ".stfolder", Hash(nil), []byte("x")); !errors.Is(err, ErrBadName) {
		t.Fatalf(".stfolder: %v", err)
	}
}

func TestCreate(t *testing.T) {
	e := newEnv(t)
	if err := e.s.Create(e.res, "docs", "novo.md", []byte("# Ola\n")); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(e.res.Path, "docs", "novo.md")); string(got) != "# Ola\n" {
		t.Fatalf("contido: %q", got)
	}
	if err := e.s.Create(e.res, "docs", "a.txt", nil); !errors.Is(err, ErrExists) {
		t.Fatalf("existente: %v", err)
	}
	if got, _ := os.ReadFile(filepath.Join(e.res.Path, "docs", "a.txt")); string(got) != "ola" {
		t.Fatal("sobrescribiu")
	}
	if err := e.s.Create(e.res, "fuga", "x.txt", nil); err == nil {
		t.Fatal("creou fóra polo enlace")
	}
	if err := e.s.Create(e.res, "", "mal:nome.txt", nil); !errors.Is(err, ErrBadName) {
		t.Fatalf("nome: %v", err)
	}
}
