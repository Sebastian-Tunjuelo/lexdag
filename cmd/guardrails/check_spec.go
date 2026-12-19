package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// SpecViolation representa una regla SDD incumplida en un archivo de especificación.
type SpecViolation struct {
	File   string
	Rule   string
	Detail string
}

func (v SpecViolation) String() string {
	return fmt.Sprintf("%s: %s: %s", v.File, v.Rule, v.Detail)
}

var (
	fenceRe       = regexp.MustCompile(`^\s*(` + "`{3,}" + `|~{3,})`)
	sectionRe     = regexp.MustCompile(`^##\s+(\d+)\.\s+(.+)$`)
	rfHeaderRe    = regexp.MustCompile(`^\*\*RF-(\d+)\s+[—–-]\s+`)
	rfMentionRe   = regexp.MustCompile(`\bRF-(\d+)\b`)
	rfRangeRe     = regexp.MustCompile(`(?i)\bRF-\d+\s*(?:\.\.|–|—|-|\ba\b|\bal\b|\bhasta\b|\bto\b)\s*RF-\d+\b`)
	tableSepCell  = regexp.MustCompile(`^:?-+:?$`)
	requiredMeta  = []string{"Estado", "Etapa", "Tareas", "Referencias", "Aprobada por / fecha"}
	nonBlockingRe = regexp.MustCompile(`^(?i)(|no|-|—|--|ninguna|n/a)$`)
)

// CheckSpecsDir valida todos los archivos SPEC-*.md en dir.
func CheckSpecsDir(dir string) ([]SpecViolation, int, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, 0, err
	}

	var files []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if strings.HasPrefix(name, "SPEC-") && strings.HasSuffix(name, ".md") {
			files = append(files, filepath.Join(dir, name))
		}
	}
	sort.Strings(files)

	if len(files) == 0 {
		return []SpecViolation{{
			File:   dir,
			Rule:   "sin-specs",
			Detail: "no se encontraron archivos SPEC-*.md",
		}}, 0, nil
	}

	var all []SpecViolation
	for _, path := range files {
		raw, readErr := os.ReadFile(path) // #nosec G304 -- ruta controlada dentro de dir
		if readErr != nil {
			return nil, 0, readErr
		}
		rel := filepath.ToSlash(path)
		all = append(all, ValidateSpec(rel, string(raw))...)
	}
	return all, len(files), nil
}

// ValidateSpec audita el contenido Markdown de una especificación según las 5 reglas de SPEC-01 RF-4.
func ValidateSpec(file, content string) []SpecViolation {
	normalized := strings.ReplaceAll(content, "\r\n", "\n")
	lines := strings.Split(normalized, "\n")

	// Filtrar bloques de código cercados preservando texto fuera de cercas.
	var activeLines []string
	inFence := false
	var fenceChar byte
	fenceLen := 0

	for _, line := range lines {
		if m := fenceRe.FindStringSubmatch(line); m != nil {
			marker := m[1]
			ch := marker[0]
			if !inFence {
				inFence = true
				fenceChar = ch
				fenceLen = len(marker)
				continue
			}
			if ch == fenceChar && len(marker) >= fenceLen && strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(line), string(ch))) == "" {
				inFence = false
				fenceChar = 0
				fenceLen = 0
				continue
			}
		}
		if inFence {
			continue
		}
		activeLines = append(activeLines, line)
	}

	// Separar preámbulo de cabecera y secciones ## N.
	var headerLines []string
	sections := make(map[int][]string)
	currentSec := 0

	for _, line := range activeLines {
		if m := sectionRe.FindStringSubmatch(line); m != nil {
			num, err := strconv.Atoi(m[1])
			if err == nil {
				currentSec = num
				if _, exists := sections[num]; !exists {
					sections[num] = []string{}
				}
				continue
			}
		}
		if currentSec == 0 {
			headerLines = append(headerLines, line)
		} else {
			sections[currentSec] = append(sections[currentSec], line)
		}
	}

	var violations []SpecViolation

	// Regla 1: tabla de cabecera con campos obligatorios.
	meta := parseMetaTable(headerLines)
	for _, field := range requiredMeta {
		if _, ok := meta[field]; !ok {
			violations = append(violations, SpecViolation{
				File:   file,
				Rule:   "cabecera-incompleta",
				Detail: fmt.Sprintf("falta el campo obligatorio %q en la tabla de cabecera", field),
			})
		}
	}

	// Regla 2: existencia de las 12 secciones numeradas ## 1. a ## 12.
	for i := 1; i <= 12; i++ {
		if _, ok := sections[i]; !ok {
			violations = append(violations, SpecViolation{
				File:   file,
				Rule:   "seccion-faltante",
				Detail: fmt.Sprintf("falta la sección obligatoria '## %d.'", i),
			})
		}
	}

	// Regla 3: cada **RF-n —** en §3 debe tener Dado / Cuando / Entonces.
	rfs, rfBlocks := parseRFBlocks(sections[3])
	if len(rfs) == 0 {
		violations = append(violations, SpecViolation{
			File:   file,
			Rule:   "sin-requisitos",
			Detail: "no se encontraron requisitos '**RF-n — ...**' en la sección '## 3.'",
		})
	}
	for _, rfID := range rfs {
		block := rfBlocks[rfID]
		var missing []string
		if !strings.Contains(block, "**Dado**") {
			missing = append(missing, "**Dado**")
		}
		if !strings.Contains(block, "**Cuando**") {
			missing = append(missing, "**Cuando**")
		}
		if !strings.Contains(block, "**Entonces**") {
			missing = append(missing, "**Entonces**")
		}
		if len(missing) > 0 {
			violations = append(violations, SpecViolation{
				File:   file,
				Rule:   "criterio-incompleto",
				Detail: fmt.Sprintf("%s omite %s", rfID, strings.Join(missing, ", ")),
			})
		}
	}

	// Regla 4: §9 Pruebas debe citar cada RF-n individualmente y rechazar rangos.
	sec9Text := strings.Join(sections[9], "\n")
	if rng := rfRangeRe.FindString(sec9Text); rng != "" {
		violations = append(violations, SpecViolation{
			File:   file,
			Rule:   "rango-rf-prohibido",
			Detail: fmt.Sprintf("la sección '## 9.' contiene un rango prohibido %q; cite cada RF-n individualmente", rng),
		})
	}
	cited := make(map[string]bool)
	for _, m := range rfMentionRe.FindAllStringSubmatch(sec9Text, -1) {
		cited["RF-"+m[1]] = true
	}
	for _, rfID := range rfs {
		if !cited[rfID] {
			violations = append(violations, SpecViolation{
				File:   file,
				Rule:   "rf-sin-prueba",
				Detail: fmt.Sprintf("%s no está citado individualmente en la sección '## 9.'", rfID),
			})
		}
	}

	// Regla 5: si Estado == Aprobada, §11 no puede tener filas bloqueantes.
	estado := strings.TrimSpace(strings.Trim(meta["Estado"], "*` "))
	if strings.EqualFold(estado, "Aprobada") {
		for _, detail := range findBlockingQuestions(sections[11]) {
			violations = append(violations, SpecViolation{
				File:   file,
				Rule:   "pregunta-bloqueante-en-aprobada",
				Detail: detail,
			})
		}
	}

	return violations
}

