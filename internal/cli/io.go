package cli

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/clause"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/dag"
)

// writeFileAtomic escribe data en un archivo temporal dentro del mismo directorio
// y reemplaza destPath solo tras Sync y Close explícito (seguro en Windows y Unix).
func writeFileAtomic(destPath string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(destPath)
	tmpFile, err := os.CreateTemp(dir, ".lexdag-tmp-*")
	if err != nil {
		return fmt.Errorf("no se pudo crear archivo temporal en %q: %w", dir, err)
	}
	tmpPath := tmpFile.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmpFile.Write(data); err != nil {
		_ = tmpFile.Close()
		return fmt.Errorf("no se pudo escribir archivo temporal %q: %w", tmpPath, err)
	}
	if err := tmpFile.Sync(); err != nil {
		_ = tmpFile.Close()
		return fmt.Errorf("no se pudo sincronizar archivo temporal %q: %w", tmpPath, err)
	}
	if perm != 0 {
		if err := tmpFile.Chmod(perm); err != nil {
			_ = tmpFile.Close()
			return fmt.Errorf("no se pudieron aplicar permisos a %q: %w", tmpPath, err)
		}
	}
	if err := tmpFile.Close(); err != nil {
		return fmt.Errorf("no se pudo cerrar archivo temporal %q: %w", tmpPath, err)
	}
	if err := os.Rename(tmpPath, destPath); err != nil {
		return fmt.Errorf("no se pudo reemplazar %q: %w", destPath, err)
	}
	cleanup = false
	return nil
}

func fileModeOrDefault(path string, def os.FileMode) os.FileMode {
	info, err := os.Stat(path)
	if err != nil {
		return def
	}
	return info.Mode().Perm()
}

// discoverMarkdownFiles resuelve rutas de archivos o directorios en una lista
// deduplicada y ordenada lexicográficamente de archivos .md, omitiendo directorios ocultos.
func discoverMarkdownFiles(paths []string) ([]string, error) {
	seen := make(map[string]struct{})
	var out []string

	addFile := func(p string) {
		key := filepath.ToSlash(filepath.Clean(p))
		if _, exists := seen[key]; exists {
			return
		}
		seen[key] = struct{}{}
		out = append(out, filepath.Clean(p))
	}

	for _, rawPath := range paths {
		cleanRoot := filepath.Clean(rawPath)
		info, err := os.Stat(cleanRoot)
		if err != nil {
			return nil, fmt.Errorf("no se pudo acceder a %q: %w", rawPath, err)
		}
		if !info.IsDir() {
			addFile(cleanRoot)
			continue
		}

		walkErr := filepath.WalkDir(cleanRoot, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if path != cleanRoot && d.IsDir() && strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			if d.IsDir() {
				return nil
			}
			name := d.Name()
			if strings.HasPrefix(name, ".") {
				return nil
			}
			if strings.EqualFold(filepath.Ext(name), ".md") {
				addFile(path)
			}
			return nil
		})
		if walkErr != nil {
			return nil, fmt.Errorf("error al recorrer el directorio %q: %w", rawPath, walkErr)
		}
	}

	sort.Slice(out, func(i, j int) bool {
		return filepath.ToSlash(out[i]) < filepath.ToSlash(out[j])
	})
	return out, nil
}

// resolveRulesPath resuelve .lexdag/rules.yaml siguiendo la precedencia de SPEC-05 §4:
// (1) --rules explícito; (2) ./.lexdag/rules.yaml; (3) <dir>/.lexdag/rules.yaml si hay un único directorio.
func resolveRulesPath(explicitRules string, inputPaths []string) (string, error) {
	if explicitRules != "" {
		clean := filepath.Clean(explicitRules)
		info, err := os.Stat(clean)
		if err != nil {
			return "", fmt.Errorf("no se encontró el archivo de reglas %q: %w", explicitRules, err)
		}
		if info.IsDir() {
			return "", fmt.Errorf("la ruta de reglas %q es un directorio, se esperaba un archivo", explicitRules)
		}
		return clean, nil
	}

	cwdCandidate := filepath.Join(".lexdag", "rules.yaml")
	if info, err := os.Stat(cwdCandidate); err == nil && !info.IsDir() {
		return cwdCandidate, nil
	}

	if len(inputPaths) == 1 {
		clean := filepath.Clean(inputPaths[0])
		if info, err := os.Stat(clean); err == nil && info.IsDir() {
			dirCandidate := filepath.Join(clean, ".lexdag", "rules.yaml")
			if rInfo, rErr := os.Stat(dirCandidate); rErr == nil && !rInfo.IsDir() {
				return dirCandidate, nil
			}
		}
	}

	return "", nil
}

func readAndParseDocument(path string) (*clause.Document, []byte, error) {
	raw, err := os.ReadFile(path) // #nosec G304 -- ruta proporcionada explícitamente por el usuario o Git
	if err != nil {
		return nil, nil, newExitError(2, "IO_ERROR", fmt.Sprintf("No se pudo leer %q: %v", path, err), err)
	}
	doc, err := clause.ParseDocument(raw)
	if err != nil {
		code, msg := extractDomainError(err)
		return nil, raw, newExitError(1, code, fmt.Sprintf("%s: %s", filepath.ToSlash(path), msg), err)
	}
	return doc, raw, nil
}

func readAndParseRules(path string) (dag.RuleSet, string, error) {
	raw, err := os.ReadFile(path) // #nosec G304 -- ruta proporcionada explícitamente por el usuario
	if err != nil {
		return dag.RuleSet{}, "", newExitError(2, "IO_ERROR", fmt.Sprintf("No se pudo leer el archivo de reglas %q: %v", path, err), err)
	}
	rs, err := dag.ParseRules(raw)
	if err != nil {
		code, msg := extractDomainError(err)
		if code == "" {
			code = dag.ErrCodeInvalidRulesFile
		}
		return dag.RuleSet{}, "", newExitError(1, code, fmt.Sprintf("%s: %s", filepath.ToSlash(path), msg), err)
	}
	return rs, dag.HashRulesV1(rs), nil
}
