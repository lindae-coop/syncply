// Package files fai as operacións sobre os ficheiros dun recurso (un
// directorio que tamén sincroniza o Syncthing do servidor). Úsano a web de
// ficheiros e, máis adiante, as ligazóns públicas ou WebDAV.
//
// Seguridade: cada operación abre o recurso con os.Root, así que ningunha
// ruta (nin ligazón simbólica) pode saír del. As rutas son relativas, con
// "/", e validanse compoñente a compoñente (CleanPath).
//
// Convivencia con Syncthing:
//   - os ficheiros internos de Syncthing nin se mostran nin se poden tocar;
//   - as subidas escriben nun temporal .syncthing.*.tmp (Syncthing ignóraos)
//     e créase o nome final sen sobrescribir nada;
//   - borrar move á papeleira (.stversions/papeleira/<data>/…, que Syncthing
//     tampouco sincroniza): o versionado de Syncthing non garda os cambios
//     feitos no propio servidor;
//   - despois de cada cambio pídese un escaneo da ruta (Notify), para non
//     esperar polo vixiante de ficheiros.
package files

import (
	"archive/zip"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

var (
	ErrBadName  = errors.New("nome non válido")
	ErrExists   = errors.New("xa existe")
	ErrNotFound = errors.New("non existe")
	ErrReadOnly = errors.New("só lectura")
	ErrNotDir   = errors.New("non é unha carpeta")
)

// Resource é o que precisa este paquete dun recurso.
type Resource struct {
	SyncthingID string // para pedir escaneos
	Path        string // directorio absoluto
	Write       bool
}

// Scanner pide a Syncthing que escanee unha ruta (stapi.Client.Scan).
type Scanner interface {
	Scan(ctx context.Context, folder, sub string) error
}

type Service struct {
	scan Scanner // nil: sen avisos (o vixiante de Syncthing acabará vendo os cambios)
	now  func() time.Time
	logf func(string, ...any)
}

func New(scan Scanner) *Service {
	return &Service{scan: scan, now: time.Now, logf: log.Printf}
}

// TrashDir é a papeleira dentro de cada recurso.
const TrashDir = ".stversions/papeleira"

// Hidden: nomes internos de Syncthing, que nin se mostran nin se aceptan.
func Hidden(name string) bool {
	switch name {
	case ".stfolder", ".stversions", ".stignore":
		return true
	}
	return strings.HasPrefix(name, "~syncthing~") ||
		(strings.HasPrefix(name, ".syncthing.") && strings.HasSuffix(name, ".tmp"))
}

// Conflict: copia de conflito creada por Syncthing.
func Conflict(name string) bool { return strings.Contains(name, ".sync-conflict-") }

// CheckName valida un nome novo (un compoñente). Rexeita o que Windows non
// admite, porque os equipos con Windows non o poderían sincronizar.
func CheckName(name string) error {
	if name == "" || name == "." || name == ".." || len(name) > 200 || !utf8.ValidString(name) {
		return ErrBadName
	}
	if strings.ContainsAny(name, "/\\<>:\"|?*") || strings.HasSuffix(name, ".") || strings.HasSuffix(name, " ") {
		return fmt.Errorf("%w: sen / \\ < > : \" | ? * nin punto ou espazo ao final", ErrBadName)
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return ErrBadName
		}
	}
	if Hidden(name) {
		return fmt.Errorf("%w: reservado para Syncthing", ErrBadName)
	}
	return nil
}

// CleanPath valida unha ruta relativa ("" é a raíz do recurso) e devólvea
// sen "/" ao principio nin ao final.
func CleanPath(p string) (string, error) {
	p = strings.Trim(p, "/")
	if p == "" {
		return "", nil
	}
	for _, c := range strings.Split(p, "/") {
		if c == "" || c == "." || c == ".." || Hidden(c) || strings.ContainsRune(c, 0) || !utf8.ValidString(c) {
			return "", ErrBadName
		}
	}
	return p, nil
}

// rootName é o nome para os.Root ("." para a raíz).
func rootName(p string) string {
	if p == "" {
		return "."
	}
	return p
}

func open(res Resource) (*os.Root, error) {
	r, err := os.OpenRoot(res.Path)
	if errors.Is(err, fs.ErrNotExist) {
		// O Syncthing do servidor aínda non o creou (recurso novo).
		if err := os.MkdirAll(res.Path, 0o755); err != nil {
			return nil, err
		}
		r, err = os.OpenRoot(res.Path)
	}
	return r, err
}

