package blobs

import (
	"bytes"
	"context"
	"io"
	"os"
	"strings"
	"sync"

	"github.com/google/uuid"
)

type memoryObject struct {
	data        []byte
	contentType string
}

// MemoryStore es una implementación en memoria segura para concurrencia destinada a pruebas unitarias.
type MemoryStore struct {
	mu      sync.RWMutex
	objects map[string]memoryObject
}

// NewMemoryStore crea un almacén de blobs en memoria vacío.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		objects: make(map[string]memoryObject),
	}
}

// EnsureBucket es una operación no-op en memoria.
func (m *MemoryStore) EnsureBucket(_ context.Context) error {
	return nil
}

// Put aplica exactamente las mismas validaciones de prefijo, vacío, límite maxBytes y SHA-256 que S3Store.
func (m *MemoryStore) Put(_ context.Context, orgID uuid.UUID, relPrefix string, body io.Reader, maxBytes int64, contentType string) (PutResult, error) {
	if orgID == uuid.Nil {
		return PutResult{}, ErrInvalidOrgID
	}
	if err := validateRelPath(relPrefix); err != nil {
		return PutResult{}, err
	}

	sf, err := spoolToTempFile(body, maxBytes)
	if err != nil {
		return PutResult{}, err
	}
	defer sf.cleanup()

	data, err := os.ReadFile(sf.path) // #nosec G304 -- ruta controlada creada por os.CreateTemp
	if err != nil {
		return PutResult{}, err
	}

	fullKey, err := buildFullKey(orgID, relPrefix, sf.sha256Hex)
	if err != nil {
		return PutResult{}, err
	}

	return m.storeBytes(fullKey, data, sf.size, sf.sha256Hex, contentType), nil
}

// PutFile almacena un *os.File ya volcado y hasheado sin crear un segundo archivo temporal.
func (m *MemoryStore) PutFile(_ context.Context, orgID uuid.UUID, relPrefix string, file *os.File, size int64, sha256Hex, contentType string) (PutResult, error) {
	if file == nil || size <= 0 {
		return PutResult{}, ErrEmptyBody
	}
	fullKey, err := buildFullKey(orgID, relPrefix, sha256Hex)
	if err != nil {
		return PutResult{}, err
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return PutResult{}, err
	}
	data, err := io.ReadAll(io.LimitReader(file, size+1))
	if err != nil {
		return PutResult{}, err
	}
	if int64(len(data)) != size {
		return PutResult{}, ErrBodyTooLarge
	}
	return m.storeBytes(fullKey, data, size, sha256Hex, contentType), nil
}

func (m *MemoryStore) storeBytes(fullKey string, data []byte, size int64, sha256Hex, contentType string) PutResult {
	ct := strings.TrimSpace(contentType)
	if ct == "" {
		ct = "application/octet-stream"
	}

	m.mu.Lock()
	m.objects[fullKey] = memoryObject{
		data:        data,
		contentType: ct,
	}
	m.mu.Unlock()

	return PutResult{
		Key:         fullKey,
		SHA256Hex:   sha256Hex,
		SizeBytes:   size,
		ContentType: ct,
	}
}

// Get valida el prefijo <org_id>/ y devuelve una copia aislada de los bytes almacenados.
func (m *MemoryStore) Get(_ context.Context, orgID uuid.UUID, fullKey string) (GetResult, error) {
	if err := validateOrgKey(orgID, fullKey); err != nil {
		return GetResult{}, err
	}

	m.mu.RLock()
	obj, ok := m.objects[fullKey]
	m.mu.RUnlock()
	if !ok {
		return GetResult{}, ErrNotFound
	}

	cp := make([]byte, len(obj.data))
	copy(cp, obj.data)
	return GetResult{
		Body:        io.NopCloser(bytes.NewReader(cp)),
		SizeBytes:   int64(len(cp)),
		ContentType: obj.contentType,
	}, nil
}

// Delete valida el prefijo <org_id>/ y elimina el objeto si existe.
func (m *MemoryStore) Delete(_ context.Context, orgID uuid.UUID, fullKey string) error {
	if err := validateOrgKey(orgID, fullKey); err != nil {
		return err
	}

	m.mu.Lock()
	delete(m.objects, fullKey)
	m.mu.Unlock()
	return nil
}

// Len devuelve la cantidad total de objetos almacenados (útil en pruebas unitarias).
func (m *MemoryStore) Len() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.objects)
}

// CorruptForTest reemplaza los bytes de un objeto existente para probar detección SHA-256.
func (m *MemoryStore) CorruptForTest(fullKey string, newData []byte) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if obj, ok := m.objects[fullKey]; ok {
		cp := make([]byte, len(newData))
		copy(cp, newData)
		obj.data = cp
		m.objects[fullKey] = obj
	}
}
