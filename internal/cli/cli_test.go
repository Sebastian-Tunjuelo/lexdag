package cli

import (
	"bytes"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/clause"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/dag"
	"github.com/spf13/cobra"
)

func execCLI(args []string, stdin string) (code int, stdout, stderr string) {
	var outBuf, errBuf bytes.Buffer
	code = Execute(args, strings.NewReader(stdin), &outBuf, &errBuf, "0.1.0-test")
	return code, outBuf.String(), errBuf.String()
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func readTestFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(data)
}

func TestRF1_RootCmdSubcommandsJSONAndHITL(t *testing.T) {
	t.Run("RF-1: NewRootCmdWithDeps registra comandos v0.1 y v0.2 en espanol, prohibe approve/merge/review/push/pull/clone en todo el arbol y pasa check-guardrails", func(t *testing.T) {
		root := NewRootCmdWithDeps("0.2.0-test", Deps{Secrets: NewMemorySecretStore()})
		expected := map[string]bool{
			// v0.1 locales
			"fmt":          false,
			"diff":         false,
			"check":        false,
			"keygen":       false,
			"verify":       false,
			"merge-driver": false,
			// v0.2 remotos
			"auth":     false,
			"repo":     false,
			"branch":   false,
			"commit":   false,
			"blame":    false,
			"evidence": false,
			"pr":       false,
		}
		forbidden := map[string]bool{
			"approve": true,
			"merge":   true,
			"review":  true,
			"push":    true,
			"pull":    true,
			"clone":   true,
		}

		for _, c := range root.Commands() {
			if _, ok := expected[c.Name()]; ok {
				expected[c.Name()] = true
			}
		}
		for name, found := range expected {
			if !found {
				t.Fatalf("falta subcomando obligatorio %q", name)
			}
		}

		var walk func(cmd *cobra.Command)
		walk = func(cmd *cobra.Command) {
			for _, sub := range cmd.Commands() {
				if forbidden[strings.ToLower(sub.Name())] {
					t.Fatalf("subcomando prohibido registrado bajo %q: %q", cmd.CommandPath(), sub.Name())
				}
				for _, alias := range sub.Aliases {
					if forbidden[strings.ToLower(alias)] {
						t.Fatalf("alias prohibido registrado en %q: %q", sub.CommandPath(), alias)
					}
				}
				walk(sub)
			}
		}
		walk(root)

		// Ayuda en español con aviso legal y nota HITL.
		code, stdout, stderr := execCLI([]string{"--help"}, "")
		if code != 0 {
			t.Fatalf("--help falló: code=%d stderr=%s", code, stderr)
		}
		if !strings.Contains(stdout, "no constituye asesoría legal") {
			t.Fatalf("--help no contiene el aviso legal esperado:\n%s", stdout)
		}

		// Error de subcomando prohibido en --json (raíz y subárbol pr).
		for f := range forbidden {
			code, stdout, _ := execCLI([]string{"--json", f}, "")
			if code != 2 {
				t.Fatalf("comando prohibido %q devolvió code=%d, esperado 2", f, code)
			}
			var env jsonErrorEnvelope
			if err := json.Unmarshal([]byte(stdout), &env); err != nil {
				t.Fatalf("salida --json inválida para %q: %v\nraw=%s", f, err, stdout)
			}
			if env.OK || env.Error.Code != "INVALID_ARGUMENTS" || env.Error.Message == "" {
				t.Fatalf("envelope JSON inesperado para %q: %+v", f, env)
			}
			if strings.Contains(env.Error.Message, "unknown command") {
				t.Fatalf("mensaje de error de subcomando sin traducir al español: %q", env.Error.Message)
			}
		}
		for _, prBad := range []string{"approve", "merge", "review"} {
			code, stdout, _ := execCLI([]string{"--json", "pr", prBad}, "")
			if code != 2 {
				t.Fatalf("pr %q devolvió code=%d, esperado 2", prBad, code)
			}
			var env jsonErrorEnvelope
			if err := json.Unmarshal([]byte(stdout), &env); err != nil {
				t.Fatalf("salida --json inválida para pr %q: %v\nraw=%s", prBad, err, stdout)
			}
			if env.OK || env.Error.Code != "INVALID_ARGUMENTS" {
				t.Fatalf("envelope JSON inesperado para pr %q: %+v", prBad, env)
			}
		}

		// Errores nativos de Cobra traducidos 100 % al español.
		cobraCases := []struct {
			args      []string
			forbidden []string
		}{
			{[]string{"check"}, []string{"requires at least", "only received"}},
			{[]string{"diff", "uno.md"}, []string{"accepts ", "received"}},
			{[]string{"merge-driver", "a.md", "b.md"}, []string{"accepts between", "received"}},
			{[]string{"keygen"}, []string{"required flag(s)", "not set"}},
			{[]string{"fmt", "--write", "--check", "a.md"}, []string{"if any flags in the group", "were all set"}},
		}
		for _, tc := range cobraCases {
			code, _, stderr := execCLI(tc.args, "")
			if code != 2 {
				t.Fatalf("args %v esperaba code=2, got %d stderr=%q", tc.args, code, stderr)
			}
			for _, bad := range tc.forbidden {
				if strings.Contains(stderr, bad) {
					t.Fatalf("args %v dejó fragmento en inglés %q en stderr: %q", tc.args, bad, stderr)
				}
			}
		}

		// Versión.
		code, stdout, _ = execCLI([]string{"--version"}, "")
		if code != 0 || !strings.Contains(stdout, "0.1.0-test") {
			t.Fatalf("--version inesperado: code=%d stdout=%q", code, stdout)
		}
	})
}