func mapErr(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, fs.ErrNotExist):
		return ErrNotFound
	case errors.Is(err, fs.ErrExist):
		return ErrExists
	}
	return err
}

// Notify pide a Syncthing que escanee as rutas (sen esperar).
func (s *Service) Notify(res Resource, paths ...string) {
	if s.scan == nil || res.SyncthingID == "" {
		return
	}
	for _, p := range slices.Compact(slices.Sorted(slices.Values(paths))) {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			if err := s.scan.Scan(ctx, res.SyncthingID, p); err != nil {
				s.logf("files: escaneo de %s/%s: %v", res.SyncthingID, p, err)
			}
		}()
	}
}

type Entry struct {
	Name     string
	Dir      bool
	Size     int64
	ModTime  time.Time
	Conflict bool
}

// List devolve o contido da carpeta dir (carpetas primeiro, por nome), sen
// os ficheiros internos de Syncthing nin ligazóns simbólicas.
func (s *Service) List(res Resource, dir string) ([]Entry, error) {
	dir, err := CleanPath(dir)
	if err != nil {
		return nil, err
	}
	r, err := open(res)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	if err := dirOf(r, dir); err != nil {
		return nil, err
	}
	des, err := fs.ReadDir(r.FS(), rootName(dir))
	if err != nil {
		return nil, mapErr(err)
	}
	var out []Entry
	for _, de := range des {
		if Hidden(de.Name()) || !(de.Type().IsRegular() || de.IsDir()) {
			continue
		}
		info, err := de.Info()
		if err != nil {
			continue // borrado mentres tanto
		}
		out = append(out, Entry{Name: de.Name(), Dir: de.IsDir(), Size: info.Size(), ModTime: info.ModTime(), Conflict: Conflict(de.Name())})
	}
	slices.SortFunc(out, func(a, b Entry) int {
		if a.Dir != b.Dir {
			if a.Dir {
				return -1
			}
			return 1
		}
		if c := strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); c != 0 {
			return c
		}
		return strings.Compare(a.Name, b.Name)
	})
	return out, nil
}

// Stat devolve a información de p (sen seguir ligazóns: unha ligazón non é
// nin ficheiro nin carpeta).
func (s *Service) Stat(res Resource, p string) (fs.FileInfo, error) {
	p, err := CleanPath(p)
	if err != nil {
		return nil, err
	}
	r, err := open(res)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	fi, err := r.Lstat(rootName(p))
	if err != nil {
		return nil, mapErr(err)
	}
	if !fi.Mode().IsRegular() && !fi.IsDir() {
		return nil, ErrNotFound
	}
	return fi, nil
}

// Open abre o ficheiro p para lelo.
func (s *Service) Open(res Resource, p string) (*os.File, fs.FileInfo, error) {
	p, err := CleanPath(p)
	if err != nil || p == "" {
		return nil, nil, ErrBadName
	}
	r, err := open(res)
	if err != nil {
		return nil, nil, err
	}
	defer r.Close()
	if fi, err := r.Lstat(p); err != nil {
		return nil, nil, mapErr(err)
	} else if !fi.Mode().IsRegular() {
		return nil, nil, ErrNotFound
	}
	f, err := r.Open(p)
	if err != nil {
		return nil, nil, mapErr(err)
	}
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		f.Close()
		return nil, nil, ErrNotFound
	}
	return f, fi, nil
}

func checkWrite(res Resource) error {
	if !res.Write {
		return ErrReadOnly
	}
	return nil
}

// dirOf comproba que dir é unha carpeta do recurso.
func dirOf(r *os.Root, dir string) error {
	fi, err := r.Lstat(rootName(dir))
	if err != nil {
		return mapErr(err)
	}
	if !fi.IsDir() {
		return ErrNotDir
	}
	return nil
}

// Mkdir crea a carpeta name dentro de dir.
func (s *Service) Mkdir(res Resource, dir, name string) error {
	if err := checkWrite(res); err != nil {
		return err
	}
	dir, err := CleanPath(dir)
	if err != nil {
		return err
	}
	if err := CheckName(name); err != nil {
		return err
	}
	r, err := open(res)
	if err != nil {
		return err
	}
	defer r.Close()
	if err := dirOf(r, dir); err != nil {
		return err
	}
	if err := r.Mkdir(path.Join(dir, name), 0o755); err != nil {
		return mapErr(err)
	}
	s.Notify(res, dir)
	return nil
}

