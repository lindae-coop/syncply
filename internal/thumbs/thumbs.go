// Package thumbs xera e garda as miniaturas das imaxes para a web de
// ficheiros. Pensado para servidores pequenos:
//   - só se xeran cando se piden, e como moito 2 á vez (semáforo);
//   - antes de descodificar, image.DecodeConfig: as imaxes de máis de
//     MaxPixels rexéitanse (evita as bombas de descompresión e a memoria
//     dunha foto enorme);
//   - quedan nunha caché en disco fóra dos recursos (senón, Syncthing
//     sincronizaríaa), purgada por tamaño total: primeiro as que hai máis
//     tempo que non se piden.
//
// Formatos sen CGO: JPEG (coa orientación EXIF), PNG, GIF, WebP e BMP. Outro
// formato (HEIC, vídeo, PDF cunha ferramenta externa) é un Generator máis
// (Register).
package thumbs

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"io/fs"
	"log"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/image/bmp"
	"golang.org/x/image/draw"
	"golang.org/x/image/webp"
)

// Size é o lado máximo das miniaturas, en píxeles (a web móstraas a
// metade, para pantallas de alta densidade).
const Size = 256

// MaxPixels: as imaxes maiores non teñen miniatura.
const MaxPixels = 50_000_000

// ErrNone: este ficheiro non ten miniatura (formato descoñecido, imaxe
// danada ou demasiado grande).
var ErrNone = errors.New("sen miniatura")

// Generator fai a imaxe reducida (lado ≤ max) dun ficheiro.
type Generator func(f io.ReadSeeker, max int) (image.Image, error)

var (
	genMu      sync.RWMutex
	generators = map[string]Generator{}
)

// Register asocia un Generator a unha extensión (con punto, sen distinguir
// maiúsculas).
func Register(ext string, g Generator) {
	genMu.Lock()
	generators[strings.ToLower(ext)] = g
	genMu.Unlock()
}

func generator(name string) Generator {
	genMu.RLock()
	defer genMu.RUnlock()
	return generators[strings.ToLower(path.Ext(name))]
}

// Supported: o ficheiro pode ter miniatura.
func Supported(name string) bool { return generator(name) != nil }

func init() {
	std := func(decode func(io.Reader) (image.Image, error), config func(io.Reader) (image.Config, error), exif bool) Generator {
		return func(f io.ReadSeeker, max int) (image.Image, error) {
			cfg, err := config(f)
			if err != nil {
				return nil, err
			}
			if cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > MaxPixels {
				return nil, fmt.Errorf("%dx%d: %w", cfg.Width, cfg.Height, ErrNone)
			}
			orient := 1
			if exif {
				if _, err := f.Seek(0, io.SeekStart); err != nil {
					return nil, err
				}
				orient = jpegOrientation(f)
			}
			if _, err := f.Seek(0, io.SeekStart); err != nil {
				return nil, err
			}
			img, err := decode(f)
			if err != nil {
				return nil, err
			}
			return orientate(scale(img, max), orient), nil
		}
	}
	for _, e := range []string{".jpg", ".jpeg"} {
		Register(e, std(jpeg.Decode, jpeg.DecodeConfig, true))
	}
	Register(".png", std(png.Decode, png.DecodeConfig, false))
	Register(".gif", std(gif.Decode, gif.DecodeConfig, false)) // primeiro fotograma
	Register(".webp", std(webp.Decode, webp.DecodeConfig, false))
	Register(".bmp", std(bmp.Decode, bmp.DecodeConfig, false))
}

