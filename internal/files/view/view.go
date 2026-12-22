// Package view é o rexistro de tipos de ficheiro para a web: que se pode
// previsualizar (e con que tipo MIME se serve inline), que se pode editar
// como texto e, en thumb.go, que ten miniatura. Un formato novo é unha
// entrada máis no rexistro (Register), sen tocar a web.
//
// Seguridade: só os tipos rexistrados se serven inline. HTML, XML e
// calquera outro tipo descárganse sempre: o contido é dos usuarios e vai na
// mesma orixe ca a web. O SVG sérvese co seu tipo pero sempre como descarga
// (Attachment): só se mostra dentro dun <img>, onde os navegadores non
// executan os seus scripts nin cargan nada externo.
package view

import (
	"bytes"
	"path"
	"strings"
	"sync"
	"unicode/utf8"
)

// Kind é como se mostra un ficheiro na súa páxina.
type Kind int

const (
	None  Kind = iota // só descarga
	Image             // <img>
	Audio             // <audio>
	Video             // <video>
	PDF               // visor do navegador
	Text              // <pre> debuxado no servidor
)

// Type describe unha extensión.
type Type struct {
	Kind Kind
	// MIME co que se serve inline (?bruto=1). Baleiro: nunca inline (p. ex.
	// HTML ou SVG, que se poden ver e editar como texto pero non abrir).
	MIME string
	// Editable como texto plano (se ademais é UTF-8 válido, sen NUL e
	// ≤ MaxText).
	Editable bool
	// Attachment: o contido sérvese co tipo MIME pero sempre como descarga.
	// Só se pode mostrar dentro dun <img> (que non fai caso da descarga),
	// nunca abrilo directamente, e ata MaxInert.
	Attachment bool
	// Markdown: vese renderizado (Markdown), co código a un clic.
	Markdown bool
}

// MaxInert é o tamaño máximo dos tipos Attachment (SVG) para mostralos:
// os maiores, ou feitos para pesar, poderían facer lento o navegador.
const MaxInert = 2 << 20

// MaxText é o tamaño máximo para previsualizar ou editar texto.
const MaxText = 1 << 20

var (
	mu    sync.RWMutex
	types = map[string]Type{}
)

// Register engade ou substitúe o tipo dunha extensión (con punto, p. ex.
// ".md"; sen distinguir maiúsculas).
func Register(ext string, t Type) {
	mu.Lock()
	types[strings.ToLower(ext)] = t
	mu.Unlock()
}

// Lookup devolve o tipo dun nome de ficheiro (None se non se coñece).
func Lookup(name string) Type {
	mu.RLock()
	defer mu.RUnlock()
	return types[strings.ToLower(path.Ext(name))]
}

// TextOK: o contido pódese mostrar e editar como texto (UTF-8 válido, sen
// NUL nin outros controis binarios).
func TextOK(b []byte) bool {
	b = bytes.TrimPrefix(b, bom)
	if !utf8.Valid(b) {
		return false
	}
	for _, c := range b {
		if c < 0x20 && c != '\n' && c != '\r' && c != '\t' && c != '\f' && c != 0x1b {
			return false
		}
	}
	return true
}

var bom = []byte{0xef, 0xbb, 0xbf}

func init() {
	for ext, m := range map[string]string{
		".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".png": "image/png", ".gif": "image/gif",
		".webp": "image/webp", ".avif": "image/avif", ".bmp": "image/bmp",
	} {
		Register(ext, Type{Kind: Image, MIME: m})
	}
	for ext, m := range map[string]string{
		".mp3": "audio/mpeg", ".ogg": "audio/ogg", ".oga": "audio/ogg", ".opus": "audio/ogg",
		".wav": "audio/wav", ".flac": "audio/flac", ".m4a": "audio/mp4", ".aac": "audio/aac",
	} {
		Register(ext, Type{Kind: Audio, MIME: m})
	}
	for ext, m := range map[string]string{
		".mp4": "video/mp4", ".m4v": "video/mp4", ".webm": "video/webm", ".ogv": "video/ogg",
		".mov": "video/quicktime",
	} {
		Register(ext, Type{Kind: Video, MIME: m})
	}
	Register(".pdf", Type{Kind: PDF, MIME: "application/pdf"})
	// Texto: ábrese inline como text/plain (non como o que sexa).
	for _, ext := range strings.Fields(`.txt .text .csv .tsv .json .yaml .yml
		.toml .ini .cfg .conf .log .sh .bash .py .go .js .mjs .ts .css .sql .c .h .cpp .java
		.rs .rb .php .pl .lua .tex .bib .srt .vtt .env .properties .gitignore .diff .patch .rst .org .adoc`) {
		Register(ext, Type{Kind: Text, MIME: "text/plain; charset=utf-8", Editable: true})
	}
	for _, ext := range []string{".md", ".markdown"} {
		Register(ext, Type{Kind: Text, MIME: "text/plain; charset=utf-8", Editable: true, Markdown: true})
	}
	// Linguaxes de marcas: vense e edítanse como texto no <pre> e no editor,
	// pero o contido en bruto nunca se serve inline (executaría scripts).
	for _, ext := range strings.Fields(`.html .htm .xml .xhtml`) {
		Register(ext, Type{Kind: Text, Editable: true})
	}
	// SVG: imaxe só nun <img> (ver Attachment) e editable como texto.
	Register(".svg", Type{Kind: Image, MIME: "image/svg+xml", Editable: true, Attachment: true})
}
