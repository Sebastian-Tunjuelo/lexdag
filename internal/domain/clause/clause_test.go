package clause

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/text/unicode/norm"
)

const validFM = `---
doc_key: sla-cloud
title: Acuerdo de Nivel de Servicio
doc_type: sla
---
`

func assertParseErrCode(t *testing.T, err error, wantCode string) {
	t.Helper()
	if err == nil {
		t.Fatalf("esperaba error con código %q, obtuve nil", wantCode)
	}
	var pe *ParseError
	if !errors.As(err, &pe) {
		t.Fatalf("esperaba *ParseError con código %q, obtuve %T: %v", wantCode, err, err)
	}
	if pe.Code != wantCode {
		t.Fatalf("código de error = %q, esperaba %q (err: %v)", pe.Code, wantCode, err)
	}
	if !errors.Is(err, &ParseError{Code: wantCode}) {
		t.Fatalf("errors.Is debería coincidir con código %q", wantCode)
	}
}

func loadTestFixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("leer fixture %s: %v", name, err)
	}
	return b
}

func TestRF1_Normalize(t *testing.T) {
	t.Run("RF-1: Normalize elimina BOM, convierte CRLF/CR a LF, aplica NFC y recorta espacios finales", func(t *testing.T) {
		clean := loadTestFixture(t, "sla_base.md")
		cleanNorm := Normalize(clean)

		nfd := norm.NFD.Bytes(cleanNorm)
		withCRLF := strings.ReplaceAll(string(nfd), "\n", "  \t\r\n")
		withCR := strings.Replace(withCRLF, "\r\n", "\r", 3)
		dirty := append([]byte{0xEF, 0xBB, 0xBF}, []byte(withCR)...)

		got := Normalize(dirty)
		if !bytes.Equal(got, cleanNorm) {
			t.Fatalf("Normalize(dirty) difiere byte a byte de Normalize(clean)")
		}
		if bytes.HasPrefix(got, utf8BOM) {
			t.Fatalf("el resultado no debe conservar BOM UTF-8")
		}
		if bytes.ContainsRune(got, '\r') {
			t.Fatalf("el resultado no debe contener CR")
		}
		if !norm.NFC.IsNormal(got) {
			t.Fatalf("el resultado debe estar en forma Unicode NFC")
		}
		for i, line := range bytes.Split(got, []byte("\n")) {
			if bytes.HasSuffix(line, []byte(" ")) || bytes.HasSuffix(line, []byte("\t")) {
				t.Fatalf("línea %d conserva espacios/tabs finales: %q", i+1, string(line))
			}
		}
		if !bytes.Equal(Normalize(got), got) {
			t.Fatalf("Normalize debe ser idempotente")
		}

		// BOM UTF-8 duplicado debe eliminarse completamente para preservar idempotencia.
		doubleBOM := []byte{0xEF, 0xBB, 0xBF, 0xEF, 0xBB, 0xBF, 'h', 'o', 'l', 'a'}
		gotDouble := Normalize(doubleBOM)
		if string(gotDouble) != "hola" {
			t.Fatalf("Normalize(doubleBOM) = %x (%q), esperaba \"hola\"", gotDouble, string(gotDouble))
		}
		if bytes.HasPrefix(gotDouble, utf8BOM) {
			t.Fatalf("el resultado no debe conservar BOM UTF-8 duplicado")
		}
		if !bytes.Equal(Normalize(gotDouble), gotDouble) {
			t.Fatalf("Normalize debe ser idempotente ante BOM duplicado")
		}
	})
}

