package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/apiclient"
	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestRF5_APIClientAndMCPStdio(t *testing.T) {
	t.Run("RF-5: apiclient Healthz/GetBranchDocument/GetBranchRules y warmup con reintento 503", func(t *testing.T) {
		var healthHits atomic.Int32
		var sawAuthOnHealthz atomic.Bool
		orgID := uuid.NewString()
		repoID := uuid.NewString()
		hashA := strings.Repeat("a", 64)

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/healthz":
				if r.Header.Get("Authorization") != "" {
					sawAuthOnHealthz.Store(true)
				}
				n := healthHits.Add(1)
				if n == 1 {
					w.WriteHeader(http.StatusServiceUnavailable)
					_, _ = w.Write([]byte(`{"code":"SERVICE_UNAVAILABLE","detail":"cold start"}`))
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"status":"ok"}`))
			case "/api/v1/orgs/" + orgID + "/repos/" + repoID + "/branches/main/documents/msa":
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(apiclient.DocumentSnapshot{
					CommitHash:  hashA,
					DocKey:      "msa",
					Title:       "MSA",
					DocType:     "msa",
					RawMarkdown: "---\ndoc_key: msa\n---\n# 1. Plazo {#plazo}\n30 días.\n",
				})
			case "/api/v1/orgs/" + orgID + "/repos/" + repoID + "/branches/main/rules":
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(apiclient.RulesSnapshot{
					CommitHash: hashA,
					RulesYAML:  "version: 1\nrules: []\n",
					RulesHash:  hashA,
				})
			case "/api/v1/orgs/" + orgID + "/repos":
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{
					"items": []apiclient.RepoSummary{{
						ID:             repoID,
						OrganizationID: orgID,
						Slug:           "contratos",
						Name:           "Contratos",
						DefaultBranch:  "main",
						HeadCommitHash: hashA,
					}},
				})
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()

		client, err := apiclient.New(srv.URL, "lxd_agt_testtoken", apiclient.Options{})
		if err != nil {
			t.Fatalf("apiclient.New: %v", err)
		}

		// Warmup reintenta 503 y tiene éxito en el segundo intento sin enviar Authorization.
		var stderr bytes.Buffer
		if err := warmupHealthz(context.Background(), client, 5*time.Second, &stderr); err != nil {
			t.Fatalf("warmupHealthz falló: %v", err)
		}
		if healthHits.Load() != 2 {
			t.Fatalf("esperaba 2 llamadas a /healthz, obtuve %d", healthHits.Load())
		}
		if sawAuthOnHealthz.Load() {
			t.Fatalf("Healthz nunca debe enviar cabecera Authorization")
		}

		doc, err := client.GetBranchDocument(context.Background(), orgID, repoID, "main", "msa")
		if err != nil || doc.DocKey != "msa" {
			t.Fatalf("GetBranchDocument inesperado: err=%v doc=%+v", err, doc)
		}
		rules, err := client.GetBranchRules(context.Background(), orgID, repoID, "main")
		if err != nil || !strings.Contains(rules.RulesYAML, "version: 1") {
			t.Fatalf("GetBranchRules inesperado: err=%v rules=%+v", err, rules)
		}

		// Rechaza subcomandos desconocidos en lexdag mcp con código 2.
		for _, bad := range []string{"approve", "merge", "review"} {
			var out, errBuf bytes.Buffer
			code := ExecuteWithDeps([]string{"mcp", bad}, strings.NewReader(""), &out, &errBuf, "0.3.0-test", Deps{
				Secrets: NewMemorySecretStore(),
				Getenv:  func(string) string { return "" },
			})
			if code != 2 {
				t.Fatalf("lexdag mcp %s debe devolver exit code 2, obtuve %d (stderr=%s)", bad, code, errBuf.String())
			}
		}

		// Warmup no reintenta ante 400.
		var hits400 atomic.Int32
		srv400 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			hits400.Add(1)
			w.WriteHeader(http.StatusBadRequest)
		}))
		defer srv400.Close()
		c400, _ := apiclient.New(srv400.URL, "lxd_agt_test", apiclient.Options{})
		if err := warmupHealthz(context.Background(), c400, 3*time.Second, &stderr); err == nil {
			t.Fatalf("esperaba error en warmup ante 400")
		}
		if hits400.Load() != 1 {
			t.Fatalf("warmup no debe reintentar ante 400; hits=%d", hits400.Load())
		}

		// Aviso en stderr al usar PAT personal (sin filtrar el token) + sesión InMemory.
		var outBuf, errBuf bytes.Buffer
		t1, t2 := mcp.NewInMemoryTransports()
		done := make(chan int, 1)
		secretToken := "lxd_pat_secreto_no_loggear_12345"
		go func() {
			done <- ExecuteWithDeps(
				[]string{"mcp", "serve", "--server", srv.URL, "--org", orgID, "--skip-warmup"},
				strings.NewReader(""), &outBuf, &errBuf, "0.3.0-test",
				Deps{
					Secrets: NewMemorySecretStore(),
					Getenv: func(k string) string {
						if k == "LEXDAG_TOKEN" {
							return secretToken
						}
						return ""
					},
					MCPTransport: t1,
				},
			)
		}()

		mc := mcp.NewClient(&mcp.Implementation{Name: "cli-test", Version: "0.0.1"}, nil)
		cs, err := mc.Connect(context.Background(), t2, nil)
		if err != nil {
			t.Fatalf("client.Connect InMemory: %v", err)
		}
		var toolsCount int
		for _, err := range cs.Tools(context.Background(), nil) {
			if err != nil {
				t.Fatalf("Tools: %v", err)
			}
			toolsCount++
		}
		res, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: "lexdag://repos"})
		if err != nil || !strings.Contains(res.Contents[0].Text, "contratos") {
			t.Fatalf("ReadResource lexdag://repos falló: err=%v res=%+v", err, res)
		}
		_ = cs.Close()
		code := <-done
		if code != 0 {
			t.Fatalf("lexdag mcp serve terminó con código %d: stderr=%s", code, errBuf.String())
		}
		if toolsCount != 6 {
			t.Fatalf("esperaba 6 herramientas, obtuve %d", toolsCount)
		}
		if !strings.Contains(errBuf.String(), "PAT personal") {
			t.Fatalf("esperaba advertencia sobre pat_personal en stderr: %q", errBuf.String())
		}
		if strings.Contains(errBuf.String(), secretToken) || strings.Contains(outBuf.String(), secretToken) {
			t.Fatalf("el token PAT se filtró en stdout/stderr")
		}
		if outBuf.Len() != 0 {
			t.Fatalf("stdout no debe recibir diagnósticos fuera de JSON-RPC: %q", outBuf.String())
		}
	})

	t.Run("RF-5: CommandTransport real contra binario lexdag mcp serve con stdout 100% JSON-RPC", func(t *testing.T) {
		orgID := uuid.NewString()
		repoID := uuid.NewString()
		hashA := strings.Repeat("a", 64)

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/healthz":
				_, _ = w.Write([]byte(`{"status":"ok"}`))
			case "/api/v1/orgs/" + orgID + "/repos":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"items": []apiclient.RepoSummary{{
						ID:             repoID,
						OrganizationID: orgID,
						Slug:           "demo-cli",
						Name:           "Demo CLI",
						DefaultBranch:  "main",
						HeadCommitHash: hashA,
					}},
				})
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()

		binName := "lexdag"
		if runtime.GOOS == "windows" {
			binName += ".exe"
		}
		binPath := filepath.Join(t.TempDir(), binName)
		buildCmd := exec.Command("go", "build", "-o", binPath, "../../cmd/lexdag")
		if out, err := buildCmd.CombinedOutput(); err != nil {
			t.Fatalf("go build cmd/lexdag falló: %v\n%s", err, out)
		}

		cmd := exec.Command(binPath, "mcp", "serve", "--server", srv.URL, "--org", orgID, "--warmup-timeout", "5s")
		cmd.Env = append(cmd.Environ(), "LEXDAG_TOKEN=lxd_agt_command_transport_test")

		mc := mcp.NewClient(&mcp.Implementation{Name: "cmd-test", Version: "0.0.1"}, nil)
		cs, err := mc.Connect(context.Background(), &mcp.CommandTransport{Command: cmd}, nil)
		if err != nil {
			t.Fatalf("CommandTransport Connect falló: %v", err)
		}
		defer func() { _ = cs.Close() }()

		var names []string
		for tool, err := range cs.Tools(context.Background(), nil) {
			if err != nil {
				t.Fatalf("Tools: %v", err)
			}
			names = append(names, tool.Name)
		}
		if len(names) != 6 {
			t.Fatalf("esperaba 6 herramientas por stdio, obtuve %d: %v", len(names), names)
		}
		res, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: "lexdag://repos"})
		if err != nil || !strings.Contains(res.Contents[0].Text, "demo-cli") {
			t.Fatalf("ReadResource por CommandTransport falló: err=%v res=%+v", err, res)
		}
	})
}
