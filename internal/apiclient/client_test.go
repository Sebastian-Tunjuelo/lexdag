package apiclient

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidateServerURL(t *testing.T) {
	cases := []struct {
		name     string
		raw      string
		insecure bool
		want     string
		wantErr  string
	}{
		{"https remoto valido", "https://api.lexdag.example/", false, "https://api.lexdag.example", ""},
		{"http localhost permitido", "http://localhost:8080/", false, "http://localhost:8080", ""},
		{"http 127.0.0.1 permitido", "http://127.0.0.1:8080", false, "http://127.0.0.1:8080", ""},
		{"http ipv6 loopback permitido", "http://[::1]:8080", false, "http://[::1]:8080", ""},
		{"http remoto bloqueado", "http://api.lexdag.example", false, "", ErrCodeInsecureTransport},
		{"http remoto con opt-in", "http://api.lexdag.example", true, "http://api.lexdag.example", ""},
		{"userinfo prohibido", "https://user:pass@api.lexdag.example", false, "", ErrCodeInsecureTransport},
		{"query prohibido", "https://api.lexdag.example?x=1", false, "", ErrCodeInsecureTransport},
		{"esquema invalido", "ftp://api.lexdag.example", false, "", ErrCodeInsecureTransport},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ValidateServerURL(tc.raw, tc.insecure)
			if tc.wantErr != "" {
				var le *LocalError
				if !errors.As(err, &le) || le.Code != tc.wantErr {
					t.Fatalf("esperaba LocalError %q, got %v", tc.wantErr, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("error inesperado: %v", err)
			}
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestClientBearerNoCookiesAndProblemDetails(t *testing.T) {
	const token = "lxd_pat_test_secret_123"
	var sawAuth, sawCookie string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawAuth = r.Header.Get("Authorization")
		sawCookie = r.Header.Get("Cookie")
		switch r.URL.Path {
		case "/api/v1/auth/me":
			http.SetCookie(w, &http.Cookie{Name: "lexdag_session", Value: "should-never-be-stored"})
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(MeResponse{
				UserID:     "u-1",
				AuthMethod: "pat_personal",
			})
		case "/api/v1/orgs/org1/repos/r1/prs/p1/sync":
			w.Header().Set("Content-Type", "application/problem+json")
			w.Header().Set("Retry-After", "12")
			w.WriteHeader(http.StatusConflict)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code":   "MERGE_CONFLICT",
				"detail": "existen conflictos de fusión",
				"conflicts": []TreeConflictDetail{
					{
						DocKey: "sla-cloud",
						Kind:   "body_conflict",
						Target: "tope-general",
						Base:   "base",
						Ours:   "ours",
						Theirs: "theirs",
					},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	client, err := New(srv.URL, token, Options{})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	me, err := client.GetMe(context.Background())
	if err != nil {
		t.Fatalf("GetMe: %v", err)
	}
	if me.UserID != "u-1" {
		t.Fatalf("me inesperado: %+v", me)
	}
	if sawAuth != "Bearer "+token {
		t.Fatalf("Authorization inesperado: %q", sawAuth)
	}

	// La segunda llamada jamás debe reenviar la cookie enviada por el servidor.
	_, err = client.SyncPR(context.Background(), "org1", "r1", "p1")
	if sawCookie != "" {
		t.Fatalf("el cliente no debe almacenar ni enviar cookies, recibió %q", sawCookie)
	}
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("esperaba *APIError, got %v", err)
	}
	if apiErr.Status != http.StatusConflict || apiErr.Code != "MERGE_CONFLICT" || apiErr.RetryAfter != 12 {
		t.Fatalf("APIError inesperado: %+v", apiErr)
	}
	if len(apiErr.Conflicts) != 1 || apiErr.Conflicts[0].Target != "tope-general" {
		t.Fatalf("conflicts inesperados: %+v", apiErr.Conflicts)
	}
}

func TestDownloadEvidenceSHA256Verification(t *testing.T) {
	payload := []byte("evidencia-inmutable-lexdag")
	sum := sha256.Sum256(payload)
	goodHash := hex.EncodeToString(sum[:])

	tamper := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-LexDAG-Content-SHA256", goodHash)
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", `attachment; filename="evidencia.txt"`)
		data := append([]byte(nil), payload...)
		if tamper {
			data[0] ^= 0xff
		}
		_, _ = w.Write(data)
	}))
	defer srv.Close()

	client, err := New(srv.URL, "lxd_pat_abc", Options{})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	var buf bytes.Buffer
	res, err := client.DownloadEvidenceFile(context.Background(), "o1", "r1", "e1", &buf)
	if err != nil {
		t.Fatalf("DownloadEvidenceFile válido falló: %v", err)
	}
	if res.ContentSHA256 != goodHash || !bytes.Equal(buf.Bytes(), payload) {
		t.Fatalf("descarga inesperada: res=%+v data=%q", res, buf.String())
	}

	tamper = true
	buf.Reset()
	_, err = client.DownloadEvidenceFile(context.Background(), "o1", "r1", "e1", &buf)
	var le *LocalError
	if !errors.As(err, &le) || le.Code != ErrCodeHashMismatch {
		t.Fatalf("esperaba HASH_MISMATCH, got %v", err)
	}
	if strings.Contains(le.Error(), "lxd_pat_abc") {
		t.Fatalf("error filtró el secreto PAT: %q", le.Error())
	}
}

type failingRoundTripper struct{ err error }

func (f failingRoundTripper) RoundTrip(_ *http.Request) (*http.Response, error) {
	return nil, f.err
}

func TestUploadEvidenceFile_NoRaceOnImmediateTransportError(t *testing.T) {
	dir := t.TempDir()
	fp := filepath.Join(dir, "evidencia.txt")
	if err := os.WriteFile(fp, bytes.Repeat([]byte("A"), 64*1024), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	client, err := New("http://127.0.0.1:1", "lxd_pat_test", Options{})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	client.httpClient = &http.Client{Transport: failingRoundTripper{err: errors.New("boom")}}

	_, err = client.UploadEvidenceFile(context.Background(), "o1", "r1", UploadEvidenceRequest{
		Kind:     "attachment",
		Title:    "Prueba race",
		FilePath: fp,
	})
	if err == nil {
		t.Fatal("esperaba error de transporte")
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = client.UploadEvidenceFile(ctx, "o1", "r1", UploadEvidenceRequest{
		Kind:     "attachment",
		Title:    "Prueba ctx cancelado",
		FilePath: fp,
	})
	if err == nil {
		t.Fatal("esperaba error con contexto cancelado")
	}
}
