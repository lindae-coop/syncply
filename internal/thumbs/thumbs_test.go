package thumbs

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// halves: metade esquerda vermella e dereita azul.
func halves(w, h int) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			c := color.RGBA{255, 0, 0, 255}
			if x >= w/2 {
				c = color.RGBA{0, 0, 255, 255}
			}
			img.SetRGBA(x, y, c)
		}
	}
	return img
}

// withOrientation devolve un JPEG coa etiqueta EXIF Orientation.
func withOrientation(t *testing.T, img image.Image, o uint16, bo binary.ByteOrder) []byte {
	t.Helper()
	var j bytes.Buffer
	if err := jpeg.Encode(&j, img, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	var tiff bytes.Buffer
	if bo == binary.LittleEndian {
		tiff.WriteString("II")
	} else {
		tiff.WriteString("MM")
	}
	binary.Write(&tiff, bo, uint16(42))
	binary.Write(&tiff, bo, uint32(8))
	binary.Write(&tiff, bo, uint16(2)) // dúas entradas
	binary.Write(&tiff, bo, []uint16{0x010f, 2})
	binary.Write(&tiff, bo, []uint32{4, 0})
	binary.Write(&tiff, bo, []uint16{0x0112, 3})
	binary.Write(&tiff, bo, uint32(1))
	binary.Write(&tiff, bo, []uint16{o, 0})
	binary.Write(&tiff, bo, uint32(0))
	seg := append([]byte("Exif\x00\x00"), tiff.Bytes()...)
	var out bytes.Buffer
	out.Write(j.Bytes()[:2])
	out.Write([]byte{0xff, 0xe1})
	binary.Write(&out, binary.BigEndian, uint16(len(seg)+2))
	out.Write(seg)
	out.Write(j.Bytes()[2:])
	return out.Bytes()
}

func TestOrientation(t *testing.T) {
	for o := 1; o <= 8; o++ {
		for _, bo := range []binary.ByteOrder{binary.LittleEndian, binary.BigEndian} {
			b := withOrientation(t, halves(8, 4), uint16(o), bo)
			if got := jpegOrientation(bytes.NewReader(b)); got != o {
				t.Fatalf("%v: orientación %d, quería %d", bo, got, o)
			}
		}
	}
	var plain bytes.Buffer
	jpeg.Encode(&plain, halves(8, 4), nil)
	if jpegOrientation(bytes.NewReader(plain.Bytes())) != 1 {
		t.Fatal("sen EXIF")
	}
	if jpegOrientation(bytes.NewReader([]byte("non é jpeg"))) != 1 {
		t.Fatal("lixo")
	}
}

func near(c color.Color, r, b uint32) bool {
	cr, _, cb, _ := c.RGBA()
	return (cr>>8 > 200) == (r > 200) && (cb>>8 > 200) == (b > 200)
}

func TestGenerateRotated(t *testing.T) {
	// 6: xirar 90° á dereita. A metade esquerda (vermella) queda arriba.
	b := withOrientation(t, halves(600, 300), 6, binary.BigEndian)
	img, err := generator("foto.JPG")(bytes.NewReader(b), Size)
	if err != nil {
		t.Fatal(err)
	}
	if got := img.Bounds(); got.Dx() != 128 || got.Dy() != 256 {
		t.Fatalf("tamaño: %v", got)
	}
	if !near(img.At(64, 20), 255, 0) || !near(img.At(64, 230), 0, 255) {
		t.Fatalf("orientación: arriba %v, abaixo %v", img.At(64, 20), img.At(64, 230))
	}
	// Sen rotar e pequena: non se amplía.
	var p bytes.Buffer
	png.Encode(&p, halves(40, 20))
	img, err = generator("a.png")(bytes.NewReader(p.Bytes()), Size)
	if err != nil || img.Bounds().Dx() != 40 || !near(img.At(5, 5), 255, 0) {
		t.Fatalf("png: %v %v", err, img.Bounds())
	}
}

// hugePNG: só a cabeceira dun PNG de 20000×20000 (400 Mpx).
func hugePNG() []byte {
	var b bytes.Buffer
	b.WriteString("\x89PNG\r\n\x1a\n")
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr, 20000)
	binary.BigEndian.PutUint32(ihdr[4:], 20000)
	ihdr[8], ihdr[9] = 8, 6
	binary.Write(&b, binary.BigEndian, uint32(13))
	chunk := append([]byte("IHDR"), ihdr...)
	b.Write(chunk)
	binary.Write(&b, binary.BigEndian, crc32.ChecksumIEEE(chunk))
	return b.Bytes()
}

