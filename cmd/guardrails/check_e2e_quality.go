package main

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

var (
	reWaitForTimeout = regexp.MustCompile(`\bwaitForTimeout\s*\(`)
	reForceTrue      = regexp.MustCompile(`\bforce\s*:\s*true\b`)
	reOnlyOrSkip     = regexp.MustCompile(`\btest(?:\.describe)?\.(?:only|skip|fixme)\s*\(`)
	reNetworkIdle    = regexp.MustCompile(`['"]networkidle['"]`)
	reFragileSelect  = regexp.MustCompile(`xpath=|locator\(\s*['"]//|:nth-child\(|:nth-of-type\(|\bpage\.evaluate\s*\(`)
	reExpectCall     = regexp.MustCompile(`\bexpect\s*\(`)
)

// CheckE2EQuality verifica la calidad y determinismo de la suite Playwright en web/e2e/.
func CheckE2EQuality(root string) ([]SpecViolation, error) {
	e2eDir := filepath.Join(root, "web", "e2e")
	info, err := os.Stat(e2eDir)
	if err != nil {
		if os.IsNotExist(err) {
			return []SpecViolation{{
				File:   filepath.ToSlash(filepath.Join("web", "e2e")),
				Rule:   "e2e-sin-pruebas",
				Detail: "no existe el directorio web/e2e/ ni archivos *.spec.ts",
			}}, nil
		}
		return nil, fmt.Errorf("stat %s: %w", e2eDir, err)
	}
	if !info.IsDir() {
		return []SpecViolation{{
			File:   filepath.ToSlash(filepath.Join("web", "e2e")),
			Rule:   "e2e-sin-pruebas",
			Detail: "web/e2e no es un directorio",
		}}, nil
	}

	var tsFiles []string
	var specCount int
	err = filepath.WalkDir(e2eDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(d.Name()))
		if ext == ".ts" || ext == ".tsx" {
			tsFiles = append(tsFiles, path)
			if strings.HasSuffix(strings.ToLower(d.Name()), ".spec.ts") {
				specCount++
			}
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("recorrer %s: %w", e2eDir, err)
	}
	sort.Strings(tsFiles)

	var violations []SpecViolation
	if specCount == 0 {
		violations = append(violations, SpecViolation{
			File:   filepath.ToSlash(filepath.Join("web", "e2e")),
			Rule:   "e2e-sin-pruebas",
			Detail: "no se encontraron archivos *.spec.ts en web/e2e/",
		})
	}

	for _, fullPath := range tsFiles {
		rawBytes, readErr := os.ReadFile(fullPath) // #nosec G304 -- ruta descubierta bajo web/e2e/ en el root del repositorio
		if readErr != nil {
			return nil, fmt.Errorf("leer %s: %w", fullPath, readErr)
		}
		rel, relErr := filepath.Rel(root, fullPath)
		if relErr != nil {
			rel = fullPath
		}
		rel = filepath.ToSlash(rel)

		cleaned := stripTSComments(string(rawBytes))

		if reWaitForTimeout.MatchString(cleaned) {
			violations = append(violations, SpecViolation{
				File:   rel,
				Rule:   "e2e-wait-for-timeout-prohibido",
				Detail: "se prohíbe waitForTimeout(); usa esperas web-first con expect()",
			})
		}
		if reForceTrue.MatchString(cleaned) {
			violations = append(violations, SpecViolation{
				File:   rel,
				Rule:   "e2e-force-true-prohibido",
				Detail: "se prohíbe force: true en acciones Playwright",
			})
		}
		if reOnlyOrSkip.MatchString(cleaned) {
			violations = append(violations, SpecViolation{
				File:   rel,
				Rule:   "e2e-only-o-skip-prohibido",
				Detail: "se prohíbe test.only, test.describe.only, test.skip o test.fixme en web/e2e/",
			})
		}
		if reNetworkIdle.MatchString(cleaned) {
			violations = append(violations, SpecViolation{
				File:   rel,
				Rule:   "e2e-networkidle-prohibido",
				Detail: "se prohíbe 'networkidle' / \"networkidle\"; espera condiciones observables del DOM",
			})
		}
		if reFragileSelect.MatchString(cleaned) {
			violations = append(violations, SpecViolation{
				File:   rel,
				Rule:   "e2e-selector-fragil-prohibido",
				Detail: "se prohíbe xpath=, locator('//'), :nth-child(), :nth-of-type() y page.evaluate()",
			})
		}
		if strings.HasSuffix(strings.ToLower(fullPath), ".spec.ts") && !reExpectCall.MatchString(cleaned) {
			violations = append(violations, SpecViolation{
				File:   rel,
				Rule:   "e2e-sin-asercion",
				Detail: "todo archivo *.spec.ts debe contener al menos una invocación a expect()",
			})
		}
	}

	return violations, nil
}

// stripTSComments elimina comentarios // y /* ... */ respetando literales de cadena
// ('...', "...", `...`) para evitar falsos positivos en comentarios y preservar URLs/código.
func stripTSComments(src string) string {
	var b strings.Builder
	b.Grow(len(src))

	n := len(src)
	i := 0
	for i < n {
		c := src[i]
		// Cadenas simples, dobles y template literals.
		if c == '\'' || c == '"' || c == '`' {
			quote := c
			b.WriteByte(c)
			i++
			for i < n {
				ch := src[i]
				b.WriteByte(ch)
				i++
				if ch == '\\' && i < n {
					b.WriteByte(src[i])
					i++
					continue
				}
				if ch == quote {
					break
				}
			}
			continue
		}

		// Comentario de línea //.
		if c == '/' && i+1 < n && src[i+1] == '/' {
			i += 2
			for i < n && src[i] != '\n' {
				i++
			}
			continue
		}

		// Comentario de bloque /* ... */.
		if c == '/' && i+1 < n && src[i+1] == '*' {
			i += 2
			for i+1 < n && (src[i] != '*' || src[i+1] != '/') {
				if src[i] == '\n' {
					b.WriteByte('\n')
				}
				i++
			}
			if i+1 < n {
				i += 2
			}
			continue
		}

		b.WriteByte(c)
		i++
	}

	return b.String()
}