func TestRF2_FmtCommand(t *testing.T) {
	t.Run("RF-2: lexdag fmt formatea stdout, stdin, --write atomico idempotente y --check con codigos de salida", func(t *testing.T) {
		tmp := t.TempDir()
		unformatted := "\xEF\xBB\xBF---\r\ndoc_key: demo\r\ntitle: Demo\r\ndoc_type: nda\r\n---\r\n\r\n## 1. Confidencialidad\r\n\r\nTexto.\r\n\r\n### 1.1 Excepciones {#excepciones-custom}\r\n\r\nDetalle.\r\n"
		expectedFmt := "---\ndoc_key: demo\ntitle: Demo\ndoc_type: nda\n---\n\n## 1. Confidencialidad {#confidencialidad}\n\nTexto.\n\n### 1.1 Excepciones {#excepciones-custom}\n\nDetalle.\n"

		// stdin -> stdout.
		code, stdout, stderr := execCLI([]string{"fmt", "-"}, unformatted)
		if code != 0 || stderr != "" {
			t.Fatalf("fmt stdin falló: code=%d stderr=%s", code, stderr)
		}
		if stdout != expectedFmt {
			t.Fatalf("fmt stdin mismatch:\ngot:\n%q\nwant:\n%q", stdout, expectedFmt)
		}

		// Archivo único -> stdout sin modificar disco.
		p1 := filepath.Join(tmp, "a.md")
		p2 := filepath.Join(tmp, "b.md")
		writeTestFile(t, p1, unformatted)
		writeTestFile(t, p2, expectedFmt)

		code, stdout, _ = execCLI([]string{"fmt", p1}, "")
		if code != 0 || stdout != expectedFmt {
			t.Fatalf("fmt archivo único falló: code=%d stdout=%q", code, stdout)
		}
		if got := readTestFile(t, p1); got != unformatted {
			t.Fatalf("fmt sin --write modificó el archivo")
		}

		// Múltiples archivos sin --write ni --check -> exit 2.
		code, _, _ = execCLI([]string{"fmt", p1, p2}, "")
		if code != 2 {
			t.Fatalf("fmt múltiples sin flags: code=%d, esperado 2", code)
		}

		// --write y --check mutuamente exclusivos -> exit 2.
		code, _, _ = execCLI([]string{"fmt", "--write", "--check", p1}, "")
		if code != 2 {
			t.Fatalf("fmt --write --check: code=%d, esperado 2", code)
		}

		// --write con stdin '-' -> exit 2.
		code, _, _ = execCLI([]string{"fmt", "--write", "-"}, unformatted)
		if code != 2 {
			t.Fatalf("fmt --write - : code=%d, esperado 2", code)
		}

		// --check detecta desactualizado con código 1 y JSON estructurado.
		code, stdout, _ = execCLI([]string{"--json", "fmt", "--check", p1, p2}, "")
		if code != 1 {
			t.Fatalf("fmt --check esperaba código 1, got %d stdout=%s", code, stdout)
		}
		var checkRes fmtResultJSON
		if err := json.Unmarshal([]byte(stdout), &checkRes); err != nil {
			t.Fatalf("JSON inválido en fmt --check: %v\nraw=%s", err, stdout)
		}
		if checkRes.OK || len(checkRes.Outdated) != 1 || checkRes.Outdated[0] != filepath.ToSlash(p1) {
			t.Fatalf("resultado inesperado en fmt --check: %+v", checkRes)
		}

		// --write idempotente.
		code, _, stderr = execCLI([]string{"fmt", "--write", p1, p2}, "")
		if code != 0 {
			t.Fatalf("fmt --write falló: code=%d stderr=%s", code, stderr)
		}
		if got := readTestFile(t, p1); got != expectedFmt {
			t.Fatalf("fmt --write no produjo salida esperada:\ngot:\n%q\nwant:\n%q", got, expectedFmt)
		}
		code, stdout, _ = execCLI([]string{"--json", "fmt", "--write", p1, p2}, "")
		if code != 0 {
			t.Fatalf("fmt --write segunda pasada falló: code=%d", code)
		}
		var wRes fmtResultJSON
		if err := json.Unmarshal([]byte(stdout), &wRes); err != nil {
			t.Fatalf("JSON inválido en segunda pasada fmt --write: %v", err)
		}
		if wRes.Changed || len(wRes.Updated) != 0 {
			t.Fatalf("fmt --write no fue idempotente: %+v", wRes)
		}

		// --check ahora devuelve 0.
		code, _, _ = execCLI([]string{"fmt", "--check", p1, p2}, "")
		if code != 0 {
			t.Fatalf("fmt --check tras --write esperaba 0, got %d", code)
		}

		// INVALID_FRONTMATTER no modifica el archivo original.
		badPath := filepath.Join(tmp, "bad.md")
		badContent := "---\ndoc_key: sin-cierre\n## 1. Titulo\n"
		writeTestFile(t, badPath, badContent)
		code, stdout, _ = execCLI([]string{"--json", "fmt", "--write", badPath}, "")
		if code != 1 {
			t.Fatalf("fmt --write con frontmatter inválido esperaba 1, got %d", code)
		}
		if !strings.Contains(stdout, clause.ErrCodeInvalidFrontmatter) {
			t.Fatalf("esperaba código %s en stdout: %s", clause.ErrCodeInvalidFrontmatter, stdout)
		}
		if got := readTestFile(t, badPath); got != badContent {
			t.Fatalf("fmt --write modificó un archivo con error")
		}

		// Lote mixto: si un segundo archivo falla, el primero tampoco debe modificarse.
		validUnformattedPath := filepath.Join(tmp, "valid-unformatted.md")
		writeTestFile(t, validUnformattedPath, unformatted)
		code, stdout, _ = execCLI([]string{"--json", "fmt", "--write", validUnformattedPath, badPath}, "")
		if code != 1 {
			t.Fatalf("fmt --write en lote con error esperaba 1, got %d stdout=%s", code, stdout)
		}
		if got := readTestFile(t, validUnformattedPath); got != unformatted {
			t.Fatalf("fmt --write modificó parcialmente %s antes de fallar en %s", validUnformattedPath, badPath)
		}
		if got := readTestFile(t, badPath); got != badContent {
			t.Fatalf("fmt --write modificó un archivo inválido en lote")
		}
	})
}

