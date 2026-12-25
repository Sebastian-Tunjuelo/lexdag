package blobs

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func runBlobStoreRF2Suite(t *testing.T, store BlobStore) {
	t.Helper()
	ctx := context.Background()
	orgA := uuid.New()
	orgB := uuid.New()

	if err := store.EnsureBucket(ctx); err != nil {
		t.Fatalf("EnsureBucket inicial falló: %v", err)
	}
	if err := store.EnsureBucket(ctx); err != nil {
		t.Fatalf("EnsureBucket idempotente falló: %v", err)
	}

	payload := []byte("contenido sintetico de evidencia para lexdag")
	sum := sha256.Sum256(payload)
	wantHash := hex.EncodeToString(sum[:])
	prefix := uuid.NewString() + "/" + uuid.NewString()

	res, err := store.Put(ctx, orgA, prefix, bytes.NewReader(payload), 1024, "text/plain")
	if err != nil {
		t.Fatalf("Put válido falló: %v", err)
	}
	wantKey := orgA.String() + "/" + prefix + "/" + wantHash
	if res.Key != wantKey {
		t.Fatalf("Key inesperada: obtuve %q, esperaba %q", res.Key, wantKey)
	}
	if res.SHA256Hex != wantHash || res.SizeBytes != int64(len(payload)) {
		t.Fatalf("metadatos inesperados: %+v", res)
	}

	// Get en misma org devuelve bytes idénticos.
	got, err := store.Get(ctx, orgA, res.Key)
	if err != nil {
		t.Fatalf("Get orgA falló: %v", err)
	}
	data, err := io.ReadAll(got.Body)
	_ = got.Body.Close()
	if err != nil || !bytes.Equal(data, payload) {
		t.Fatalf("bytes descargados no coinciden: err=%v len=%d", err, len(data))
	}

	// Aislamiento cross-tenant: orgB no puede leer ni borrar claves de orgA.
	if _, err := store.Get(ctx, orgB, res.Key); !errors.Is(err, ErrInvalidKey) {
		t.Fatalf("Get cross-tenant debía fallar con ErrInvalidKey, obtuve %v", err)
	}
	if err := store.Delete(ctx, orgB, res.Key); !errors.Is(err, ErrInvalidKey) {
		t.Fatalf("Delete cross-tenant debía fallar con ErrInvalidKey, obtuve %v", err)
	}

	// Path traversal y prefijos inválidos bloqueados.
	for _, badPrefix := range []string{"", "/abs", "rel/", "../escape", "a/../b", `a\b`, "a//b"} {
		if _, err := store.Put(ctx, orgA, badPrefix, bytes.NewReader(payload), 1024, "text/plain"); !errors.Is(err, ErrInvalidKey) {
			t.Fatalf("Put debía rechazar relPrefix %q con ErrInvalidKey, obtuve %v", badPrefix, err)
		}
	}
	if _, err := store.Put(ctx, uuid.Nil, prefix, bytes.NewReader(payload), 1024, "text/plain"); !errors.Is(err, ErrInvalidOrgID) {
		t.Fatalf("Put con orgID nulo debía fallar con ErrInvalidOrgID, obtuve %v", err)
	}

	// Archivo vacío y exceso de maxBytes.
	if _, err := store.Put(ctx, orgA, prefix, bytes.NewReader(nil), 1024, "text/plain"); !errors.Is(err, ErrEmptyBody) {
		t.Fatalf("Put vacío debía fallar con ErrEmptyBody, obtuve %v", err)
	}
	if _, err := store.Put(ctx, orgA, prefix, bytes.NewReader(bytes.Repeat([]byte("x"), 17)), 16, "text/plain"); !errors.Is(err, ErrBodyTooLarge) {
		t.Fatalf("Put > maxBytes debía fallar con ErrBodyTooLarge, obtuve %v", err)
	}

	// Delete válido y Get posterior devuelve ErrNotFound.
	if err := store.Delete(ctx, orgA, res.Key); err != nil {
		t.Fatalf("Delete orgA falló: %v", err)
	}
	if _, err := store.Get(ctx, orgA, res.Key); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get tras Delete debía fallar con ErrNotFound, obtuve %v", err)
	}
}

func TestRF2_MemoryBlobStore(t *testing.T) {
	t.Run("RF-2: MemoryStore cumple validaciones de SHA-256, maxBytes, vacio y prefijo org_id", func(t *testing.T) {
		runBlobStoreRF2Suite(t, NewMemoryStore())
	})
}

func TestRF2_S3BlobStoreMinIO(t *testing.T) {
	endpoint := strings.TrimSpace(os.Getenv("LEXDAG_TEST_S3_ENDPOINT"))
	bucket := strings.TrimSpace(os.Getenv("LEXDAG_TEST_S3_BUCKET"))
	accessKey := strings.TrimSpace(os.Getenv("LEXDAG_TEST_S3_ACCESS_KEY_ID"))
	secretKey := strings.TrimSpace(os.Getenv("LEXDAG_TEST_S3_SECRET_ACCESS_KEY"))
	region := strings.TrimSpace(os.Getenv("LEXDAG_TEST_S3_REGION"))
	require := os.Getenv("LEXDAG_REQUIRE_S3_TESTS") == "1"

	if endpoint == "" || bucket == "" || accessKey == "" || secretKey == "" {
		if require {
			t.Fatal("LEXDAG_REQUIRE_S3_TESTS=1 pero faltan variables LEXDAG_TEST_S3_*")
		}
		t.Skip("omitida prueba de integración S3/MinIO: defina LEXDAG_TEST_S3_*")
	}

	store, err := NewS3Store(context.Background(), S3Config{
		Endpoint:        endpoint,
		Region:          region,
		Bucket:          bucket,
		AccessKeyID:     accessKey,
		SecretAccessKey: secretKey,
		UsePathStyle:    true,
	})
	if err != nil {
		t.Fatalf("NewS3Store: %v", err)
	}

	t.Run("RF-2: S3Store contra MinIO real cumple EnsureBucket, Put, Get, Delete y bloqueo cross-tenant", func(t *testing.T) {
		runBlobStoreRF2Suite(t, store)
	})
}
