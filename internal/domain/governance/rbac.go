package governance

import (
	"fmt"
	"slices"
	"strings"
)

// Role representa un rol RBAC vivo dentro de una organización.
type Role string

const (
	RoleOwner    Role = "owner"
	RoleApprover Role = "approver"
	RoleEditor   Role = "editor"
	RoleViewer   Role = "viewer"
)

// Scope representa un permiso atómico asignable a un PAT o derivado de un rol.
type Scope string

const (
	ScopeRepoRead      Scope = "repo:read"
	ScopeRepoWrite     Scope = "repo:write"
	ScopePRDraft       Scope = "pr:draft"
	ScopePRReview      Scope = "pr:review"
	ScopePRMerge       Scope = "pr:merge"
	ScopeEvidenceWrite Scope = "evidence:write"
	ScopeAdmin         Scope = "admin"
)

// TokenKind diferencia PATs personales de PATs emitidos para agentes automatizados.
type TokenKind string

const (
	TokenKindPersonal TokenKind = "personal"
	TokenKindAgent    TokenKind = "agent"
)

// AuthMethod indica el mecanismo con el que se autenticó el principal actual.
type AuthMethod string

const (
	AuthMethodSession     AuthMethod = "session"
	AuthMethodPATPersonal AuthMethod = "pat_personal"
	AuthMethodPATAgent    AuthMethod = "pat_agent"
)

// AccessRequest describe una evaluación pura de autorización en gobernanza.
type AccessRequest struct {
	LiveRole            Role
	Method              AuthMethod
	TokenScopes         []Scope
	RequiredScope       Scope
	RequireHumanSession bool
}

var canonicalScopeOrder = []Scope{
	ScopeRepoRead,
	ScopeRepoWrite,
	ScopePRDraft,
	ScopeEvidenceWrite,
	ScopePRReview,
	ScopePRMerge,
	ScopeAdmin,
}

var roleScopesMap = map[Role][]Scope{
	RoleViewer: {
		ScopeRepoRead,
	},
	RoleEditor: {
		ScopeRepoRead,
		ScopeRepoWrite,
		ScopePRDraft,
		ScopeEvidenceWrite,
	},
	RoleApprover: {
		ScopeRepoRead,
		ScopeRepoWrite,
		ScopePRDraft,
		ScopeEvidenceWrite,
		ScopePRReview,
		ScopePRMerge,
	},
	RoleOwner: {
		ScopeRepoRead,
		ScopeRepoWrite,
		ScopePRDraft,
		ScopeEvidenceWrite,
		ScopePRReview,
		ScopePRMerge,
		ScopeAdmin,
	},
}

// ParseRole valida y normaliza una cadena de rol RBAC.
func ParseRole(s string) (Role, error) {
	role := Role(strings.ToLower(strings.TrimSpace(s)))
	if _, ok := roleScopesMap[role]; !ok {
		return "", newDomainError(ErrCodeInvalidRequest, fmt.Sprintf("rol inválido: %q", s), nil)
	}
	return role, nil
}

// ParseScope valida y normaliza una cadena de scope.
func ParseScope(s string) (Scope, error) {
	scope := Scope(strings.ToLower(strings.TrimSpace(s)))
	if !slices.Contains(canonicalScopeOrder, scope) {
		return "", newDomainError(ErrCodeInvalidRequest, fmt.Sprintf("scope inválido: %q", s), nil)
	}
	return scope, nil
}

// ParseTokenKind valida y normaliza el tipo de PAT (personal | agent).
func ParseTokenKind(s string) (TokenKind, error) {
	kind := TokenKind(strings.ToLower(strings.TrimSpace(s)))
	switch kind {
	case TokenKindPersonal, TokenKindAgent:
		return kind, nil
	default:
		return "", newDomainError(ErrCodeInvalidRequest, fmt.Sprintf("tipo de token inválido: %q", s), nil)
	}
}

// RoleScopes devuelve una copia ordenada de los scopes asociados a un rol vivo.
func RoleScopes(role Role) []Scope {
	scopes, ok := roleScopesMap[role]
	if !ok {
		return nil
	}
	out := make([]Scope, len(scopes))
	copy(out, scopes)
	return out
}

// IsAgentForbiddenScope indica si el scope está prohibido para tokens kind=agent (ADR-0003).
func IsAgentForbiddenScope(scope Scope) bool {
	switch scope {
	case ScopePRReview, ScopePRMerge, ScopeAdmin:
		return true
	default:
		return false
	}
}

