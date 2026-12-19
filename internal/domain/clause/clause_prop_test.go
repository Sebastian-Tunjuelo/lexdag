package clause

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"golang.org/x/text/unicode/norm"
	"pgregory.net/rapid"
)

func TestRF8_RapidPropertiesAndFuzz(t *testing.T) {
	t.Run("RF-8: Propiedades rapid de Normalize/FormatIDs y FuzzParseDocument sin panicos", func(t *testing.T) {
		// 1. Idempotencia de Normalize.
		rapid.Check(t, func(rt *rapid.T) {
			raw := rapid.SliceOf(rapid.Byte()).Draw(rt, "raw")
			bomCount := rapid.IntRange(0, 2).Draw(rt, "bom_count")
			for range bomCount {
				raw = append(append([]byte{}, utf8BOM...), raw...)
			}
			once := Normalize(raw)
			twice := Normalize(once)
			if !bytes.Equal(once, twice) {
				rt.Fatalf("Normalize no es idempotente")
			}
		})

		// 2. Paridad BOM / CRLF / CR / NFD / espacios finales vs NFC/LF limpio.
		rapid.Check(t, func(rt *rapid.T) {
			text := rapid.StringOf(rapid.SampledFrom([]rune("abcde áéíóú ñ \n\t"))).Draw(rt, "text")
			clean := Normalize([]byte(text))

			dirtyStr := string(norm.NFD.Bytes(clean))
			dirtyStr = strings.ReplaceAll(dirtyStr, "\n", " \t\r\n")
			if rapid.Bool().Draw(rt, "use_cr") {
				dirtyStr = strings.ReplaceAll(dirtyStr, "\r\n", "\r")
			}
			dirty := []byte(dirtyStr)
			bomCount := rapid.IntRange(0, 3).Draw(rt, "bom_count")
			for range bomCount {
				dirty = append(append([]byte{}, utf8BOM...), dirty...)
			}
			got := Normalize(dirty)
			if !bytes.Equal(got, clean) {
				rt.Fatalf("paridad rota:\nclean: %q\ngot:   %q", string(clean), string(got))
			}
		})

		// 3. Idempotencia y preservación de IDs existentes en FormatIDs.
		rapid.Check(t, func(rt *rapid.T) {
			count := rapid.IntRange(1, 8).Draw(rt, "count")
			var b strings.Builder
			b.WriteString("---\ndoc_key: prop-doc\ntitle: Propiedades\ndoc_type: sla\n---\n")

			var preserved []string
			hasFence := false
			for i := 0; i < count; i++ {
				level := rapid.IntRange(1, 6).Draw(rt, fmt.Sprintf("lvl_%d", i))
				hashes := strings.Repeat("#", level)
				title := rapid.SampledFrom([]string{"Obligación", "Términos clave", "España", "???", "Pago"}).Draw(rt, fmt.Sprintf("title_%d", i))
				if rapid.Bool().Draw(rt, fmt.Sprintf("has_id_%d", i)) {
					id := fmt.Sprintf("keep-%d", i)
					line := fmt.Sprintf("%s %d. %s {#%s}", hashes, i+1, title, id)
					preserved = append(preserved, line)
					b.WriteString(line + "\n\n")
				} else {
					fmt.Fprintf(&b, "%s %d. %s\n\n", hashes, i+1, title)
				}
				if rapid.Bool().Draw(rt, fmt.Sprintf("fence_%d", i)) {
					hasFence = true
					b.WriteString("```md\n## Intacto\n```\n\n")
				}
			}

			first, err := FormatIDs([]byte(b.String()))
			if err != nil {
				rt.Fatalf("FormatIDs falló en documento válido: %v", err)
			}
			second, err := FormatIDs(first)
			if err != nil {
				rt.Fatalf("segunda FormatIDs falló: %v", err)
			}
			if !bytes.Equal(first, second) {
				rt.Fatalf("FormatIDs no es idempotente:\n1:\n%s\n2:\n%s", string(first), string(second))
			}
			firstStr := string(first)
			for _, line := range preserved {
				if !strings.Contains(firstStr, line) {
					rt.Fatalf("FormatIDs alteró línea con ID existente %q:\n%s", line, firstStr)
				}
			}
			if hasFence && !strings.Contains(firstStr, "```md\n## Intacto\n```") {
				rt.Fatalf("bloque fenced fue modificado")
			}
		})
	})
}

func FuzzParseDocument(f *testing.F) {
	seeds := [][]byte{
		[]byte("---\ndoc_key: a\ntitle: B\ndoc_type: sla\n---\nPreámbulo\n\n## 1. Uno {#uno}\n\nVer [Dos](#dos).\n\n## 2. Dos {#dos}\n"),
		[]byte("---\ndoc_key: empty\ntitle: Empty\ndoc_type: nda\n---\nSolo preámbulo."),
		[]byte("---\n---\n"),
		[]byte("---\ndoc_key: bad\n"),
		[]byte("---\ndoc_key: a\ntitle: b\ndoc_type: c\n---\n## {#id}\n"),
		[]byte("---\ndoc_key: a\ntitle: b\ndoc_type: c\n---\n##\n"),
		[]byte("---\ndoc_key: a\ntitle: b\ndoc_type: c\n---\n<div>raw</div>\n[x](javascript:alert(1))\n"),
		[]byte{0xEF, 0xBB, 0xBF, '-', '-', '-', '\r', '\n', 0xFF, 0xFE},
	}
	for _, s := range seeds {
		f.Add(s)
	}
	f.Fuzz(func(_ *testing.T, data []byte) {
		doc, err := ParseDocument(data)
		if err == nil && doc != nil {
			_ = CheckDanglingRefs(doc)
		}
		_, _ = FormatIDs(data)
	})
}
