package webcore

import (
	"embed"
	"html/template"
	"io/fs"
	"log"
	"maps"
	"net/http"
	"time"
)

// Deseño común: "head" (abre a páxina), "foot" (pé e peche; bloque
// opcional "pe_extra" para avisos de licenza propios) e as iconas ico_*.
//
//go:embed templates/*.html
var baseFS embed.FS

// Templates son as plantillas dunha web: as comúns máis as súas.
type Templates struct{ t *template.Template }

// CommonFuncs: funcións dispoñibles en todas as plantillas.
func CommonFuncs() template.FuncMap {
	return template.FuncMap{
		"date": func(t time.Time) string {
			if t.IsZero() {
				return "—"
			}
			return t.Local().Format("2006-01-02 15:04")
		},
	}
}

// ParseTemplates le o deseño común e despois os patterns de fsys (que poden
// redefinir "pe_extra"). funcs engádese a CommonFuncs.
func ParseTemplates(fsys fs.FS, funcs template.FuncMap, patterns ...string) (*Templates, error) {
	f := CommonFuncs()
	maps.Copy(f, funcs)
	t, err := template.New("").Funcs(f).ParseFS(baseFS, "templates/*.html")
	if err != nil {
		return nil, err
	}
	if t, err = t.ParseFS(fsys, patterns...); err != nil {
		return nil, err
	}
	return &Templates{t}, nil
}

func MustParseTemplates(fsys fs.FS, funcs template.FuncMap, patterns ...string) *Templates {
	t, err := ParseTemplates(fsys, funcs, patterns...)
	if err != nil {
		panic(err)
	}
	return t
}

// Render envía a plantilla name como HTML co código code.
func (t *Templates) Render(rw http.ResponseWriter, code int, name string, data any) {
	rw.Header().Set("Content-Type", "text/html; charset=utf-8")
	rw.WriteHeader(code)
	if err := t.t.ExecuteTemplate(rw, name, data); err != nil {
		log.Printf("web: plantilla %s: %v", name, err)
	}
}

// NavLink é unha ligazón dunha barra de navegación (On: a páxina actual).
type NavLink struct {
	Name, URL string
	On        bool
}
