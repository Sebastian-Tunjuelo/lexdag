package evidence

import (
	"bytes"
	"errors"
	"net/http"
	"os"
	"strings"
	"testing"
)

func writeTempBytes(t *testing.T, data []byte) *os.File {
	t.Helper()
	f, err := os.CreateTemp(t.TempDir(), "mime-test-*")
	if err != nil {
		t.Fatalf("CreateTemp: %v", err)
	}
	t.Cleanup(func() { _ = f.Close() })
	if _, err := f.Write(data); err != nil {
		t.Fatalf("Write: %v", err)
	}
	return f
}

func TestRF3_DetectAndValidateMIME(t *testing.T) {
	pngBytes := []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A, 0x00, 0x00, 0x00, 0x0D, 0x49, 0x48, 0x44, 0x52}
	pdfBytes := []byte("%PDF-1.7\n1 0 obj\n<<>>\nendobj\n")

	t.Run("RF-3: acepta binarios permitidos y tipos textuales válidos", func(t *testing.T) {
		cases := []struct {
			name     string
			data     []byte
			declared string
			filename string
			want     string
		}{
			{"pdf", pdfBytes, "application/pdf", "informe.pdf", "application/pdf"},
			{"png", pngBytes, "image/png", "captura.png", "image/png"},
			{"plain", []byte("Resumen de auditoría técnica sin PII.\n"), "text/plain", "nota.txt", "text/plain"},
			{"markdown", []byte("# Informe\n\nTodo conforme.\n"), "text/markdown", "informe.md", "text/markdown"},
			{"markdown-por-extension", []byte("# Informe\n\nTodo conforme.\n"), "application/octet-stream", "informe.md", "text/markdown"},
			{"csv", []byte("id,estado\n1,ok\n"), "text/csv", "matriz.csv", "text/csv"},
			{"json", []byte(`{"ok":true,"items":[1,2]}`), "application/json", "reporte.json", "application/json"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				tmp := writeTempBytes(t, tc.data)
				got, err := DetectAndValidateMIME(tmp, tc.declared, tc.filename)
				if err != nil {
					t.Fatalf("esperaba %q, obtuve error: %v", tc.want, err)
				}
				if got != tc.want {
					t.Fatalf("esperaba %q, obtuve %q", tc.want, got)
				}
			})
		}
	})

	t.Run("RF-3: rechaza HTML, SVG, JS, XML, binarios ejecutables, NUL y JSON inválido", func(t *testing.T) {
		cases := []struct {
			name     string
			data     []byte
			declared string
			filename string
		}{
			{"html", []byte("<!DOCTYPE html><html><body>x</body></html>"), "text/html", "pagina.html"},
			{"html-disfrazado-txt", []byte("Hola <script>alert(1)</script>"), "text/plain", "nota.txt"},
			{"svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg"></svg>`), "image/svg+xml", "icono.svg"},
			{"svg-ext-txt", []byte("texto simple"), "text/plain", "icono.svg"},
			{"js-declared", []byte("console.log('hi')"), "application/javascript", "script.txt"},
			{"js-ext", []byte("const x = 1;"), "text/plain", "script.js"},
			{"xml", []byte(`<?xml version="1.0"?><a/>`), "text/plain", "datos.txt"},
			{"nul-byte", []byte("texto\x00binario"), "text/plain", "nota.txt"},
			{"invalid-utf8", []byte{0xff, 0xfe, 0x61, 0x62}, "text/plain", "malo.txt"},
			{"invalid-json", []byte(`{"incompleto": `), "application/json", "roto.json"},
			{"trailing-json", []byte(`{"a":1} {"b":2}`), "application/json", "doble.json"},
			{"elf-binary", []byte{0x7f, 'E', 'L', 'F', 0x02, 0x01, 0x01, 0x00}, "application/octet-stream", "bin"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				tmp := writeTempBytes(t, tc.data)
				if got, err := DetectAndValidateMIME(tmp, tc.declared, tc.filename); err == nil {
					t.Fatalf("debía rechazar %s, pero devolvió %q", tc.name, got)
				} else {
					var evErr *Error
					if !errors.As(err, &evErr) || evErr.Status != http.StatusUnprocessableEntity {
						t.Fatalf("esperaba 422 VALIDATION_ERROR para %s, obtuve %v", tc.name, err)
					}
				}
			})
		}
	})
}

func TestRF4_SanitizeFilenameAndContentDisposition(t *testing.T) {
	t.Run("RF-4: sanitiza rutas, CRLF, comillas y genera filename + filename*", func(t *testing.T) {
		got := SanitizeFilename(`..\..\carpeta\reporte "anual"` + "\r\n;x.pdf")
		if strings.ContainsAny(got, "/\\\"\r\n;") {
			t.Fatalf("nombre no sanitizado: %q", got)
		}
		cd := ContentDispositionAttachment("auditoría 2026.pdf")
		if !strings.HasPrefix(cd, `attachment; filename="`) || !strings.Contains(cd, "filename*=UTF-8''") {
			t.Fatalf("Content-Disposition inesperado: %q", cd)
		}
	})
}

func TestRF3_ValidateExternalURL(t *testing.T) {
	t.Run("RF-3: exige https:// estricto sin credenciales ni espacios", func(t *testing.T) {
		okURL, err := ValidateExternalURL("https://ejemplo.org/informes/soc2.pdf")
		if err != nil || okURL != "https://ejemplo.org/informes/soc2.pdf" {
			t.Fatalf("URL válida rechazada: %q err=%v", okURL, err)
		}
		for _, bad := range []string{
			"",
			"http://ejemplo.org/doc.pdf",
			"javascript:alert(1)",
			"data:text/plain,hola",
			"https://user:pass@ejemplo.org/doc.pdf",
			"https://ejemplo.org/con espacio.pdf",
			"https://",
		} {
			if _, err := ValidateExternalURL(bad); err == nil {
				t.Fatalf("URL inválida debía rechazarse: %q", bad)
			}
		}
	})
}

func TestRF3_ValidatePlainTextStreamMarkerSplitAcrossChunk(t *testing.T) {
	prefix := bytes.Repeat([]byte("a"), scanChunkSize-4)
	data := append(prefix, []byte("<script>alert(1)</script>")...)
	tmp := writeTempBytes(t, data)
	if _, err := DetectAndValidateMIME(tmp, "text/plain", "largo.txt"); err == nil {
		t.Fatal("debía detectar <script incluso dividido en frontera de chunk")
	}
}

func TestRF3_ValidatePlainTextStreamUTF8SplitAcrossChunk(t *testing.T) {
	validCases := []struct {
		name      string
		prefixLen int
		runeBytes string
	}{
		{"2-byte-o-acute", scanChunkSize - 1, "ó"},
		{"3-byte-euro", scanChunkSize - 1, "€"},
		{"3-byte-euro-2-bytes-before", scanChunkSize - 2, "€"},
		{"4-byte-rune-3-bytes-before", scanChunkSize - 3, "𐐷"},
		{"4-byte-rune-1-byte-before", scanChunkSize - 1, "𐐷"},
	}
	for _, tc := range validCases {
		t.Run(tc.name, func(t *testing.T) {
			data := make([]byte, 0, tc.prefixLen+len(tc.runeBytes)+16)
			data = append(data, bytes.Repeat([]byte("a"), tc.prefixLen)...)
			data = append(data, []byte(tc.runeBytes+" fin.\n")...)
			tmp := writeTempBytes(t, data)
			got, err := DetectAndValidateMIME(tmp, "text/plain", "contrato-es.txt")
			if err != nil {
				t.Fatalf("UTF-8 válido cruzando frontera de chunk (%s) no debía fallar: %v", tc.name, err)
			}
			if got != "text/plain" {
				t.Fatalf("esperaba text/plain, obtuve %q", got)
			}
		})
	}

	t.Run("rechaza secuencia UTF-8 truncada al EOF", func(t *testing.T) {
		data := append(bytes.Repeat([]byte("a"), scanChunkSize-1), 0xE2, 0x82)
		tmp := writeTempBytes(t, data)
		if _, err := DetectAndValidateMIME(tmp, "text/plain", "truncado.txt"); err == nil {
			t.Fatal("debía rechazar UTF-8 truncado al final del archivo")
		}
	})
}