func TestRF3_DiffCommand(t *testing.T) {
	t.Run("RF-3: lexdag diff reporta banderas ortogonales, terminos canonicos, reglas opcionales, --json y --exit-code", func(t *testing.T) {
		tmp := t.TempDir()

		base := `---
doc_key: sla-cloud
title: SLA Demo
doc_type: sla
terms:
  uptime_sla_pct:
    value: "99.9"
    unit: percent
---
## 1. Intro {#intro}

Inicio.

## 2. Limitación {#limitacion}

Tope de 12 meses.

## 3. Cierre {#cierre}

Fin.
`
		renumbered := `---
doc_key: sla-cloud
title: SLA Demo
doc_type: sla
terms:
  uptime_sla_pct:
    value: "99.90"
    unit: percent
---
## 10. Intro {#intro}

Inicio.

## 20. Limitación {#limitacion}

Tope de 12 meses.

## 30. Cierre {#cierre}

Fin.
`
		reordered := `---
doc_key: sla-cloud
title: SLA Demo
doc_type: sla
terms:
  uptime_sla_pct:
    value: "99.5"
    unit: percent
---
## 1. Intro {#intro}

Inicio.

## 2. Cierre {#cierre}

Fin.

## 3. Limitación {#limitacion}

Tope de 12 meses.
`
		rulesBase := "version: 1\nrules: []\n"
		rulesTarget := `version: 1
rules:
  - id: r1
    left:
      doc_key: sla-cloud
      term: uptime_sla_pct
    op: ">="
    right:
      doc_key: csa-cloud
      term: uptime_sla_pct
`
		pBase := filepath.Join(tmp, "base.md")
		pRen := filepath.Join(tmp, "ren.md")
		pOrd := filepath.Join(tmp, "ord.md")
		pRB := filepath.Join(tmp, "rb.yaml")
		pRT := filepath.Join(tmp, "rt.yaml")
		writeTestFile(t, pBase, base)
		writeTestFile(t, pRen, renumbered)
		writeTestFile(t, pOrd, reordered)
		writeTestFile(t, pRB, rulesBase)
		writeTestFile(t, pRT, rulesTarget)

		// Renumeración pura + término equivalente (99.9 == 99.90): sin cambios.
		code, stdout, stderr := execCLI([]string{"diff", "--exit-code", pBase, pRen}, "")
		if code != 0 {
			t.Fatalf("renumeración pura esperaba exit 0, got %d stdout=%s stderr=%s", code, stdout, stderr)
		}
		if !strings.Contains(stdout, "Sin cambios") {
			t.Fatalf("esperaba 'Sin cambios', got:\n%s", stdout)
		}

		// Reordenamiento + término cambiado + reglas cambiadas.
		code, stdout, _ = execCLI([]string{"--json", "diff", "--exit-code", "--rules-base", pRB, "--rules-target", pRT, pBase, pOrd}, "")
		if code != 1 {
			t.Fatalf("diff con cambios y --exit-code esperaba exit 1, got %d stdout=%s", code, stdout)
		}
		var rep diffReportJSON
		if err := json.Unmarshal([]byte(stdout), &rep); err != nil {
			t.Fatalf("JSON inválido en diff: %v\nraw=%s", err, stdout)
		}
		if !rep.HasChanges || !rep.RulesChanged || len(rep.TermChanges) != 1 {
			t.Fatalf("reporte diff inesperado: %+v", rep)
		}
		if rep.TermChanges[0].Old.CanonicalValue != "99.9" || rep.TermChanges[0].New.CanonicalValue != "99.5" {
			t.Fatalf("valores canónicos inesperados: %+v", rep.TermChanges[0])
		}
		foundMoved := false
		for _, cl := range rep.Clauses {
			if cl.Moved {
				foundMoved = true
				if cl.Modified {
					t.Fatalf("cláusula reordenada %q no debe marcarse Modified", cl.ClauseID)
				}
			}
		}
		if !foundMoved {
			t.Fatalf("no se detectó ninguna cláusula con Moved=true: %+v", rep.Clauses)
		}

		// Por defecto sin --exit-code retorna 0 incluso con cambios.
		code, stdout, _ = execCLI([]string{"diff", pBase, pOrd}, "")
		if code != 0 {
			t.Fatalf("diff sin --exit-code esperaba exit 0, got %d", code)
		}
		if !strings.Contains(stdout, "Movida") || !strings.Contains(stdout, "[↔]") {
			t.Fatalf("salida humana esperaba 'Movida' y '[↔]':\n%s", stdout)
		}
	})
}