func TestRF2_Frontmatter(t *testing.T) {
	t.Run("RF-2: ParseDocument valida frontmatter YAML estricto (KnownFields, EOF, doc_key y terms)", func(t *testing.T) {
		validWithTerms := `---
doc_key: sla-cloud_2026
title: Acuerdo SaaS
doc_type: sla
terms:
  uptime_pct:
    value: "99.9"
    unit: percent
  notice_days:
    value: 30
    unit: days
  ratio_raw:
    value: 99.95
    unit: percent
---
Preámbulo mínimo.
`
		doc, err := ParseDocument([]byte(validWithTerms))
		if err != nil {
			t.Fatalf("esperaba frontmatter válido, obtuve: %v", err)
		}
		if doc.Meta.DocKey != "sla-cloud_2026" || doc.Meta.Title != "Acuerdo SaaS" || doc.Meta.DocType != "sla" {
			t.Fatalf("metadatos inesperados: %+v", doc.Meta)
		}
		if doc.Meta.Terms["uptime_pct"].Value != "99.9" {
			t.Fatalf("uptime_pct.Value = %q, esperaba 99.9", doc.Meta.Terms["uptime_pct"].Value)
		}
		if doc.Meta.Terms["notice_days"].Value != "30" {
			t.Fatalf("notice_days.Value = %q, esperaba 30", doc.Meta.Terms["notice_days"].Value)
		}
		if doc.Meta.Terms["ratio_raw"].Value != "99.95" {
			t.Fatalf("ratio_raw.Value = %q, esperaba 99.95", doc.Meta.Terms["ratio_raw"].Value)
		}

		// Cierre \n--- al EOF sin cuerpo.
		eofOnly := "---\ndoc_key: solo-meta\ntitle: Solo Meta\ndoc_type: nda\n---"
		docEOF, err := ParseDocument([]byte(eofOnly))
		if err != nil {
			t.Fatalf("frontmatter cerrado al EOF debe ser válido: %v", err)
		}
		if docEOF.Preamble != "" || len(docEOF.Clauses) != 0 {
			t.Fatalf("esperaba documento vacío sin cláusulas, obtuve: %+v", docEOF)
		}

		cases := []struct {
			name     string
			input    string
			wantCode string
		}{
			{"sin frontmatter", "## 1. Uno {#uno}\n\nTexto.\n", ErrCodeInvalidFrontmatter},
			{"sin cierre", "---\ndoc_key: a\ntitle: b\ndoc_type: c\nTexto", ErrCodeInvalidFrontmatter},
			{"yaml malformado", "---\ndoc_key: [invalido\n---\n", ErrCodeInvalidFrontmatter},
			{"campo desconocido", "---\ndoc_key: a\ntitle: b\ndoc_type: c\nextra: 1\n---\n", ErrCodeInvalidFrontmatter},
			{"campo desconocido en RawTerm", "---\ndoc_key: a\ntitle: b\ndoc_type: c\nterms:\n  x:\n    value: 1\n    unit: days\n    extra: true\n---\n", ErrCodeInvalidFrontmatter},
			{"term value null", "---\ndoc_key: a\ntitle: b\ndoc_type: c\nterms:\n  x:\n    value: null\n    unit: days\n---\n", ErrCodeInvalidFrontmatter},
			{"term value bool", "---\ndoc_key: a\ntitle: b\ndoc_type: c\nterms:\n  x:\n    value: true\n    unit: days\n---\n", ErrCodeInvalidFrontmatter},
			{"term value list", "---\ndoc_key: a\ntitle: b\ndoc_type: c\nterms:\n  x:\n    value: [1, 2]\n    unit: days\n---\n", ErrCodeInvalidFrontmatter},
			{"term value map", "---\ndoc_key: a\ntitle: b\ndoc_type: c\nterms:\n  x:\n    value:\n      nested: 1\n    unit: days\n---\n", ErrCodeInvalidFrontmatter},
			{"frontmatter vacio", "---\n---\n", ErrCodeMissingRequiredMetadata},
			{"falta doc_key", "---\ntitle: b\ndoc_type: c\n---\n", ErrCodeMissingRequiredMetadata},
			{"falta title", "---\ndoc_key: a\ndoc_type: c\n---\n", ErrCodeMissingRequiredMetadata},
			{"falta doc_type", "---\ndoc_key: a\ntitle: b\n---\n", ErrCodeMissingRequiredMetadata},
			{"doc_key mayusculas", "---\ndoc_key: SLA-Cloud\ntitle: b\ndoc_type: c\n---\n", ErrCodeInvalidDocKey},
			{"doc_key con espacio", "---\ndoc_key: sla cloud\ntitle: b\ndoc_type: c\n---\n", ErrCodeInvalidDocKey},
			{"doc_key traversal", "---\ndoc_key: ../sla\ntitle: b\ndoc_type: c\n---\n", ErrCodeInvalidDocKey},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				_, parseErr := ParseDocument([]byte(tc.input))
				assertParseErrCode(t, parseErr, tc.wantCode)
			})
		}
	})
}

