package seed

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRF6_ValidateDemoV02Dataset(t *testing.T) {
	datasetDir := filepath.Join("..", "..", "datasets", "demo-v02")

	t.Run("RF-6: todos los documentos CC BY 4.0 de demo-v02 son validos, idempotentes y cumplen rules.yaml", func(t *testing.T) {
		docs, rs, _, err := ValidateDataset(datasetDir)
		if err != nil {
			t.Fatalf("ValidateDataset falló: %v", err)
		}
		if len(docs) != 4 {
			t.Fatalf("esperaba 4 documentos base, obtuve %d", len(docs))
		}
		if len(rs.Rules) == 0 {
			t.Fatal("esperaba al menos una regla interdocumento en .lexdag/rules.yaml")
		}

		readme, err := os.ReadFile(filepath.Join(datasetDir, "README.md"))
		if err != nil {
			t.Fatalf("leer README.md: %v", err)
		}
		readmeStr := string(readme)
		for _, want := range []string{"CC BY 4.0", "Common Paper", "Bonterms", "NOTICE", "no constituyen asesoría legal"} {
			if !strings.Contains(strings.ToLower(readmeStr), strings.ToLower(want)) {
				t.Fatalf("README.md de demo-v02 debe mencionar %q", want)
			}
		}

		att, err := os.ReadFile(filepath.Join(datasetDir, demoAttachmentRelPath))
		if err != nil {
			t.Fatalf("leer adjunto demo: %v", err)
		}
		if len(att) == 0 {
			t.Fatal("el adjunto sintético de evidencia está vacío")
		}
	})
}
