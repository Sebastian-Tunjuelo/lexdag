package mcpserver

import (
	"context"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/auth"
)

type ctxKeyPrincipal struct{}

// WithPrincipal adjunta el Principal autenticado al contexto para DirectBackend.
func WithPrincipal(ctx context.Context, p auth.Principal) context.Context {
	return context.WithValue(ctx, ctxKeyPrincipal{}, p)
}

// PrincipalFromContext recupera el Principal autenticado del contexto.
func PrincipalFromContext(ctx context.Context) (auth.Principal, bool) {
	p, ok := ctx.Value(ctxKeyPrincipal{}).(auth.Principal)
	return p, ok
}