func TestRF3_StrictGrammar(t *testing.T) {
	t.Run("RF-3: ParseDocument exige ATX no vacio con {#id} unico y rechaza setext, anidados, HTML crudo y esquemas peligrosos", func(t *testing.T) {
		// Documento válido solo con preámbulo (0 cláusulas).
		onlyPreamble, err := ParseDocument([]byte(validFM + "Solo texto de preámbulo.\n"))
		if err != nil {
			t.Fatalf("documento solo con preámbulo debe ser válido: %v", err)
		}
		if len(onlyPreamble.Clauses) != 0 || onlyPreamble.Preamble != "Solo texto de preámbulo." {
			t.Fatalf("preámbulo/cláusulas inesperados: %+v", onlyPreamble)
		}

		// Documento válido con saltos de nivel, tabla GFM y código fenced con '#'.
		validComplex := validFM + `
## 1. Inicio en H2 {#inicio}

| A | B |
|---|---|
| 1 | 2 |

` + "```sh\n# no es heading\necho hola\n```" + `

#### 1.1 Salto a H4 {#salto-h4}

Detalle.

###### 1.1.1 Nivel 6 {#nivel-6}

Cierre.
`
		doc, err := ParseDocument([]byte(validComplex))
		if err != nil {
			t.Fatalf("documento válido complejo falló: %v", err)
		}
		if len(doc.Clauses) != 3 {
			t.Fatalf("esperaba 3 cláusulas, obtuve %d", len(doc.Clauses))
		}
		if doc.Clauses[1].ParentID != "inicio" || doc.Clauses[1].Position != 0 {
			t.Fatalf("salto H2->H4 mal enlazado: %+v", doc.Clauses[1])
		}
		if doc.Clauses[2].ParentID != "salto-h4" || doc.Clauses[2].Level != 6 {
			t.Fatalf("nivel 6 mal enlazado: %+v", doc.Clauses[2])
		}
		if !strings.Contains(doc.Clauses[0].NormalizedBody, "| A | B |") {
			t.Fatalf("la tabla GFM debe conservarse en NormalizedBody")
		}

		invalidCases := []struct {
			name     string
			body     string
			wantCode string
		}{
			{"sin id", "## 1. Sin identificador\n\nTexto.\n", ErrCodeMissingClauseID},
			{"id invalido mayusculas", "## 1. Uno {#Uno}\n", ErrCodeInvalidClauseID},
			{"id invalido guion inicial", "## 1. Uno {#-uno}\n", ErrCodeInvalidClauseID},
			{"heading vacio con id", "## {#vacio}\n", ErrCodeEmptyHeading},
			{"heading solo ordinal con id", "## 1. {#vacio-ord}\n", ErrCodeEmptyHeading},
			{"heading vacio sin id", "##\n", ErrCodeEmptyHeading},
			{"id duplicado", "## 1. Uno {#dup}\n\nA.\n\n## 2. Dos {#dup}\n\nB.\n", ErrCodeDuplicateClauseID},
			{"setext igual", "Titulo {#setext}\n===\n\nTexto.\n", ErrCodeSetextHeadingForbidden},
			{"setext guion", "Titulo {#setext}\n---\n\nTexto.\n", ErrCodeSetextHeadingForbidden},
			{"setext empezando con numeral", "#notatx {#setext-hash}\n===\n\nTexto.\n", ErrCodeSetextHeadingForbidden},
			{"setext multilinea con numeral", "#notatx\nlinea2 {#setext-multi}\n===\n\nTexto.\n", ErrCodeSetextHeadingForbidden},
			{"setext 7 numerales", "####### Siete {#siete}\n===\n\nTexto.\n", ErrCodeSetextHeadingForbidden},
			{"heading en blockquote", "> ## 1. Citado {#citado}\n", ErrCodeNestedHeadingForbidden},
			{"heading en lista", "- ## 1. En lista {#lista}\n", ErrCodeNestedHeadingForbidden},
			{"html bloque", "## 1. Html {#html}\n\n<div>hola</div>\n", ErrCodeRawHTMLForbidden},
			{"html comentario", "## 1. Html {#html}\n\n<!-- oculto -->\n", ErrCodeRawHTMLForbidden},
			{"html inline", "## 1. Html {#html}\n\nTexto <span>x</span>.\n", ErrCodeRawHTMLForbidden},
			{"link javascript", "## 1. X {#x}\n\n[clic](javascript:alert(1))\n", ErrCodeUnsafeLinkScheme},
			{"link javascript entidad html", "## 1. X {#x}\n\n[clic](&#106;avascript:alert(1))\n", ErrCodeUnsafeLinkScheme},
			{"link javascript tab entidad", "## 1. X {#x}\n\n[clic](java&#x09;script:alert(1))\n", ErrCodeUnsafeLinkScheme},
			{"link javascript lf entidad", "## 1. X {#x}\n\n[clic](java&#x0a;script:alert(1))\n", ErrCodeUnsafeLinkScheme},
			{"link javascript control char", "## 1. X {#x}\n\n[clic](&#x01;javascript:alert(1))\n", ErrCodeUnsafeLinkScheme},
			{"link data", "## 1. X {#x}\n\n[clic](data:text/html,hi)\n", ErrCodeUnsafeLinkScheme},
			{"link vbscript", "## 1. X {#x}\n\n[clic](VBSCRIPT:msgbox(1))\n", ErrCodeUnsafeLinkScheme},
			{"imagen data", "## 1. X {#x}\n\n![img](data:image/svg+xml;base64,abc)\n", ErrCodeUnsafeLinkScheme},
			{"imagen data entidad html", "## 1. X {#x}\n\n![img](&#100;ata:image/svg+xml;base64,abc)\n", ErrCodeUnsafeLinkScheme},
			{"autolink javascript", "## 1. X {#x}\n\n<javascript:alert(1)>\n", ErrCodeUnsafeLinkScheme},
		}

		for _, tc := range invalidCases {
			t.Run(tc.name, func(t *testing.T) {
				_, parseErr := ParseDocument([]byte(validFM + tc.body))
				assertParseErrCode(t, parseErr, tc.wantCode)
			})
		}
	})
}

