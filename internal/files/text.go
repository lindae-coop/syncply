package files

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
)

var (
	ErrTooBig  = errors.New("demasiado grande")
	ErrChanged = errors.New("cambiou desde que se abriu")
)

// Hash é o SHA-256 (hex) dun contido: identifica a versión que se editou.
func Hash(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// ReadAll le o ficheiro p enteiro se non pasa de max bytes (ErrTooBig).
// Devolve tamén a súa información.
func (s *Service) ReadAll(res Resource, p string, max int64) ([]byte, fs.FileInfo, error) {
	f, fi, err := s.Open(res, p)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	if fi.Size() > max {
		return nil, fi, ErrTooBig
	}
	b, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil {
		return nil, fi, err
	}
	if int64(len(b)) > max {
		return nil, fi, ErrTooBig
	}
	return b, fi, nil
}

// fileHash calcula o SHA-256 do ficheiro p dentro de r.
func fileHash(r *os.Root, p string) (string, fs.FileInfo, error) {
	fi, err := r.Lstat(p)
	if err != nil {
		return "", nil, mapErr(err)
	}
	if !fi.Mode().IsRegular() {
		return "", nil, ErrNotFound
	}
	f, err := r.Open(p)
	if err != nil {
		return "", nil, mapErr(err)
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", nil, err
	}
	return hex.EncodeToString(h.Sum(nil)), fi, nil
}

// writeTemp escribe content nun temporal de dir (que Syncthing ignora) e
// devolve a súa ruta.
func writeTemp(r *os.Root, dir string, content []byte, perm fs.FileMode) (string, error) {
	tmp := path.Join(dir, ".syncthing.web-"+randHex(8)+".tmp")
	f, err := r.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return "", err
	}
	_, err = f.Write(content)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		r.Remove(tmp)
		return "", err
	}
	return tmp, nil
}

// Replace substitúe o contido do ficheiro p por content se a versión no
// disco segue sendo base (Hash do que se editou); se non, ErrChanged e non
// toca nada. A versión anterior queda na papeleira e o cambio é atómico
// (temporal + rename): Syncthing nunca ve o ficheiro a medias nin borrado.
func (s *Service) Replace(res Resource, p, base string, content []byte) error {
	if err := checkWrite(res); err != nil {
		return err
	}
	p, err := CleanPath(p)
	if err != nil || p == "" {
		return ErrBadName
	}
	r, err := open(res)
	if err != nil {
		return err
	}
	defer r.Close()
	cur, fi, err := fileHash(r, p)
	if err != nil {
		return err
	}
	if cur != base {
		return ErrChanged
	}
	tmp, err := writeTemp(r, path.Dir(p), content, fi.Mode().Perm())
	if err != nil {
		return err
	}
	defer r.Remove(tmp) // se algo falla (tras o Rename xa non existe)
	// A versión anterior, á papeleira por ligazón dura: o nome orixinal non
	// deixa de existir en ningún momento.
	dst := s.trashPath(p)
	if err := r.MkdirAll(path.Dir(dst), 0o755); err != nil {
		return err
	}
	if err := r.Link(p, dst); err != nil {
		return fmt.Errorf("copia na papeleira: %w", err)
	}
	// Última comprobación (a carreira que queda é de microsegundos).
	if cur, _, err := fileHash(r, p); err != nil || cur != base {
		r.Remove(dst)
		if err != nil {
			return err
		}
		return ErrChanged
	}
	if err := r.Rename(tmp, p); err != nil {
		return mapErr(err)
	}
	s.Notify(res, p)
	return nil
}

// Create crea o ficheiro dir/name con content; se xa existe, ErrExists.
func (s *Service) Create(res Resource, dir, name string, content []byte) error {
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
	tmp, err := writeTemp(r, dir, content, 0o644)
	if err != nil {
		return err
	}
	defer r.Remove(tmp)
	if err := r.Link(tmp, path.Join(dir, name)); err != nil {
		return mapErr(err)
	}
	s.Notify(res, path.Join(dir, name))
	return nil
}