func TestRF4_CheckCommand(t *testing.T) {
	t.Run("RF-4: lexdag check valida gramatica, doc_key unico, referencias colgantes y rules.yaml devolviendo 0 o 1", func(t *testing.T) {
		tmp := t.TempDir()
		goodDir := filepath.Join(tmp, "good")
		sla := `---
doc_key: sla-cloud
title: SLA
doc_type: sla
terms:
  uptime_sla_pct:
    value: "99.9"
    unit: percent
---
## 1. Uno {#uno}

Ver [dos](#dos).

## 2. Dos {#dos}

OK.
`
		csa := `---
doc_key: csa-cloud
title: CSA
doc_type: csa
terms:
  uptime_sla_pct:
    value: "99.9"
    unit: percent
---
## 1. Uno {#uno}

OK.
`
		rules := `version: 1
rules:
  - id: sla-gte-csa
    left:
      doc_key: sla-cloud
      term: uptime_sla_pct
    op: ">="
    right:
      doc_key: csa-cloud
      term: uptime_sla_pct
    message: SLA debe igualar o superar CSA
`
		writeTestFile(t, filepath.Join(goodDir, "sla.md"), sla)
		writeTestFile(t, filepath.Join(goodDir, "csa.md"), csa)
		writeTestFile(t, filepath.Join(goodDir, ".lexdag", "rules.yaml"), rules)

		// Directorio válido con autodetección de <dir>/.lexdag/rules.yaml.
		code, stdout, stderr := execCLI([]string{"--json", "check", goodDir}, "")
		if code != 0 {
			t.Fatalf("check válido falló: code=%d stdout=%s stderr=%s", code, stdout, stderr)
		}
		var okRep checkReportJSON
		if err := json.Unmarshal([]byte(stdout), &okRep); err != nil {
			t.Fatalf("JSON inválido en check: %v", err)
		}
		if !okRep.OK || len(okRep.Findings) != 0 || okRep.Documents != 2 || okRep.RulesFile == "" {
			t.Fatalf("reporte check válido inesperado: %+v", okRep)
		}

		// Caso con múltiples hallazgos: doc_key duplicado, referencia colgante y violación de regla.
		badDir := filepath.Join(tmp, "bad")
		slaBad := strings.Replace(sla, `"99.9"`, `"99.5"`, 1)
		slaBad = strings.Replace(slaBad, "#dos", "#inexistente", 1)
		writeTestFile(t, filepath.Join(badDir, "a-sla.md"), slaBad)
		writeTestFile(t, filepath.Join(badDir, "b-dup.md"), sla) // mismo doc_key sla-cloud
		writeTestFile(t, filepath.Join(badDir, "csa.md"), csa)
		writeTestFile(t, filepath.Join(badDir, ".lexdag", "rules.yaml"), rules)

		code, stdout, _ = execCLI([]string{"--json", "check", badDir}, "")
		if code != 1 {
			t.Fatalf("check inválido esperaba exit 1, got %d stdout=%s", code, stdout)
		}
		var badRep checkReportJSON
		if err := json.Unmarshal([]byte(stdout), &badRep); err != nil {
			t.Fatalf("JSON inválido en check con hallazgos: %v", err)
		}
		codes := make(map[string]bool)
		for _, f := range badRep.Findings {
			codes[f.Code] = true
		}
		for _, need := range []string{"DUPLICATE_DOC_KEY", clause.ErrCodeDanglingClauseReference, dag.RuleFindingCodeViolation} {
			if !codes[need] {
				t.Fatalf("falta código %q en hallazgos: %+v", need, badRep.Findings)
			}
		}

		// Archivo de reglas inválido -> INVALID_RULES_FILE.
		badRules := filepath.Join(tmp, "bad-rules.yaml")
		writeTestFile(t, badRules, "version: 99\nrules: []\n")
		code, stdout, _ = execCLI([]string{"--json", "check", "--rules", badRules, filepath.Join(goodDir, "csa.md")}, "")
		if code != 1 || !strings.Contains(stdout, dag.ErrCodeInvalidRulesFile) {
			t.Fatalf("esperaba INVALID_RULES_FILE y exit 1, got code=%d stdout=%s", code, stdout)
		}
	})
}