func TestRF4_PreambleAndParentBody(t *testing.T) {
	t.Run("RF-4: Preambulo separado y edicion de hija no altera NormalizedBody del padre", func(t *testing.T) {
		base, err := ParseDocument(loadTestFixture(t, "sla_base.md"))
		if err != nil {
			t.Fatalf("parse base: %v", err)
		}
		branchB, err := ParseDocument(loadTestFixture(t, "sla_branch_b.md"))
		if err != nil {
			t.Fatalf("parse branchB: %v", err)
		}

		if !strings.Contains(base.Preamble, "Bonterms Service Level Agreement") {
			t.Fatalf("preámbulo esperado ausente, obtuve: %q", base.Preamble)
		}

		parentBase := base.Clauses[base.ByID["limitacion-responsabilidad"]]
		parentB := branchB.Clauses[branchB.ByID["limitacion-responsabilidad"]]
		if parentBase.NormalizedBody != parentB.NormalizedBody {
			t.Fatalf("editar hija cambió NormalizedBody del padre:\nbase: %q\nb:    %q", parentBase.NormalizedBody, parentB.NormalizedBody)
		}

		childBase := base.Clauses[base.ByID["tope-general"]]
		childB := branchB.Clauses[branchB.ByID["tope-general"]]
		if childBase.NormalizedBody == childB.NormalizedBody {
			t.Fatalf("esperaba cambio en NormalizedBody de la hija")
		}
	})
}

func TestRF5_StripOrdinalPrefix(t *testing.T) {
	t.Run("RF-5: StripOrdinalPrefix iguala ordinales con puntuador sin alterar cardinales como 30 dias", func(t *testing.T) {
		src := validFM + `
## 4. Limitación de responsabilidad {#limitacion-responsabilidad}

A.

## 7. Limitación de responsabilidad {#limitacion-responsabilidad-2}

B.

## 30 días de preaviso {#preaviso}

C.

## 2026 Anexo de Tarifas {#anexo}

D.
`
		doc, err := ParseDocument([]byte(src))
		if err != nil {
			t.Fatalf("parse falló: %v", err)
		}
		c4 := doc.Clauses[doc.ByID["limitacion-responsabilidad"]]
		c7 := doc.Clauses[doc.ByID["limitacion-responsabilidad-2"]]
		if c4.NormalizedHeading != "Limitación de responsabilidad" || c4.NormalizedHeading != c7.NormalizedHeading {
			t.Fatalf("4. y 7. deben igualarse: %q vs %q", c4.NormalizedHeading, c7.NormalizedHeading)
		}
		if c4.RawHeading != "4. Limitación de responsabilidad" {
			t.Fatalf("RawHeading no se conservó: %q", c4.RawHeading)
		}

		c30 := doc.Clauses[doc.ByID["preaviso"]]
		if c30.NormalizedHeading != "30 días de preaviso" {
			t.Fatalf("cardinal '30 días de preaviso' fue alterado: %q", c30.NormalizedHeading)
		}
		c2026 := doc.Clauses[doc.ByID["anexo"]]
		if c2026.NormalizedHeading != "2026 Anexo de Tarifas" {
			t.Fatalf("cardinal '2026 Anexo de Tarifas' fue alterado: %q", c2026.NormalizedHeading)
		}

		if got := StripOrdinalPrefix("4.1.2) Subcláusula {#sub}"); got != "Subcláusula" {
			t.Fatalf("esperaba 'Subcláusula', obtuve %q", got)
		}
	})
}