func randHex(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// freeName devolve name ou "base (N).ext" se xa existe.
func freeName(r *os.Root, dir, name string) string {
	ext := path.Ext(name)
	base := strings.TrimSuffix(name, ext)
	if base == "" { // ".bashrc"
		base, ext = name, ""
	}
	cand := name
	for i := 2; ; i++ {
		if _, err := r.Lstat(path.Join(dir, cand)); errors.Is(err, fs.ErrNotExist) {
			return cand
		}
		cand = fmt.Sprintf("%s (%d)%s", base, i, ext)
	}
}

// Upload garda o contido de src como dir/name e devolve o nome final: se
// xa existe, "nome (2).ext" (nunca sobrescribe).
func (s *Service) Upload(res Resource, dir, name string, src io.Reader) (string, error) {
	if err := checkWrite(res); err != nil {
		return "", err
	}
	dir, err := CleanPath(dir)
	if err != nil {
		return "", err
	}
	if err := CheckName(name); err != nil {
		return "", err
	}
	r, err := open(res)
	if err != nil {
		return "", err
	}
	defer r.Close()
	if err := dirOf(r, dir); err != nil {
		return "", err
	}
	tmp := path.Join(dir, ".syncthing.web-"+randHex(8)+".tmp")
	f, err := r.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return "", err
	}
	defer r.Remove(tmp) // tras o Link, ou se algo falla
	if _, err := io.Copy(f, src); err != nil {
		f.Close()
		return "", err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return "", err
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	// Link falla se o destino existe: se outro o creou entre freeName e
	// Link, próbase co seguinte nome.
	for range 20 {
		final := freeName(r, dir, name)
		err = r.Link(tmp, path.Join(dir, final))
		if err == nil {
			s.Notify(res, path.Join(dir, final))
			return final, nil
		}
		if !errors.Is(err, fs.ErrExist) {
			return "", err
		}
	}
	return "", err
}

// Rename cambia o nome de p (ficheiro ou carpeta) a newName na mesma carpeta.
func (s *Service) Rename(res Resource, p, newName string) error {
	if err := checkWrite(res); err != nil {
		return err
	}
	p, err := CleanPath(p)
	if err != nil || p == "" {
		return ErrBadName
	}
	if err := CheckName(newName); err != nil {
		return err
	}
	return s.move(res, p, path.Join(path.Dir(p), newName))
}

// Move leva p á carpeta destDir (do mesmo recurso), co mesmo nome.
func (s *Service) Move(res Resource, p, destDir string) error {
	if err := checkWrite(res); err != nil {
		return err
	}
	p, err := CleanPath(p)
	if err != nil || p == "" {
		return ErrBadName
	}
	if destDir, err = CleanPath(destDir); err != nil {
		return err
	}
	if destDir == p || strings.HasPrefix(destDir+"/", p+"/") {
		return fmt.Errorf("%w: non se pode mover unha carpeta dentro de si mesma", ErrBadName)
	}
	return s.move(res, p, path.Join(destDir, path.Base(p)))
}

func (s *Service) move(res Resource, from, to string) error {
	to = strings.TrimPrefix(path.Clean("/"+to), "/")
	if from == to {
		return nil
	}
	r, err := open(res)
	if err != nil {
		return err
	}
	defer r.Close()
	if fi, err := r.Lstat(from); err != nil {
		return mapErr(err)
	} else if !fi.Mode().IsRegular() && !fi.IsDir() {
		return ErrNotFound
	}
	if err := dirOf(r, path.Dir(to)); err != nil {
		return err
	}
	// Non sobrescribir (rename substituiría o destino). Pode haber unha
	// carreira coa comprobación; Syncthing gardaría o substituído nos
	// outros equipos como cambio, non como perda silenciosa no servidor.
	if _, err := r.Lstat(to); err == nil {
		return ErrExists
	}
	if err := r.Rename(from, to); err != nil {
		return mapErr(err)
	}
	s.Notify(res, path.Dir(from), path.Dir(to))
	return nil
}

// Trash move p á papeleira do recurso. Devolve a ruta na papeleira.
func (s *Service) Trash(res Resource, p string) (string, error) {
	if err := checkWrite(res); err != nil {
		return "", err
	}
	p, err := CleanPath(p)
	if err != nil || p == "" {
		return "", ErrBadName
	}
	r, err := open(res)
	if err != nil {
		return "", err
	}
	defer r.Close()
	if fi, err := r.Lstat(p); err != nil {
		return "", mapErr(err)
	} else if !fi.Mode().IsRegular() && !fi.IsDir() {
		return "", ErrNotFound
	}
	dst := s.trashPath(p)
	if err := r.MkdirAll(path.Dir(dst), 0o755); err != nil {
		return "", err
	}
	if err := r.Rename(p, dst); err != nil {
		return "", mapErr(err)
	}
	s.Notify(res, path.Dir(p))
	return dst, nil
}

// trashPath é onde vai p na papeleira: un directorio por borrado (data +
// aleatorio) que conserva a ruta orixinal.
func (s *Service) trashPath(p string) string {
	return path.Join(TrashDir, s.now().UTC().Format("20060102-150405")+"-"+randHex(3), p)
}

// PurgeTrash borra da papeleira do recurso os borrados de hai máis de maxAge.
func (s *Service) PurgeTrash(res Resource, maxAge time.Duration) (int, error) {
	r, err := os.OpenRoot(res.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	defer r.Close()
	des, err := fs.ReadDir(r.FS(), TrashDir)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	limit := s.now().Add(-maxAge)
	n := 0
	for _, de := range des {
		name := de.Name()
		if len(name) < 15 {
			continue
		}
		t, err := time.Parse("20060102-150405", name[:15])
		if err != nil || t.After(limit) {
			continue
		}
		if err := r.RemoveAll(path.Join(TrashDir, name)); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// Zip escribe en w un zip coa carpeta dir (sen ficheiros internos de
// Syncthing nin ligazóns). Os nomes van dentro dunha carpeta co nome de
// top.
func (s *Service) Zip(ctx context.Context, res Resource, dir, top string, w io.Writer) error {
	dir, err := CleanPath(dir)
	if err != nil {
		return err
	}
	r, err := open(res)
	if err != nil {
		return err
	}
	defer r.Close()
	if err := dirOf(r, dir); err != nil {
		return err
	}
	zw := zip.NewWriter(w)
	fsys := r.FS()
	err = fs.WalkDir(fsys, rootName(dir), func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // borrado mentres tanto
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if Hidden(d.Name()) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		var rel string
		switch {
		case p == rootName(dir):
		case dir == "":
			rel = p
		default:
			rel = strings.TrimPrefix(p, dir+"/")
		}
		name := path.Join(top, rel)
		info, err := d.Info()
		if err != nil {
			return nil
		}
		switch {
		case d.IsDir():
			if rel == "" {
				return nil
			}
			hdr := &zip.FileHeader{Name: name + "/", Modified: info.ModTime()}
			_, err := zw.CreateHeader(hdr)
			return err
		case d.Type().IsRegular():
			hdr, err := zip.FileInfoHeader(info)
			if err != nil {
				return err
			}
			hdr.Name, hdr.Method = name, zip.Deflate
			out, err := zw.CreateHeader(hdr)
			if err != nil {
				return err
			}
			f, err := fsys.Open(p)
			if err != nil {
				return nil
			}
			defer f.Close()
			_, err = io.Copy(out, f)
			return err
		}
		return nil
	})
	if err != nil {
		return err
	}
	return zw.Close()
}

// DirSize suma o tamaño dos ficheiros da carpeta dir (sen os internos de
// Syncthing). Para en canto pasa de limit (e devolve o que leva).
func (s *Service) DirSize(res Resource, dir string, limit int64) (int64, error) {
	dir, err := CleanPath(dir)
	if err != nil {
		return 0, err
	}
	r, err := open(res)
	if err != nil {
		return 0, err
	}
	defer r.Close()
	if err := dirOf(r, dir); err != nil {
		return 0, err
	}
	var total int64
	errStop := errors.New("límite")
	err = fs.WalkDir(r.FS(), rootName(dir), func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if Hidden(d.Name()) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.Type().IsRegular() {
			if info, err := d.Info(); err == nil {
				total += info.Size()
			}
			if total > limit {
				return errStop
			}
		}
		return nil
	})
	if err != nil && !errors.Is(err, errStop) {
		return total, err
	}
	return total, nil
}