func parseMetaTable(lines []string) map[string]string {
	meta := make(map[string]string)
	for _, line := range lines {
		cells := splitTableRow(line)
		if len(cells) < 2 || isSeparatorRow(cells) {
			continue
		}
		key := strings.TrimSpace(strings.Trim(cells[0], "*` "))
		val := strings.TrimSpace(cells[1])
		if key != "" && !strings.EqualFold(key, "Campo") {
			meta[key] = val
		}
	}
	return meta
}

func parseRFBlocks(sec3Lines []string) ([]string, map[string]string) {
	var order []string
	blocks := make(map[string]string)
	currentRF := ""
	var buf []string

	flush := func() {
		if currentRF != "" {
			blocks[currentRF] = strings.Join(buf, "\n")
		}
	}

	for _, line := range sec3Lines {
		if m := rfHeaderRe.FindStringSubmatch(strings.TrimSpace(line)); m != nil {
			flush()
			currentRF = "RF-" + m[1]
			if _, seen := blocks[currentRF]; !seen {
				order = append(order, currentRF)
			}
			buf = []string{line}
			continue
		}
		if currentRF != "" {
			buf = append(buf, line)
		}
	}
	flush()
	return order, blocks
}

func findBlockingQuestions(sec11Lines []string) []string {
	var blocking []string
	bloqueaIdx := -1
	inTable := false

	for _, line := range sec11Lines {
		cells := splitTableRow(line)
		if len(cells) == 0 {
			inTable = false
			bloqueaIdx = -1
			continue
		}
		if isSeparatorRow(cells) {
			continue
		}
		if !inTable {
			inTable = true
			for i, c := range cells {
				if strings.EqualFold(strings.TrimSpace(strings.Trim(c, "*` ")), "Bloquea") {
					bloqueaIdx = i
					break
				}
			}
			if bloqueaIdx < 0 {
				bloqueaIdx = len(cells) - 1
			}
			continue
		}

		// Fila de datos de tabla en §11.
		idx := bloqueaIdx
		if idx >= len(cells) {
			idx = len(cells) - 1
		}
		val := strings.TrimSpace(strings.Trim(cells[idx], "*` "))
		if !nonBlockingRe.MatchString(val) {
			id := strings.TrimSpace(cells[0])
			blocking = append(blocking, fmt.Sprintf("pregunta abierta bloqueante (%s) en '## 11.' con Bloquea=%q", id, val))
		}
	}
	return blocking
}

func splitTableRow(line string) []string {
	trimmed := strings.TrimSpace(line)
	if !strings.HasPrefix(trimmed, "|") || !strings.HasSuffix(trimmed, "|") {
		return nil
	}
	inner := strings.TrimSuffix(strings.TrimPrefix(trimmed, "|"), "|")
	rawCells := strings.Split(inner, "|")
	cells := make([]string, len(rawCells))
	for i, c := range rawCells {
		cells[i] = strings.TrimSpace(c)
	}
	return cells
}

func isSeparatorRow(cells []string) bool {
	if len(cells) == 0 {
		return false
	}
	for _, c := range cells {
		if !tableSepCell.MatchString(strings.ReplaceAll(c, " ", "")) {
			return false
		}
	}
	return true
}