func TestRF6_CrossRefsAndDangling(t *testing.T) {
	t.Run("RF-6: CheckDanglingRefs valida referencias desde clausulas y preambulo (incluyendo #preambulo) e ignora codigo/externos", func(t *testing.T) {
		src := validFM + `
Ver [Definiciones](#definiciones) y [Rota preámbulo](#no-existe-pre).

## 1. Niveles [Tabla](#tabla) {#niveles}

Consultar [**Tabla**](#tabla), el [Preámbulo](#preambulo), ` + "`[Falso](#no-existe-code)`" + `, [Externo](https://commonpaper.com) y [Faltante](#no-existe).

| Col | Ref |
|---|---|
| 1 | [En tabla](#definiciones) |

## 2. Definiciones {#definiciones}

Texto.

## 3. Tabla {#tabla}

Texto.
`
		doc, err := ParseDocument([]byte(src))
		if err != nil {
			t.Fatalf("parse falló: %v", err)
		}

		if len(doc.PreambleLinks) != 2 || doc.PreambleLinks[0] != "definiciones" || doc.PreambleLinks[1] != "no-existe-pre" {
			t.Fatalf("PreambleLinks inesperados: %+v", doc.PreambleLinks)
		}

		niveles := doc.Clauses[doc.ByID["niveles"]]
		wantLinks := []string{"tabla", "tabla", "preambulo", "no-existe", "definiciones"}
		if strings.Join(niveles.Links, ",") != strings.Join(wantLinks, ",") {
			t.Fatalf("niveles.Links = %v, esperaba %v", niveles.Links, wantLinks)
		}

		dangling := CheckDanglingRefs(doc)
		if len(dangling) != 2 {
			t.Fatalf("esperaba 2 referencias colgantes, obtuve: %+v", dangling)
		}
		if dangling[0].Code != ErrCodeDanglingClauseReference || dangling[0].FromClauseID != "preambulo" || dangling[0].TargetID != "no-existe-pre" {
			t.Fatalf("dangling[0] inesperado: %+v", dangling[0])
		}
		if dangling[1].Code != ErrCodeDanglingClauseReference || dangling[1].FromClauseID != "niveles" || dangling[1].TargetID != "no-existe" {
			t.Fatalf("dangling[1] inesperado: %+v", dangling[1])
		}

		// Sin preámbulo, #preambulo es una referencia colgante.
		noPreamble := validFM + "## 1. Uno {#uno}\n\nVer [Preámbulo](#preambulo).\n"
		docNoPre, err := ParseDocument([]byte(noPreamble))
		if err != nil {
			t.Fatalf("parse sin preámbulo falló: %v", err)
		}
		danglingNoPre := CheckDanglingRefs(docNoPre)
		if len(danglingNoPre) != 1 || danglingNoPre[0].TargetID != "preambulo" || danglingNoPre[0].FromClauseID != "uno" {
			t.Fatalf("esperaba #preambulo colgante sin preámbulo, obtuve: %+v", danglingNoPre)
		}
	})
}