func TestRF5_KeygenAndVerify(t *testing.T) {
	t.Run("RF-5: lexdag keygen protege clave privada 0600 sin filtrar secreto y lexdag verify valida hashes, firmas Ed25519 y anti-backdating", func(t *testing.T) {
		tmp := t.TempDir()
		keyDir := filepath.Join(tmp, "keys")
		if err := os.MkdirAll(keyDir, 0o750); err != nil {
			t.Fatal(err)
		}

		// keygen en directorio existente.
		code, stdout, stderr := execCLI([]string{"--json", "keygen", "--out", keyDir}, "")
		if code != 0 {
			t.Fatalf("keygen falló: code=%d stdout=%s stderr=%s", code, stdout, stderr)
		}
		var kg keygenResultJSON
		if err := json.Unmarshal([]byte(stdout), &kg); err != nil {
			t.Fatalf("JSON inválido en keygen: %v", err)
		}

		privBytes, err := os.ReadFile(kg.PrivateKeyPath)
		if err != nil {
			t.Fatalf("no se pudo leer clave privada: %v", err)
		}
		if strings.Contains(stdout, "PRIVATE KEY") || strings.Contains(stderr, "PRIVATE KEY") || strings.Contains(stdout, string(privBytes)) {
			t.Fatalf("keygen filtró material privado a stdout/stderr")
		}
		if runtime.GOOS != "windows" {
			info, statErr := os.Stat(kg.PrivateKeyPath)
			if statErr != nil {
				t.Fatal(statErr)
			}
			if info.Mode().Perm() != 0o600 {
				t.Fatalf("permisos de clave privada = %o, esperado 0600", info.Mode().Perm())
			}
		}

		// Rechaza sobrescritura sin --force.
		code, _, _ = execCLI([]string{"keygen", "--out", keyDir}, "")
		if code != 2 {
			t.Fatalf("keygen sin --force sobre clave existente esperaba 2, got %d", code)
		}

		// Permite sobrescritura con --force usando prefijo.
		prefix := filepath.Join(tmp, "autor")
		code, stdout, _ = execCLI([]string{"--json", "keygen", "--out", prefix}, "")
		if code != 0 {
			t.Fatalf("keygen con prefijo falló: code=%d stdout=%s", code, stdout)
		}
		var kg2 keygenResultJSON
		if err := json.Unmarshal([]byte(stdout), &kg2); err != nil {
			t.Fatal(err)
		}
		if !strings.HasSuffix(kg2.PrivateKeyPath, "autor.pem") || !strings.HasSuffix(kg2.PublicKeyPath, "autor.pub.pem") {
			t.Fatalf("rutas inesperadas con prefijo: %+v", kg2)
		}
		code, _, _ = execCLI([]string{"keygen", "--out", prefix, "--force"}, "")
		if code != 0 {
			t.Fatalf("keygen --force falló: code=%d", code)
		}

		// Verificar hash de árbol/documento.
		treeDir := filepath.Join(tmp, "tree")
		docContent := "---\ndoc_key: nda-demo\ntitle: NDA\ndoc_type: nda\n---\n## 1. Secreto {#secreto}\n\nNo divulgar.\n"
		docPath := filepath.Join(treeDir, "nda.md")
		writeTestFile(t, docPath, docContent)

		code, stdout, stderr = execCLI([]string{"--json", "verify", docPath}, "")
		if code != 0 {
			t.Fatalf("verify doc falló: code=%d stdout=%s stderr=%s", code, stdout, stderr)
		}
		var vDoc verifyTreeResultJSON
		if err := json.Unmarshal([]byte(stdout), &vDoc); err != nil {
			t.Fatal(err)
		}
		code, _, _ = execCLI([]string{"verify", docPath, "--expected-hash", vDoc.DocTreeHash}, "")
		if code != 0 {
			t.Fatalf("verify --expected-hash válido falló: code=%d", code)
		}
		code, stdout, _ = execCLI([]string{"--json", "verify", docPath, "--expected-hash", "0000"}, "")
		if code != 1 || !strings.Contains(stdout, "HASH_MISMATCH") {
			t.Fatalf("verify --expected-hash inválido esperaba exit 1 HASH_MISMATCH, got code=%d stdout=%s", code, stdout)
		}

		// Confirmar que la clave privada PKCS#8 PEM parsea como Ed25519 válida.
		privPEM, err := os.ReadFile(kg.PrivateKeyPath)
		if err != nil {
			t.Fatal(err)
		}
		block, _ := pem.Decode(privPEM)
		if block == nil {
			t.Fatal("PEM privado inválido")
		}
		parsedPriv, err := x509.ParsePKCS8PrivateKey(block.Bytes)
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := parsedPriv.(ed25519.PrivateKey); !ok {
			t.Fatalf("la clave privada no es ed25519.PrivateKey, got %T", parsedPriv)
		}
	})
}

