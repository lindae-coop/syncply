package view

import "testing"

func TestLookup(t *testing.T) {
	for name, want := range map[string]Type{
		"Foto.JPG":    {Kind: Image, MIME: "image/jpeg"},
		"a/b/c.pdf":   {Kind: PDF, MIME: "application/pdf"},
		"notas.md":    {Kind: Text, MIME: "text/plain; charset=utf-8", Editable: true, Markdown: true},
		"páxina.html": {Kind: Text, Editable: true}, // nunca inline
		"debuxo.svg":  {Kind: Image, MIME: "image/svg+xml", Editable: true, Attachment: true},
		"x.exe":       {},
		"sen-ext":     {},
	} {
		if got := Lookup(name); got != want {
			t.Errorf("%s: %+v, quería %+v", name, got, want)
		}
	}
}

func TestTextOK(t *testing.T) {
	for in, want := range map[string]bool{
		"ola\r\n\tmundo\n":    true,
		"\xef\xbb\xbfcon BOM": true,
		"ñandú €":             true,
		"con\x00nul":          false,
		"\xff\xfe":            false,
		"\x01binario":         false,
	} {
		if TextOK([]byte(in)) != want {
			t.Errorf("%q: quería %v", in, want)
		}
	}
}

func TestRestyle(t *testing.T) {
	for _, c := range []struct{ orig, edited, want string }{
		{"a\nb\n", "a\r\nb\r\nc\r\n", "a\nb\nc\n"},
		{"a\r\nb\r\n", "a\r\nb\r\nc\r\n", "a\r\nb\r\nc\r\n"},
		{"a\nb\n", "a\r\nb", "a\nb\n"},                            // mantén o salto final
		{"a\nb", "a\r\nb\r\nc", "a\nb\nc"},                        // sen salto final no orixinal
		{"\xef\xbb\xbfa\r\n", "a\r\nb", "\xef\xbb\xbfa\r\nb\r\n"}, // BOM e CRLF
		{"", "ola\r\n", "ola\n"},                                  // ficheiro novo: LF
		{"a\n", "", ""},                                           // baleirar
		{"a\r\nb\nc\r\nd\r\n", "x\r\ny", "x\r\ny\r\n"},            // mestura: gañan os CRLF
	} {
		if got := string(Restyle([]byte(c.orig), c.edited)); got != c.want {
			t.Errorf("Restyle(%q, %q) = %q, quería %q", c.orig, c.edited, got, c.want)
		}
	}
	if ForEditor([]byte("\xef\xbb\xbfola")) != "ola" {
		t.Error("ForEditor non quita o BOM")
	}
}