func TestRF7_FormatIDs(t *testing.T) {
	t.Run("RF-7: FormatIDs normaliza, omite frontmatter/fenced, evita colisiones globales, preserva IDs y es idempotente", func(t *testing.T) {
		raw := "---\r\n# comentario yaml\r\ndoc_key: demo\r\ntitle: Demo\r\ndoc_type: sla\r\n---\r\n" +
			"## 1. Mi Título\r\n\r\n" +
			"```md\r\n## No debe tocarse\r\n```\r\n\r\n" +
			"~~~\r\n## Tampoco este\r\n~~~\r\n\r\n" +
			"## 2. Mi Título\r\n\r\n" +
			"## 3. ???\r\n\r\n" +
			"## 4. Año y España {#custom-id}\r\n\r\n" +
			"## 5. Otro {#mi-titulo-2}\r\n"

		formatted, err := FormatIDs([]byte(raw))
		if err != nil {
			t.Fatalf("FormatIDs falló: %v", err)
		}
		out := string(formatted)

		for _, want := range []string{
			"# comentario yaml\n",
			"## 1. Mi Título {#mi-titulo}",
			"```md\n## No debe tocarse\n```",
			"~~~\n## Tampoco este\n~~~",
			"## 2. Mi Título {#mi-titulo-3}",
			"## 3. ??? {#clausula}",
			"## 4. Año y España {#custom-id}",
			"## 5. Otro {#mi-titulo-2}",
		} {
			if !strings.Contains(out, want) {
				t.Fatalf("salida de FormatIDs no contiene %q:\n%s", want, out)
			}
		}

		// Idempotencia.
		twice, err := FormatIDs(formatted)
		if err != nil {
			t.Fatalf("segunda llamada FormatIDs falló: %v", err)
		}
		if !bytes.Equal(formatted, twice) {
			t.Fatalf("FormatIDs no es idempotente:\n1ra:\n%s\n2da:\n%s", string(formatted), string(twice))
		}

		// Frontmatter mal delimitado devuelve INVALID_FRONTMATTER.
		_, errBad := FormatIDs([]byte("---\ndoc_key: demo\n## Sin cierre\n"))
		assertParseErrCode(t, errBad, ErrCodeInvalidFrontmatter)
	})

	t.Run("RF-7: FormatIDs elimina hashes ATX de cierre antes de concatenar {#id}", func(t *testing.T) {
		raw := validFM +
			"## 1. Objeto ##\n\nTexto uno.\n\n" +
			"### Confidencialidad ###   \n\nTexto dos.\n\n" +
			"## ###\n\nTexto tres.\n"

		formatted, err := FormatIDs([]byte(raw))
		if err != nil {
			t.Fatalf("FormatIDs falló: %v", err)
		}
		out := string(formatted)

		for _, want := range []string{
			"## 1. Objeto {#objeto}\n",
			"### Confidencialidad {#confidencialidad}\n",
			"## {#clausula}\n",
		} {
			if !strings.Contains(out, want) {
				t.Fatalf("salida de FormatIDs no contiene %q:\n%s", want, out)
			}
		}
		for _, forbidden := range []string{"Objeto ## {#", "Confidencialidad ### {#", "## ### {#"} {
			if strings.Contains(out, forbidden) {
				t.Fatalf("salida de FormatIDs no debe conservar hashes de cierre %q:\n%s", forbidden, out)
			}
		}

		// Idempotencia.
		twice, err := FormatIDs(formatted)
		if err != nil {
			t.Fatalf("segunda llamada FormatIDs falló: %v", err)
		}
		if !bytes.Equal(formatted, twice) {
			t.Fatalf("FormatIDs no es idempotente:\n1ra:\n%s\n2da:\n%s", string(formatted), string(twice))
		}

		// Round-trip con ParseDocument (excluyendo el encabezado vacío '## {#clausula}').
		roundTripSrc := validFM + "## 1. Objeto ##\n\nTexto uno.\n\n### Confidencialidad ###   \n\nTexto dos.\n"
		roundTripFmt, err := FormatIDs([]byte(roundTripSrc))
		if err != nil {
			t.Fatalf("FormatIDs round-trip falló: %v", err)
		}
		doc, err := ParseDocument(roundTripFmt)
		if err != nil {
			t.Fatalf("ParseDocument tras FormatIDs falló: %v\n%s", err, string(roundTripFmt))
		}
		if len(doc.Clauses) != 2 || doc.Clauses[0].ID != "objeto" || doc.Clauses[1].ID != "confidencialidad" {
			t.Fatalf("cláusulas inesperadas tras round-trip: %+v", doc.Clauses)
		}
	})
}