// scale reduce img para que o lado maior sexa ≤ max, sobre fondo branco
// (as miniaturas son JPEG, sen transparencia).
func scale(img image.Image, max int) *image.RGBA {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w > max || h > max {
		if w >= h {
			w, h = max, h*max/w
		} else {
			w, h = w*max/h, max
		}
	}
	dst := image.NewRGBA(image.Rect(0, 0, max1(w), max1(h)))
	draw.Draw(dst, dst.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	draw.ApproxBiLinear.Scale(dst, dst.Bounds(), img, b, draw.Over, nil)
	return dst
}

func max1(n int) int { return max(n, 1) }

// orientate aplica a orientación EXIF (1–8) a unha imaxe xa reducida.
func orientate(src *image.RGBA, o int) *image.RGBA {
	if o <= 1 || o > 8 {
		return src
	}
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	dw, dh := w, h
	if o >= 5 { // xiros de 90°: cámbianse as dimensións
		dw, dh = h, w
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for y := range dh {
		for x := range dw {
			var sx, sy int
			switch o {
			case 2:
				sx, sy = w-1-x, y
			case 3:
				sx, sy = w-1-x, h-1-y
			case 4:
				sx, sy = x, h-1-y
			case 5:
				sx, sy = y, x
			case 6:
				sx, sy = y, h-1-x
			case 7:
				sx, sy = w-1-y, h-1-x
			case 8:
				sx, sy = w-1-y, x
			}
			dst.SetRGBA(x, y, src.RGBAAt(sx, sy))
		}
	}
	return dst
}

// Cache garda as miniaturas en dir (un JPEG por versión de ficheiro; un
// ficheiro baleiro marca que non se puido facer, para non tentalo outra vez).
type Cache struct {
	dir  string
	max  int64 // tamaño máximo da caché
	sem  chan struct{}
	logf func(string, ...any)

	mu       sync.Mutex
	total    int64 // aproximado: suma do escrito desde a última purga
	inflight map[string]chan struct{}
}

// New prepara a caché en dir (créao) cun tamaño máximo de maxBytes.
func New(dir string, maxBytes int64) (*Cache, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	c := &Cache{dir: dir, max: maxBytes, sem: make(chan struct{}, 2), logf: log.Printf, inflight: map[string]chan struct{}{}}
	c.purge()
	return c, nil
}

// Key identifica unha versión dun ficheiro: se cambia o tamaño ou a data,
// a miniatura é outra.
func Key(parts ...string) string {
	h := sha256.New()
	for _, p := range parts {
		h.Write([]byte(p))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (c *Cache) file(key string) string { return filepath.Join(c.dir, key[:2], key+".jpg") }

// Get devolve a ruta da miniatura de key, xerándoa se fai falta co ficheiro
// que abre open (name dá o formato). ErrNone se non pode ter.
func (c *Cache) Get(ctx context.Context, key, name string, open func() (io.ReadSeekCloser, error)) (string, error) {
	gen := generator(name)
	if gen == nil {
		return "", ErrNone
	}
	p := c.file(key)
	for {
		if fi, err := os.Stat(p); err == nil {
			now := time.Now()
			os.Chtimes(p, now, now) // para a purga: usada agora
			if fi.Size() == 0 {
				return "", ErrNone
			}
			return p, nil
		}
		// Unha soa xeración por clave: as outras peticións agardan por ela.
		c.mu.Lock()
		wait, busy := c.inflight[key]
		if !busy {
			wait = make(chan struct{})
			c.inflight[key] = wait
		}
		c.mu.Unlock()
		if !busy {
			break
		}
		select {
		case <-wait:
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	defer func() {
		c.mu.Lock()
		close(c.inflight[key])
		delete(c.inflight, key)
		c.mu.Unlock()
	}()
	select {
	case c.sem <- struct{}{}:
	case <-ctx.Done():
		return "", ctx.Err()
	}
	defer func() { <-c.sem }()

	f, err := open()
	if err != nil {
		return "", err
	}
	img, err := gen(f, Size)
	f.Close()
	var data []byte
	if err != nil {
		c.logf("miniaturas: %s: %v", name, err)
	} else {
		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 80}); err != nil {
			return "", err
		}
		data = buf.Bytes()
	}
	if err := c.write(p, data); err != nil {
		return "", err
	}
	if data == nil {
		return "", ErrNone
	}
	return p, nil
}

func (c *Cache) write(p string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(p), ".tmp-*")
	if err != nil {
		return err
	}
	_, err = tmp.Write(data)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), p)
	}
	if err != nil {
		os.Remove(tmp.Name())
		return err
	}
	c.mu.Lock()
	c.total += int64(len(data))
	over := c.total > c.max
	c.mu.Unlock()
	if over {
		c.purge()
	}
	return nil
}

// purge borra as miniaturas usadas hai máis tempo ata deixar a caché no 80 %
// do máximo, e recalcula o total.
func (c *Cache) purge() {
	type item struct {
		path string
		size int64
		used time.Time
	}
	var items []item
	var total int64
	filepath.WalkDir(c.dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		fi, err := d.Info()
		if err != nil {
			return nil
		}
		if strings.HasPrefix(d.Name(), ".tmp-") && time.Since(fi.ModTime()) > time.Hour {
			os.Remove(p) // dun peche a medias
			return nil
		}
		items = append(items, item{p, fi.Size(), fi.ModTime()})
		total += fi.Size()
		return nil
	})
	removed := 0
	if total > c.max {
		slices.SortFunc(items, func(a, b item) int { return a.used.Compare(b.used) })
		for _, it := range items {
			if total <= c.max*8/10 {
				break
			}
			if os.Remove(it.path) == nil {
				total -= it.size
				removed++
			}
		}
	}
	c.mu.Lock()
	c.total = total
	c.mu.Unlock()
	if removed > 0 {
		c.logf("miniaturas: purgadas %d (caché: %d KiB)", removed, total>>10)
	}
}
