package blobs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"

	"github.com/google/uuid"
)

var (
	safeSegmentRe = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
	sha256HexRe   = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// PutResult devuelve la ubicación y el hash verificable calculado en servidor tras almacenar un objeto.
type PutResult struct {
	Key         string
	SHA256Hex   string
	SizeBytes   int64
	ContentType string
}

// GetResult encapsula el flujo de lectura y metadatos de un objeto almacenado.
type GetResult struct {
	Body        io.ReadCloser
	SizeBytes   int64
	ContentType string
}

// BlobStore abstrae el almacenamiento de evidencias binarias acotado estrictamente por organización.
type BlobStore interface {
	Put(ctx context.Context, orgID uuid.UUID, relPrefix string, body io.Reader, maxBytes int64, contentType string) (PutResult, error)
	Get(ctx context.Context, orgID uuid.UUID, fullKey string) (GetResult, error)
	Delete(ctx context.Context, orgID uuid.UUID, fullKey string) error
	EnsureBucket(ctx context.Context) error
}

// S3Config contiene los parámetros de conexión para un bucket compatible con S3 (MinIO / Cloudflare R2).
type S3Config struct {
	Endpoint         string
	Region           string
	Bucket           string
	AccessKeyID      string
	SecretAccessKey  string
	UsePathStyle     bool
	AutoCreateBucket bool
}

func validateRelPath(rel string) error {
	if rel == "" {
		return ErrInvalidKey
	}
	if strings.HasPrefix(rel, "/") || strings.HasSuffix(rel, "/") {
		return ErrInvalidKey
	}
	if strings.Contains(rel, "\\") || strings.Contains(rel, "\x00") {
		return ErrInvalidKey
	}
	segments := strings.Split(rel, "/")
	for _, seg := range segments {
		if seg == "" || seg == "." || seg == ".." || !safeSegmentRe.MatchString(seg) {
			return ErrInvalidKey
		}
	}
	return nil
}

func validateOrgKey(orgID uuid.UUID, fullKey string) error {
	if orgID == uuid.Nil {
		return ErrInvalidOrgID
	}
	prefix := orgID.String() + "/"
	if !strings.HasPrefix(fullKey, prefix) {
		return ErrInvalidKey
	}
	rest := strings.TrimPrefix(fullKey, prefix)
	return validateRelPath(rest)
}

func buildFullKey(orgID uuid.UUID, relPrefix, sha256Hex string) (string, error) {
	if orgID == uuid.Nil {
		return "", ErrInvalidOrgID
	}
	if err := validateRelPath(relPrefix); err != nil {
		return "", err
	}
	if !sha256HexRe.MatchString(sha256Hex) {
		return "", ErrInvalidKey
	}
	full := orgID.String() + "/" + relPrefix + "/" + sha256Hex
	if err := validateOrgKey(orgID, full); err != nil {
		return "", err
	}
	return full, nil
}

type spooledFile struct {
	file      *os.File
	path      string
	size      int64
	sha256Hex string
}

func (sf *spooledFile) cleanup() {
	if sf == nil {
		return
	}
	if sf.file != nil {
		_ = sf.file.Close()
		sf.file = nil
	}
	if sf.path != "" {
		_ = os.Remove(sf.path)
		sf.path = ""
	}
}

// spoolToTempFile copia body hacia un archivo temporal acotado a maxBytes mientras calcula SHA-256.
// Mantiene el uso de memoria heap constante (~32 KiB) incluso con blobs de varios MiB.
func spoolToTempFile(body io.Reader, maxBytes int64) (*spooledFile, error) {
	if body == nil {
		return nil, ErrEmptyBody
	}
	if maxBytes <= 0 {
		return nil, errors.New("blobs: maxBytes debe ser mayor que cero")
	}

	tmp, err := os.CreateTemp("", "lexdag-blob-*")
	if err != nil {
		return nil, fmt.Errorf("blobs: error al crear archivo temporal: %w", err)
	}
	sf := &spooledFile{file: tmp, path: tmp.Name()}

	hasher := sha256.New()
	limited := io.LimitReader(body, maxBytes+1)
	buf := make([]byte, 32*1024)
	n, copyErr := io.CopyBuffer(io.MultiWriter(tmp, hasher), limited, buf)
	if copyErr != nil {
		sf.cleanup()
		var maxErr *http.MaxBytesError
		if errors.As(copyErr, &maxErr) {
			return nil, ErrBodyTooLarge
		}
		return nil, fmt.Errorf("blobs: error al leer flujo de evidencia: %w", copyErr)
	}
	if n == 0 {
		sf.cleanup()
		return nil, ErrEmptyBody
	}
	if n > maxBytes {
		sf.cleanup()
		return nil, ErrBodyTooLarge
	}
	if _, seekErr := tmp.Seek(0, io.SeekStart); seekErr != nil {
		sf.cleanup()
		return nil, fmt.Errorf("blobs: error al rebobinar archivo temporal: %w", seekErr)
	}

	sf.size = n
	sf.sha256Hex = hex.EncodeToString(hasher.Sum(nil))
	return sf, nil
}
