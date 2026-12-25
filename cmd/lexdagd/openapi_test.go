package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRF1_OpenAPIExport(t *testing.T) {
	t.Run("RF-1: lexdagd openapi genera OpenAPI 3.1 determinístico offline con todos los tags", func(t *testing.T) {
		var buf1, buf2 bytes.Buffer
		if err := RunOpenAPICommand(nil, &buf1); err != nil {
			t.Fatalf("primera ejecución de openapi falló: %v", err)
		}
		if err := RunOpenAPICommand(nil, &buf2); err != nil {
			t.Fatalf("segunda ejecución de openapi falló: %v", err)
		}
		if !bytes.Equal(buf1.Bytes(), buf2.Bytes()) {
			t.Fatalf("la exportación OpenAPI no es determinística byte-a-byte")
		}

		var doc struct {
			OpenAPI string                            `json:"openapi"`
			Paths   map[string]map[string]interface{} `json:"paths"`
		}
		if err := json.Unmarshal(buf1.Bytes(), &doc); err != nil {
			t.Fatalf("JSON OpenAPI inválido: %v", err)
		}
		if !strings.HasPrefix(doc.OpenAPI, "3.1") {
			t.Fatalf("esperaba OpenAPI 3.1.x, obtuve %q", doc.OpenAPI)
		}

		requiredTags := map[string]bool{
			"Auth":                 false,
			"Repositorios":         false,
			"Ramas":                false,
			"Confirmaciones":       false,
			"Evidencias":           false,
			"Propuestas de Cambio": false,
			"Parser":               false,
		}
		for _, methods := range doc.Paths {
			for _, rawOp := range methods {
				op, ok := rawOp.(map[string]interface{})
				if !ok {
					continue
				}
				tags, ok := op["tags"].([]interface{})
				if !ok {
					continue
				}
				for _, tagVal := range tags {
					if tag, ok := tagVal.(string); ok {
						if _, tracked := requiredTags[tag]; tracked {
							requiredTags[tag] = true
						}
					}
				}
			}
		}
		for tag, found := range requiredTags {
			if !found {
				t.Errorf("falta tag OpenAPI requerido: %q", tag)
			}
		}

		// Verifica escritura atómica con --out en un subdirectorio inexistente.
		outFile := filepath.Join(t.TempDir(), "nested", "openapi.json")
		var ignored bytes.Buffer
		if err := RunOpenAPICommand([]string{"--out", outFile}, &ignored); err != nil {
			t.Fatalf("openapi --out falló: %v", err)
		}
		written, err := os.ReadFile(outFile) // #nosec G304 -- ruta temporal controlada por el test
		if err != nil {
			t.Fatalf("leer openapi.json generado: %v", err)
		}
		if !bytes.Equal(written, buf1.Bytes()) {
			t.Fatalf("archivo escrito con --out difiere de stdout")
		}
	})
}