// ValidatePATScopes valida los scopes solicitados para un nuevo PAT contra el techo duro de agente
// y contra el rol vivo del emisor. Devuelve los scopes deduplicados en orden canónico.
func ValidatePATScopes(liveRole Role, kind TokenKind, requested []Scope) ([]Scope, error) {
	roleScopes, ok := roleScopesMap[liveRole]
	if !ok {
		return nil, newDomainError(ErrCodeInvalidRequest, fmt.Sprintf("rol inválido: %q", liveRole), nil)
	}
	if kind != TokenKindPersonal && kind != TokenKindAgent {
		return nil, newDomainError(ErrCodeInvalidRequest, fmt.Sprintf("tipo de token inválido: %q", kind), nil)
	}
	if len(requested) == 0 {
		return nil, newDomainError(ErrCodeInvalidRequest, "el token debe incluir al menos un scope", nil)
	}

	reqSet := make(map[Scope]struct{}, len(requested))
	for _, raw := range requested {
		sc, err := ParseScope(string(raw))
		if err != nil {
			return nil, err
		}
		reqSet[sc] = struct{}{}
	}

	// Primero se verifica el techo duro de agentes (AGENT_ACTION_FORBIDDEN).
	if kind == TokenKindAgent {
		for _, sc := range canonicalScopeOrder {
			if _, present := reqSet[sc]; present && IsAgentForbiddenScope(sc) {
				return nil, newDomainError(
					ErrCodeAgentActionForbidden,
					fmt.Sprintf("los tokens kind=agent no pueden recibir el scope %q", sc),
					nil,
				)
			}
		}
	}

	// Después se verifica que no haya escalación sobre el rol vivo.
	for _, sc := range canonicalScopeOrder {
		if _, present := reqSet[sc]; present && !slices.Contains(roleScopes, sc) {
			return nil, newDomainError(
				ErrCodeForbidden,
				fmt.Sprintf("el rol %q no habilita el scope %q", liveRole, sc),
				nil,
			)
		}
	}

	out := make([]Scope, 0, len(reqSet))
	for _, sc := range canonicalScopeOrder {
		if _, present := reqSet[sc]; present {
			out = append(out, sc)
		}
	}
	return out, nil
}

// EffectiveScopes calcula los permisos efectivos: rol_vivo para sesiones,
// rol_vivo ∩ token_scopes para PAT personal, y excluyendo además scopes de agente prohibidos para PAT agent.
func EffectiveScopes(liveRole Role, method AuthMethod, tokenScopes []Scope) []Scope {
	roleScopes, ok := roleScopesMap[liveRole]
	if !ok {
		return nil
	}

	switch method {
	case AuthMethodSession:
		out := make([]Scope, len(roleScopes))
		copy(out, roleScopes)
		return out
	case AuthMethodPATPersonal, AuthMethodPATAgent:
		tokSet := make(map[Scope]struct{}, len(tokenScopes))
		for _, sc := range tokenScopes {
			tokSet[sc] = struct{}{}
		}
		out := make([]Scope, 0, len(roleScopes))
		for _, sc := range roleScopes {
			if _, present := tokSet[sc]; !present {
				continue
			}
			if method == AuthMethodPATAgent && IsAgentForbiddenScope(sc) {
				continue
			}
			out = append(out, sc)
		}
		return out
	default:
		return nil
	}
}

// Authorize evalúa la precedencia de autorización:
// 1. Validación de rol, método y scope requerido.
// 2. Techo duro de agente (AGENT_ACTION_FORBIDDEN).
// 3. Barrera HITL de sesión humana (HUMAN_SESSION_REQUIRED).
// 4. Comprobación de RequiredScope en EffectiveScopes (FORBIDDEN).
func Authorize(req AccessRequest) error {
	if _, ok := roleScopesMap[req.LiveRole]; !ok {
		return newDomainError(ErrCodeInvalidRequest, fmt.Sprintf("rol inválido: %q", req.LiveRole), nil)
	}
	switch req.Method {
	case AuthMethodSession, AuthMethodPATPersonal, AuthMethodPATAgent:
	default:
		return newDomainError(ErrCodeInvalidRequest, fmt.Sprintf("método de autenticación inválido: %q", req.Method), nil)
	}
	if req.RequiredScope != "" && !slices.Contains(canonicalScopeOrder, req.RequiredScope) {
		return newDomainError(ErrCodeInvalidRequest, fmt.Sprintf("scope requerido inválido: %q", req.RequiredScope), nil)
	}

	if req.Method == AuthMethodPATAgent && (req.RequireHumanSession || IsAgentForbiddenScope(req.RequiredScope)) {
		return newDomainError(
			ErrCodeAgentActionForbidden,
			"los tokens de agente no tienen permitido ejecutar acciones reservadas a humanos",
			nil,
		)
	}

	if req.RequireHumanSession && req.Method != AuthMethodSession {
		return newDomainError(
			ErrCodeHumanSessionRequired,
			"esta acción requiere una sesión humana activa en la interfaz web",
			nil,
		)
	}

	if req.RequiredScope != "" {
		effective := EffectiveScopes(req.LiveRole, req.Method, req.TokenScopes)
		if !slices.Contains(effective, req.RequiredScope) {
			return newDomainError(
				ErrCodeForbidden,
				fmt.Sprintf("permisos insuficientes: se requiere el scope %q", req.RequiredScope),
				nil,
			)
		}
	}
	return nil
}

// ScopesToStrings convierte un slice de Scope a []string para persistencia SQL o JSON.
func ScopesToStrings(scopes []Scope) []string {
	out := make([]string, len(scopes))
	for i, s := range scopes {
		out[i] = string(s)
	}
	return out
}

// StringsToScopes convierte un slice de string validando cada scope.
func StringsToScopes(raw []string) ([]Scope, error) {
	out := make([]Scope, 0, len(raw))
	for _, s := range raw {
		sc, err := ParseScope(s)
		if err != nil {
			return nil, err
		}
		out = append(out, sc)
	}
	return out, nil
}