func TestRF5_VerifySignedCommitAndAntiBackdating(t *testing.T) {
	t.Run("RF-5: lexdag verify valida firma Ed25519 en JSON PascalCase y snake_case, --tree y politica anti-backdating", func(t *testing.T) {
		tmp := t.TempDir()
		prefix := filepath.Join(tmp, "signer")
		code, stdout, stderr := execCLI([]string{"--json", "keygen", "--out", prefix}, "")
		if code != 0 {
			t.Fatalf("keygen falló: code=%d stderr=%s", code, stderr)
		}
		var kg keygenResultJSON
		if err := json.Unmarshal([]byte(stdout), &kg); err != nil {
			t.Fatal(err)
		}

		treeDir := filepath.Join(tmp, "repo")
		docPath := filepath.Join(treeDir, "nda.md")
		writeTestFile(t, docPath, "---\ndoc_key: nda-demo\ntitle: NDA\ndoc_type: nda\n---\n## 1. Secreto {#secreto}\n\nNo divulgar.\n")

		// Obtener repo_tree_hash real.
		code, stdout, _ = execCLI([]string{"--json", "verify", treeDir}, "")
		if code != 0 {
			t.Fatalf("verify tree falló: code=%d stdout=%s", code, stdout)
		}
		var vt verifyTreeResultJSON
		if err := json.Unmarshal([]byte(stdout), &vt); err != nil {
			t.Fatal(err)
		}

		// Cargar clave privada desde PKCS#8 PEM.
		privRaw, err := os.ReadFile(kg.PrivateKeyPath)
		if err != nil {
			t.Fatal(err)
		}
		block, _ := pem.Decode(privRaw)
		keyAny, err := x509.ParsePKCS8PrivateKey(block.Bytes)
		if err != nil {
			t.Fatal(err)
		}
		edPriv, ok := keyAny.(ed25519.PrivateKey)
		if !ok {
			t.Fatalf("clave privada inesperada: %T", keyAny)
		}
		sc, err := dag.SignCommit(dag.CommitPayload{
			Version:             dag.HashVersionV1,
			RepoTreeHash:        vt.RepoTreeHash,
			AuthorID:            "11111111-1111-4111-8111-111111111111",
			TimestampRFC3339UTC: "2026-12-20T12:00:00Z",
			Message:             "Versión inicial del NDA",
		}, edPriv)
		if err != nil {
			t.Fatal(err)
		}

		// Formato Go estándar (PascalCase).
		pascalPath := filepath.Join(tmp, "commit-pascal.json")
		pascalBytes, err := json.Marshal(sc)
		if err != nil {
			t.Fatal(err)
		}
		writeTestFile(t, pascalPath, string(pascalBytes))

		code, stdout, stderr = execCLI([]string{"--json", "verify", "--commit", pascalPath, "--public-key", kg.PublicKeyPath, "--tree", treeDir}, "")
		if code != 0 {
			t.Fatalf("verify --commit PascalCase falló: code=%d stdout=%s stderr=%s", code, stdout, stderr)
		}

		// Formato snake_case.
		snakePath := filepath.Join(tmp, "commit-snake.json")
		snakeBytes, err := json.Marshal(map[string]any{
			"payload": map[string]any{
				"version":               sc.Payload.Version,
				"repo_tree_hash":        sc.Payload.RepoTreeHash,
				"parent_hashes":         sc.Payload.ParentHashes,
				"author_id":             sc.Payload.AuthorID,
				"timestamp_rfc3339_utc": sc.Payload.TimestampRFC3339UTC,
				"message":               sc.Payload.Message,
				"gate_attestation_hash": sc.Payload.GateAttestationHash,
			},
			"commit_hash":   sc.CommitHash,
			"key_id":        sc.KeyID,
			"signature_hex": sc.SignatureHex,
		})
		if err != nil {
			t.Fatal(err)
		}
		writeTestFile(t, snakePath, string(snakeBytes))

		code, stdout, stderr = execCLI([]string{"verify", "--commit", snakePath, "--public-key", kg.PublicKeyPath, "--tree", treeDir}, "")
		if code != 0 || !strings.Contains(stdout, "Firma Ed25519 válida") {
			t.Fatalf("verify --commit snake_case falló: code=%d stdout=%s stderr=%s", code, stdout, stderr)
		}

		// Alterar árbol en disco -> HASH_MISMATCH.
		writeTestFile(t, docPath, "---\ndoc_key: nda-demo\ntitle: NDA\ndoc_type: nda\n---\n## 1. Secreto {#secreto}\n\nAlterado.\n")
		code, stdout, _ = execCLI([]string{"--json", "verify", "--commit", snakePath, "--public-key", kg.PublicKeyPath, "--tree", treeDir}, "")
		if code != 1 || !strings.Contains(stdout, "HASH_MISMATCH") {
			t.Fatalf("verify --tree alterado esperaba exit 1 HASH_MISMATCH, got code=%d stdout=%s", code, stdout)
		}

		// Política anti-backdating: live rechaza clave revocada, historical acepta si received < revoked y rechaza si received >= revoked.
		revokedAt := time.Date(2026, 12, 20, 15, 0, 0, 0, time.UTC).Format(time.RFC3339)
		before := time.Date(2026, 12, 20, 14, 0, 0, 0, time.UTC).Format(time.RFC3339)
		after := time.Date(2026, 12, 20, 16, 0, 0, 0, time.UTC).Format(time.RFC3339)

		code, stdout, _ = execCLI([]string{"--json", "verify", "--commit", snakePath, "--public-key", kg.PublicKeyPath, "--mode", "live", "--revoked-at", revokedAt}, "")
		if code != 1 || !strings.Contains(stdout, dag.ErrCodeInvalidSignature) {
			t.Fatalf("modo live con clave revocada esperaba exit 1 INVALID_SIGNATURE, got code=%d stdout=%s", code, stdout)
		}
		code, _, _ = execCLI([]string{"verify", "--commit", snakePath, "--public-key", kg.PublicKeyPath, "--mode", "historical", "--revoked-at", revokedAt, "--server-received-at", before}, "")
		if code != 0 {
			t.Fatalf("modo historical (received < revoked) esperaba exit 0, got %d", code)
		}
		code, stdout, _ = execCLI([]string{"--json", "verify", "--commit", snakePath, "--public-key", kg.PublicKeyPath, "--mode", "historical", "--revoked-at", revokedAt, "--server-received-at", after}, "")
		if code != 1 || !strings.Contains(stdout, dag.ErrCodeInvalidSignature) {
			t.Fatalf("modo historical (received >= revoked) esperaba exit 1 INVALID_SIGNATURE, got code=%d stdout=%s", code, stdout)
		}
	})
}

