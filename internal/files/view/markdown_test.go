package view

import (
	"strings"
	"testing"
)

func TestMarkdown(t *testing.T) {
	var asked []string
	resolve := func(dest string, image bool) string {
		asked = append(asked, dest)
		if image {
			return "/r/" + dest + "?bruto=1"
		}
		return "/r/" + dest + "?ver=1"
	}
	src := "# Contrasinal\n\n" +
		"<script>alert(1)</script>\n\n" +
		"[mal](javascript:alert(1)) [data](data:text/html,x) <javascript:alert(2)> [fóra](//outro.org/x)\n\n" +
		"[web](https://exemplo.org/a) <https://exemplo.org/b> [correo](mailto:a@b.c)\n\n" +
		"![externa](https://exemplo.org/x.png) ![local](fotos/a.png)\n\n" +
		"[doc](sub/b%20c.md#Outra%20Parte) [arriba](#Contrasinal)\n\n" +
		"| a | b |\n|---|---|\n| 1 | 2 |\n\n- [x] feito\n"
	h, err := Markdown([]byte(src), resolve)
	if err != nil {
		t.Fatal(err)
	}
	out := string(h)
	for _, bad := range []string{"<script", `href="javascript`, `href="data`, "outro.org", "exemplo.org/x.png"} {
		if strings.Contains(out, bad) {
			t.Errorf("leva %q:\n%s", bad, out)
		}
	}
	for _, want := range []string{
		`<h1 id="md-contrasinal">`,
		`href="https://exemplo.org/a"`, `href="https://exemplo.org/b"`, `href="mailto:a@b.c"`,
		`externa`, // a imaxe externa queda como texto
		`<img src="/r/fotos/a.png?bruto=1" alt="local">`,
		`href="/r/sub/b%20c.md?ver=1#md-outra-parte"`,
		`href="#md-contrasinal"`,
		`<table>`, `checked="" disabled="" type="checkbox"`,
		`<p>mal data javascript:alert(2) fóra</p>`, // as ligazóns perigosas quedan como texto
	} {
		if !strings.Contains(out, want) {
			t.Errorf("sen %q:\n%s", want, out)
		}
	}
	if strings.Join(asked, ",") != "fotos/a.png,sub/b c.md" {
		t.Errorf("resolver: %q", asked)
	}
	// Sen resolver (ligazóns públicas): as relativas quedan como texto.
	h, _ = Markdown([]byte("[doc](b.md) ![i](a.png) [w](https://e.org)"), nil)
	if out := string(h); strings.Contains(out, "b.md") || strings.Contains(out, "<img") || !strings.Contains(out, `href="https://e.org"`) {
		t.Errorf("sen resolver:\n%s", out)
	}
	// IDs repetidos.
	h, _ = Markdown([]byte("# A\n# A\n"), nil)
	if !strings.Contains(string(h), `id="md-a"`) || !strings.Contains(string(h), `id="md-a-1"`) {
		t.Errorf("ids:\n%s", h)
	}
}
