package governance

import (
	"errors"
	"slices"
	"testing"

	"pgregory.net/rapid"
)

func genRole() *rapid.Generator[Role] {
	return rapid.SampledFrom([]Role{RoleViewer, RoleEditor, RoleApprover, RoleOwner})
}

func genScope() *rapid.Generator[Scope] {
	return rapid.SampledFrom(canonicalScopeOrder)
}

func genMethod() *rapid.Generator[AuthMethod] {
	return rapid.SampledFrom([]AuthMethod{AuthMethodSession, AuthMethodPATPersonal, AuthMethodPATAgent})
}

func TestRF8_GovernanceProperties(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		role := genRole().Draw(t, "role")
		method := genMethod().Draw(t, "method")
		tokScopes := rapid.SliceOf(genScope()).Draw(t, "token_scopes")
		reqScope := rapid.SampledFrom(append([]Scope{""}, canonicalScopeOrder...)).Draw(t, "required_scope")
		requireHuman := rapid.Bool().Draw(t, "require_human")

		eff := EffectiveScopes(role, method, tokScopes)
		rScopes := RoleScopes(role)

		// (a) Ningún pat_agent obtiene jamás pr:review, pr:merge, admin ni pasa RequireHumanSession.
		if method == AuthMethodPATAgent {
			for _, f := range []Scope{ScopePRReview, ScopePRMerge, ScopeAdmin} {
				if slices.Contains(eff, f) {
					t.Fatalf("pat_agent obtuvo scope prohibido %s (role=%s tokScopes=%v)", f, role, tokScopes)
				}
			}
		}

		// (b) Ningún PAT excede jamás RoleScopes(rol_vivo) ni sus propios token_scopes.
		if method == AuthMethodPATPersonal || method == AuthMethodPATAgent {
			for _, sc := range eff {
				if !slices.Contains(rScopes, sc) {
					t.Fatalf("PAT excedió RoleScopes(%s): %s", role, sc)
				}
				if !slices.Contains(tokScopes, sc) {
					t.Fatalf("PAT excedió token_scopes=%v: %s", tokScopes, sc)
				}
			}
		}

		// (c) Evaluar invariantes de Authorize.
		err := Authorize(AccessRequest{
			LiveRole:            role,
			Method:              method,
			TokenScopes:         tokScopes,
			RequiredScope:       reqScope,
			RequireHumanSession: requireHuman,
		})

		if requireHuman && method != AuthMethodSession {
			if err == nil {
				t.Fatalf("operación RequireHumanSession autorizó método no-humano %s", method)
			}
			var de *DomainError
			if !errors.As(err, &de) {
				t.Fatalf("error no es *DomainError: %T", err)
			}
			want := ErrCodeHumanSessionRequired
			if method == AuthMethodPATAgent {
				want = ErrCodeAgentActionForbidden
			}
			if de.Code != want {
				t.Fatalf("esperaba %s, obtuve %s", want, de.Code)
			}
		}

		if method == AuthMethodPATAgent && IsAgentForbiddenScope(reqScope) {
			var de *DomainError
			if !errors.As(err, &de) || de.Code != ErrCodeAgentActionForbidden {
				t.Fatalf("pat_agent con reqScope=%s debía retornar AGENT_ACTION_FORBIDDEN, obtuve %v", reqScope, err)
			}
		}

		if err == nil && reqScope != "" && !slices.Contains(eff, reqScope) {
			t.Fatalf("Authorize permitió reqScope=%s fuera de eff=%v", reqScope, eff)
		}
	})
}

func TestRF8_ValidatePATScopesProperties(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		role := genRole().Draw(t, "role")
		kind := rapid.SampledFrom([]TokenKind{TokenKindPersonal, TokenKindAgent}).Draw(t, "kind")
		requested := rapid.SliceOfN(genScope(), 1, 10).Draw(t, "requested")

		validated, err := ValidatePATScopes(role, kind, requested)
		hasForbidden := false
		for _, sc := range requested {
			if IsAgentForbiddenScope(sc) {
				hasForbidden = true
				break
			}
		}

		if kind == TokenKindAgent && hasForbidden {
			var de *DomainError
			if !errors.As(err, &de) || de.Code != ErrCodeAgentActionForbidden {
				t.Fatalf("ValidatePATScopes(agent) con forbidden debía retornar AGENT_ACTION_FORBIDDEN, obtuve %v", err)
			}
			return
		}

		if err == nil {
			rScopes := RoleScopes(role)
			for _, sc := range validated {
				if !slices.Contains(rScopes, sc) {
					t.Fatalf("scope validado %s excede rol %s", sc, role)
				}
				if kind == TokenKindAgent && IsAgentForbiddenScope(sc) {
					t.Fatalf("scope validado %s prohibido para agent", sc)
				}
			}
			// Idempotencia.
			again, err2 := ValidatePATScopes(role, kind, validated)
			if err2 != nil || !slices.Equal(validated, again) {
				t.Fatalf("ValidatePATScopes no es idempotente: %v vs %v (err=%v)", validated, again, err2)
			}
		}
	})
}