type nopCloser struct{ *bytes.Reader }

func (nopCloser) Close() error { return nil }

func opener(b []byte, calls *int) func() (io.ReadSeekCloser, error) {
	return func() (io.ReadSeekCloser, error) {
		*calls++
		return nopCloser{bytes.NewReader(b)}, nil
	}
}

func TestCache(t *testing.T) {
	dir := t.TempDir()
	c, err := New(dir, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	c.logf = t.Logf
	ctx := context.Background()
	var p bytes.Buffer
	png.Encode(&p, halves(800, 600))
	var calls int
	path, err := c.Get(ctx, Key("a"), "a.png", opener(p.Bytes(), &calls))
	if err != nil {
		t.Fatal(err)
	}
	f, _ := os.Open(path)
	cfg, err := jpeg.DecodeConfig(f)
	f.Close()
	if err != nil || cfg.Width != 256 || cfg.Height != 192 {
		t.Fatalf("miniatura: %v %+v", err, cfg)
	}
	if path2, _ := c.Get(ctx, Key("a"), "a.png", opener(p.Bytes(), &calls)); path2 != path || calls != 1 {
		t.Fatalf("non usou a caché: %d", calls)
	}
	// Demasiado grande: rexéitase sen descodificar, e lémbrase.
	if _, err := c.Get(ctx, Key("b"), "b.png", opener(hugePNG(), &calls)); !errors.Is(err, ErrNone) {
		t.Fatalf("xigante: %v", err)
	}
	// Danada.
	if _, err := c.Get(ctx, Key("c"), "c.jpg", opener([]byte("lixo"), &calls)); !errors.Is(err, ErrNone) {
		t.Fatalf("danada: %v", err)
	}
	n := calls
	c.Get(ctx, Key("c"), "c.jpg", opener([]byte("lixo"), &calls))
	if calls != n {
		t.Fatal("tentou outra vez a danada")
	}
	if _, err := c.Get(ctx, Key("d"), "d.heic", opener(nil, &calls)); !errors.Is(err, ErrNone) {
		t.Fatalf("formato: %v", err)
	}

	// Purga: coa caché chea, vanse as usadas hai máis tempo.
	small, _ := New(t.TempDir(), 1)
	small.logf = t.Logf
	small.max = 1 << 40
	var paths []string
	for i, k := range []string{"x", "y", "z"} {
		pth, err := small.Get(ctx, Key(k), "a.png", opener(p.Bytes(), &calls))
		if err != nil {
			t.Fatal(err)
		}
		old := time.Now().Add(time.Duration(i-10) * time.Hour)
		os.Chtimes(pth, old, old)
		paths = append(paths, pth)
	}
	fi, _ := os.Stat(paths[0])
	small.max = fi.Size() * 2
	small.purge()
	if _, err := os.Stat(paths[0]); err == nil {
		t.Fatal("non purgou a máis vella")
	}
	if _, err := os.Stat(paths[2]); err != nil {
		t.Fatal("purgou a máis nova")
	}
	if left, _ := filepath.Glob(filepath.Join(small.dir, "*", "*.jpg")); len(left) != 1 {
		t.Fatalf("quedan %d", len(left))
	}
}
