package postgres

import (
	"errors"

	"github.com/jackc/pgx/v5"
)

// ErrCodeResourceNotFound corresponde al código estable anti-IDOR en docs/ARQUITECTURA.md §7.
const ErrCodeResourceNotFound = "RESOURCE_NOT_FOUND"

var (
	// ErrNotFound representa un recurso inexistente u oculto por RLS (HTTP 404 anti-IDOR).
	ErrNotFound = errors.New("recurso no encontrado")
	// ErrUnsafeDBRole indica que la conexión de aplicación usa un rol SUPERUSER o con BYPASSRLS.
	ErrUnsafeDBRole = errors.New("rol de base de datos inseguro")
	// ErrInvalidOrgID indica que se intentó abrir una transacción multi-tenant con UUID nulo.
	ErrInvalidOrgID = errors.New("organization_id inválido")
)

// MapError traduce pgx.ErrNoRows a ErrNotFound (RESOURCE_NOT_FOUND) para evitar fugas cross-tenant.
func MapError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return err
}