func TestRF6_MergeDriver(t *testing.T) {
	t.Run("RF-6: lexdag merge-driver fusiona limpiamente sobre %A con exit 0, escribe marcadores en conflicto con exit 1 y falla cerrado ante errores", func(t *testing.T) {
		tmp := t.TempDir()
		base := `---
doc_key: sla-cloud
title: SLA Demo
doc_type: sla
---
## 1. Uno {#uno}

Texto uno.

## 2. Dos {#dos}

Tope de 12 meses.
`
		ours := `---
doc_key: sla-cloud
title: SLA Demo
doc_type: sla
---
## 1. Dos {#dos}

Tope de 12 meses.

## 2. Uno {#uno}

Texto uno.
`
		theirs := `---
doc_key: sla-cloud
title: SLA Demo
doc_type: sla
---
## 1. Uno {#uno}

Texto uno.

## 2. Dos {#dos}

Tope de 6 meses.
`
		pO := filepath.Join(tmp, "base.md")
		pA := filepath.Join(tmp, "ours.md")
		pB := filepath.Join(tmp, "theirs.md")

		// Fusión limpia.
		writeTestFile(t, pO, base)
		writeTestFile(t, pA, ours)
		writeTestFile(t, pB, theirs)

		code, _, stderr := execCLI([]string{"merge-driver", pO, pA, pB, "7", "contratos/sla-cloud.md"}, "")
		if code != 0 {
			t.Fatalf("merge-driver limpio falló: code=%d stderr=%s", code, stderr)
		}
		merged := readTestFile(t, pA)
		if !strings.Contains(merged, "Tope de 6 meses.") || strings.Index(merged, "{#dos}") > strings.Index(merged, "{#uno}") {
			t.Fatalf("resultado de fusión limpia inesperado:\n%s", merged)
		}

		// Conflicto con marker-size personalizado (9).
		oursConflict := strings.Replace(base, "12 meses", "24 meses", 1)
		writeTestFile(t, pO, base)
		writeTestFile(t, pA, oursConflict)
		writeTestFile(t, pB, theirs)

		code, _, stderr = execCLI([]string{"merge-driver", pO, pA, pB, "9", "contratos/sla-cloud.md"}, "")
		if code != 1 {
			t.Fatalf("merge-driver conflicto esperaba exit 1, got %d", code)
		}
		if !strings.Contains(stderr, dag.ErrCodeMergeConflict) {
			t.Fatalf("stderr esperaba %s: %s", dag.ErrCodeMergeConflict, stderr)
		}
		conflicted := readTestFile(t, pA)
		for _, want := range []string{
			strings.Repeat("<", 9) + " ours",
			strings.Repeat("|", 9) + " base",
			strings.Repeat("=", 9),
			strings.Repeat(">", 9) + " theirs",
			"24 meses",
			"12 meses",
			"6 meses",
		} {
			if !strings.Contains(conflicted, want) {
				t.Fatalf("falta marcador/texto %q en conflicto:\n%s", want, conflicted)
			}
		}

		// Fail-closed ante parseo inválido: preserva %A intacto.
		writeTestFile(t, pA, ours)
		writeTestFile(t, pB, "archivo sin frontmatter")
		code, _, stderr = execCLI([]string{"merge-driver", pO, pA, pB}, "")
		if code != 1 || !strings.Contains(stderr, clause.ErrCodeInvalidFrontmatter) {
			t.Fatalf("fail-closed esperaba exit 1 e INVALID_FRONTMATTER, got code=%d stderr=%s", code, stderr)
		}
		if got := readTestFile(t, pA); got != ours {
			t.Fatalf("fail-closed corrompió %%A:\ngot:\n%s\nwant:\n%s", got, ours)
		}
	})
}
