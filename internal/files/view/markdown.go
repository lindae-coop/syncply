package view

import (
	"bytes"
	"html/template"
	"net/url"
	"strconv"
	"strings"
	"unicode"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
)

// Resolver traduce o destino relativo dunha ligazón ou imaxe dun documento
// Markdown (a ruta xa decodificada, sen consulta nin fragmento) a un URL da
// web. Devolve "" para quitala (queda o texto).
type Resolver func(dest string, image bool) string

// md: CommonMark + GFM (táboas, riscado, ligazóns automáticas, listas de
// tarefas). Sen html.WithUnsafe: o HTML en bruto do documento omítese.
var md = goldmark.New(
	goldmark.WithExtensions(extension.GFM),
	goldmark.WithParserOptions(parser.WithAutoHeadingID()),
)

// Markdown converte un documento a HTML seguro para a páxina do ficheiro:
//   - sen HTML en bruto;
//   - ligazóns só a http, https, mailto, fragmentos ou rutas relativas (que
//     resolve resolve, e que nunca saen da web);
//   - imaxes só relativas (as externas bloquéaas a CSP: quedan como texto);
//   - IDs das cabeceiras con prefixo md- (non chocan cos da páxina), e os
//     fragmentos (#sección) cambian igual.
func Markdown(src []byte, resolve Resolver) (template.HTML, error) {
	pc := parser.NewContext(parser.WithIDs(ids{}))
	doc := md.Parser().Parse(text.NewReader(src), parser.WithContext(pc))
	var unwrap []ast.Node
	err := ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch v := n.(type) {
		case *ast.Link:
			if d := fixDest(string(v.Destination), false, resolve); d != "" {
				v.Destination = []byte(d)
			} else {
				unwrap = append(unwrap, v)
			}
		case *ast.Image:
			if d := fixDest(string(v.Destination), true, resolve); d != "" {
				v.Destination = []byte(d)
			} else {
				unwrap = append(unwrap, v)
			}
		case *ast.AutoLink:
			// <esquema:…> admite calquera esquema; as ligazóns automáticas de
			// GFM, só http(s), ftp e correos.
			if u := string(v.URL(src)); v.AutoLinkType == ast.AutoLinkURL && !allowedScheme(u) {
				unwrap = append(unwrap, v)
			}
		}
		return ast.WalkContinue, nil
	})
	if err != nil {
		return "", err
	}
	for _, n := range unwrap {
		replaceWithChildren(n, src)
	}
	var buf bytes.Buffer
	if err := md.Renderer().Render(&buf, src, doc); err != nil {
		return "", err
	}
	return template.HTML(buf.String()), nil
}

// replaceWithChildren deixa no seu sitio o contido dunha ligazón ou imaxe
// (o texto alternativo), sen ela. Unha ligazón automática non ten fillos:
// queda o seu texto.
func replaceWithChildren(n ast.Node, src []byte) {
	parent := n.Parent()
	if parent == nil {
		return
	}
	if al, ok := n.(*ast.AutoLink); ok {
		parent.ReplaceChild(parent, n, ast.NewString(al.Label(src)))
		return
	}
	for c := n.FirstChild(); c != nil; {
		next := c.NextSibling()
		parent.InsertBefore(parent, n, c)
		c = next
	}
	parent.RemoveChild(parent, n)
}

func allowedScheme(u string) bool {
	p, err := url.Parse(u)
	if err != nil {
		return false
	}
	switch strings.ToLower(p.Scheme) {
	case "http", "https", "mailto":
		return true
	}
	return false
}

// fixDest devolve o destino que vai no HTML ou "" para quitalo.
func fixDest(dest string, image bool, resolve Resolver) string {
	dest = strings.TrimSpace(dest)
	if dest == "" {
		return ""
	}
	u, err := url.Parse(dest)
	if err != nil {
		return ""
	}
	switch {
	case u.Scheme != "":
		if image || !allowedScheme(dest) {
			return ""
		}
		return u.String()
	case u.Host != "" || strings.HasPrefix(dest, "//"):
		return "" // //servidor/…: fóra
	case u.Path == "":
		if image || u.Fragment == "" {
			return ""
		}
		return "#" + headingID(u.Fragment)
	}
	if resolve == nil {
		return ""
	}
	r := resolve(u.Path, image)
	if r == "" {
		return ""
	}
	if !image && u.Fragment != "" {
		r += "#" + headingID(u.Fragment)
	}
	return r
}

// ids xera os IDs das cabeceiras: «md-» + o texto en minúsculas, con
// guións no canto dos espazos e sen puntuación (coma GitHub), sen repetir.
type ids map[string]bool

func (s ids) Generate(value []byte, _ ast.NodeKind) []byte {
	base := headingID(string(value))
	id := base
	for i := 1; s[id]; i++ {
		id = base + "-" + strconv.Itoa(i)
	}
	s[id] = true
	return []byte(id)
}

func (s ids) Put(value []byte) { s[string(value)] = true }

func headingID(v string) string {
	var b strings.Builder
	b.WriteString("md-")
	dash := false
	for _, r := range strings.ToLower(v) {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
			dash = false
		case r == ' ' || r == '-' || r == '_':
			if !dash && b.Len() > len("md-") {
				b.WriteByte('-')
				dash = true
			}
		}
	}
	return strings.TrimSuffix(b.String(), "-")
}
