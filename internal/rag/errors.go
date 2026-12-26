package rag

import "errors"

var (
	ErrInvalidInput        = errors.New("rag: parámetros de búsqueda inválidos")
	ErrRepoNotFound        = errors.New("rag: repositorio no encontrado")
	ErrBranchNotFound      = errors.New("rag: rama no encontrada")
	ErrProviderUnavailable = errors.New("rag: proveedor IA temporalmente no disponible")
)
