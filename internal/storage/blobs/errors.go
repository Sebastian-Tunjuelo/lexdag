package blobs

import "errors"

var (
	// ErrInvalidOrgID indica que el identificador de organización es nulo o inválido.
	ErrInvalidOrgID = errors.New("blobs: organization_id inválido")
	// ErrInvalidKey indica un prefijo o clave de objeto fuera del formato seguro <org_id>/...
	ErrInvalidKey = errors.New("blobs: clave o prefijo de objeto inválido")
	// ErrEmptyBody indica que el contenido a almacenar está vacío (0 bytes).
	ErrEmptyBody = errors.New("blobs: el archivo de evidencia está vacío")
	// ErrBodyTooLarge indica que el contenido supera el tamaño máximo permitido.
	ErrBodyTooLarge = errors.New("blobs: el archivo excede el tamaño máximo permitido")
	// ErrNotFound indica que el objeto solicitado no existe en el almacenamiento.
	ErrNotFound = errors.New("blobs: objeto no encontrado")
	// ErrUnavailable indica que el backend de almacenamiento no está disponible.
	ErrUnavailable = errors.New("blobs: almacenamiento de objetos no disponible")
)
