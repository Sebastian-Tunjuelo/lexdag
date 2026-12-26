package cli

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/apiclient"
)

func TestRF7_CLISearchCommand(t *testing.T) {
	t.Run("RF-7: CLI lexdag search (--json y humano, sin resultados y códigos de salida 0/1/2)", func(t *testing.T) {
		var (
			gotAuth   string
			gotCookie string
			gotReq    apiclient.SearchRequest
			emptyMode bool
			force503  bool
		)
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, "/search") {
				http.NotFound(w, r)
				return
			}
			gotAuth = r.Header.Get("Authorization")
			gotCookie = r.Header.Get("Cookie")
			_ = json.NewDecoder(r.Body).Decode(&gotReq)

			if force503 {
				w.Header().Set("Content-Type", "application/problem+json")
				w.WriteHeader(http.StatusServiceUnavailable)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"status": 503,
					"code":   "SERVICE_UNAVAILABLE",
					"detail": "proveedor IA no disponible",
				})
				return
			}

			ftsRank := 1
			vecRank := 2
			results := []apiclient.SearchHit{
				{
					DocKey:     "csa-cloud",
					ClauseID:   "notificacion",
					ClauseHash: strings.Repeat("a", 64),
					Heading:    "Notificación de incidente",
					Snippet:    "El proveedor notificará cualquier incidente en un plazo de 15 días hábiles.",
					Score:      0.0325,
					FTSRank:    &ftsRank,
					VectorRank: &vecRank,
				},
			}
			if emptyMode {
				results = []apiclient.SearchHit{}
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(apiclient.SearchResponse{
				RepoID:     "00000000-0000-0000-0000-000000000002",
				Branch:     gotReq.Branch,
				CommitHash: strings.Repeat("b", 64),
				Mode:       gotReq.Mode,
				Model:      "fake-hash-768",
				IndexedNew: 1,
				Total:      len(results),
				Results:    results,
			})
		}))
		defer ts.Close()

		secrets := NewMemorySecretStore()
		cfgPath := filepath.Join(t.TempDir(), "config.json")
		env := map[string]string{
			"LEXDAG_TOKEN": "lxd_agt_test_pat_search",
		}
		deps := Deps{
			Secrets: secrets,
			ConfigPath: cfgPath,
			Getenv: func(k string) string { return env[k] },
		}

		common := []string{
			"--server", ts.URL,
			"--org", "00000000-0000-0000-0000-000000000001",
			"--repo", "00000000-0000-0000-0000-000000000002",
			"--config", cfgPath,
		}

		// 1. Modo humano con resultados.
		var stdout, stderr bytes.Buffer
		args := append([]string{"search", "notificacion incidente", "--branch", "main", "--mode", "hybrid", "--limit", "5"}, common...)
		code := ExecuteWithDeps(args, strings.NewReader(""), &stdout, &stderr, "0.2.0-test", deps)
		if code != 0 {
			t.Fatalf("esperaba exit 0, obtuve %d (stderr=%s stdout=%s)", code, stderr.String(), stdout.String())
		}
		if gotAuth != "Bearer lxd_agt_test_pat_search" || gotCookie != "" {
			t.Fatalf("auth inesperada: auth=%q cookie=%q", gotAuth, gotCookie)
		}
		if !strings.Contains(stdout.String(), "csa-cloud#notificacion") || !strings.Contains(stdout.String(), "FTS #1") || !strings.Contains(stdout.String(), "Vec #2") {
			t.Fatalf("salida humana inesperada: %s", stdout.String())
		}

		// 2. Modo humano sin resultados.
		emptyMode = true
		stdout.Reset()
		stderr.Reset()
		args = append([]string{"search", "inexistente", "--mode", "fts"}, common...)
		code = ExecuteWithDeps(args, strings.NewReader(""), &stdout, &stderr, "0.2.0-test", deps)
		if code != 0 {
			t.Fatalf("esperaba exit 0 sin resultados, obtuve %d", code)
		}
		if !strings.Contains(stdout.String(), "Sin resultados para la consulta.") {
			t.Fatalf("mensaje sin resultados inesperado: %s", stdout.String())
		}

		// 3. Modo --json.
		emptyMode = false
		stdout.Reset()
		stderr.Reset()
		args = append([]string{"--json", "search", "notificacion", "--mode", "vector", "--limit", "3"}, common...)
		code = ExecuteWithDeps(args, strings.NewReader(""), &stdout, &stderr, "0.2.0-test", deps)
		if code != 0 {
			t.Fatalf("esperaba exit 0 en --json, obtuve %d (stdout=%s)", code, stdout.String())
		}
		var parsed map[string]any
		if err := json.Unmarshal(stdout.Bytes(), &parsed); err != nil {
			t.Fatalf("JSON inválido: %v (%s)", err, stdout.String())
		}
		if parsed["ok"] != true || parsed["mode"] != "vector" || parsed["total"] != float64(1) {
			t.Fatalf("envelope --json inesperado: %+v", parsed)
		}

		// 4. Error remoto -> exit 1.
		force503 = true
		stdout.Reset()
		stderr.Reset()
		args = append([]string{"search", "notificacion"}, common...)
		code = ExecuteWithDeps(args, strings.NewReader(""), &stdout, &stderr, "0.2.0-test", deps)
		if code != 1 {
			t.Fatalf("esperaba exit 1 ante 503, obtuve %d", code)
		}

		// 5. Argumentos inválidos -> exit 2.
		force503 = false
		for _, bad := range [][]string{
			{"search", "   "},
			{"search", "abc", "--mode", "invalido"},
			{"search", "abc", "--limit", "25"},
		} {
			stdout.Reset()
			stderr.Reset()
			code = ExecuteWithDeps(append(bad, common...), strings.NewReader(""), &stdout, &stderr, "0.2.0-test", deps)
			if code != 2 {
				t.Fatalf("esperaba exit 2 para %v, obtuve %d", bad, code)
			}
		}
	})
}
