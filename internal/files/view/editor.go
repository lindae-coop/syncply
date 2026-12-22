package view

import (
	"bytes"
	"strings"
)

// ForEditor prepara o contido dun ficheiro para o <textarea>: sen BOM.
func ForEditor(b []byte) string { return string(bytes.TrimPrefix(b, bom)) }

// Restyle converte o texto que envía un <textarea> (sempre con saltos CRLF,
// segundo a especificación HTML) ao estilo do ficheiro orixinal: saltos LF
// ou CRLF (os que máis haxa), BOM e salto final. Sen isto, cada edición
// cambiaría todas as liñas do ficheiro en todos os equipos.
func Restyle(orig []byte, edited string) []byte {
	text := strings.ReplaceAll(edited, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	body := bytes.TrimPrefix(orig, bom)
	crlf := bytes.Count(body, []byte("\r\n"))
	lf := bytes.Count(body, []byte("\n")) - crlf
	// Salto final: se o orixinal o tiña, mantense (quitalo sen querer ao
	// editar cambiaría a última liña nos outros equipos).
	if len(body) > 0 && body[len(body)-1] == '\n' && text != "" && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	if crlf > lf {
		text = strings.ReplaceAll(text, "\n", "\r\n")
	}
	var out []byte
	if bytes.HasPrefix(orig, bom) {
		out = append(out, bom...)
	}
	return append(out, text...)
}

// TrimBOM quita a marca de orde de bytes UTF-8 do principio.
func TrimBOM(b []byte) []byte { return bytes.TrimPrefix(b, bom) }
