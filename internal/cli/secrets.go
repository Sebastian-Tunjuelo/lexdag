package cli

import (
	"errors"
	"fmt"
	"sync"

	"github.com/zalando/go-keyring"
)

const keyringService = "lexdag-cli"

// ErrSecretNotFound indica que no existe una credencial almacenada para el perfil solicitado.
var ErrSecretNotFound = errors.New("secreto no encontrado")

// SecretStore abstrae el almacenamiento de PATs (keychain del SO en producción, memoria en pruebas).
type SecretStore interface {
	Set(service, account, secret string) error
	Get(service, account string) (string, error)
	Delete(service, account string) error
}

func profileAccount(profile string) string {
	return "profile:" + profile
}

// OSKeyringStore persiste secretos únicamente en el keychain nativo del sistema operativo.
type OSKeyringStore struct{}

// Set guarda o actualiza el secreto en el keychain del SO.
func (OSKeyringStore) Set(service, account, secret string) error {
	if err := keyring.Set(service, account, secret); err != nil {
		return fmt.Errorf("no se pudo guardar el token en el keychain del sistema: %w", err)
	}
	return nil
}

// Get recupera el secreto desde el keychain del SO.
func (OSKeyringStore) Get(service, account string) (string, error) {
	val, err := keyring.Get(service, account)
	if err != nil {
		if errors.Is(err, keyring.ErrNotFound) {
			return "", ErrSecretNotFound
		}
		return "", fmt.Errorf("no se pudo leer el token desde el keychain del sistema: %w", err)
	}
	return val, nil
}

// Delete elimina el secreto del keychain del SO.
func (OSKeyringStore) Delete(service, account string) error {
	err := keyring.Delete(service, account)
	if err != nil {
		if errors.Is(err, keyring.ErrNotFound) {
			return ErrSecretNotFound
		}
		return fmt.Errorf("no se pudo eliminar el token del keychain del sistema: %w", err)
	}
	return nil
}

// MemorySecretStore implementa SecretStore en memoria de forma segura para concurrencia (uso en pruebas).
type MemorySecretStore struct {
	mu   sync.RWMutex
	data map[string]string
}

// NewMemorySecretStore crea un almacén de secretos en memoria vacío.
func NewMemorySecretStore() *MemorySecretStore {
	return &MemorySecretStore{
		data: make(map[string]string),
	}
}

func memSecretKey(service, account string) string {
	return service + "\x00" + account
}

// Set almacena un secreto en memoria.
func (m *MemorySecretStore) Set(service, account, secret string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.data == nil {
		m.data = make(map[string]string)
	}
	m.data[memSecretKey(service, account)] = secret
	return nil
}

// Get recupera un secreto en memoria o devuelve ErrSecretNotFound.
func (m *MemorySecretStore) Get(service, account string) (string, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	v, ok := m.data[memSecretKey(service, account)]
	if !ok {
		return "", ErrSecretNotFound
	}
	return v, nil
}

// Delete elimina un secreto en memoria o devuelve ErrSecretNotFound.
func (m *MemorySecretStore) Delete(service, account string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := memSecretKey(service, account)
	if _, ok := m.data[k]; !ok {
		return ErrSecretNotFound
	}
	delete(m.data, k)
	return nil
}
