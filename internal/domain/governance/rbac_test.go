package governance

import (
	"errors"
	"slices"
	"testing"
)

func assertDomainCode(t *testing.T, err error, wantCode string) {
	t.Helper()
	if err == nil {
		t.Fatalf("esperaba error %s, obtuve nil", wantCode)
	}
	var de *DomainError
	if !errors.As(err, &de) {
		t.Fatalf("esperaba *DomainError(%s), obtuve %T: %v", wantCode, err, err)
	}
	if de.Code != wantCode {
		t.Fatalf("esperaba código %s, obtuve %s (%s)", wantCode, de.Code, de.Message)
	}
}

func TestRF1_RBACMatrixAndHITL(t *testing.T) {
	t.Run("RF-1: Matriz rol-scopes sigue jerarquia viewer < editor < approver < owner", func(t *testing.T) {
		viewer := RoleScopes(RoleViewer)
		editor := RoleScopes(RoleEditor)
		approver := RoleScopes(RoleApprover)
		owner := RoleScopes(RoleOwner)

		if !slices.Equal(viewer, []Scope{ScopeRepoRead}) {
			t.Fatalf("viewer inesperado: %v", viewer)
		}
		for _, s := range viewer {
			if !slices.Contains(editor, s) {
				t.Fatalf("editor debe contener %s de viewer", s)
			}
		}
		for _, s := range editor {
			if !slices.Contains(approver, s) {
				t.Fatalf("approver debe contener %s de editor", s)
			}
		}
		for _, s := range approver {
			if !slices.Contains(owner, s) {
				t.Fatalf("owner debe contener %s de approver", s)
			}
		}
		if slices.Contains(editor, ScopePRReview) || slices.Contains(editor, ScopePRMerge) || slices.Contains(editor, ScopeAdmin) {
			t.Fatalf("editor no debe incluir review/merge/admin: %v", editor)
		}
		if slices.Contains(approver, ScopeAdmin) {
			t.Fatalf("approver no debe incluir admin: %v", approver)
		}
		if !slices.Contains(owner, ScopeAdmin) {
			t.Fatalf("owner debe incluir admin: %v", owner)
		}
	})

	t.Run("RF-1: Interseccion rol_vivo y scopes refleja degradacion inmediata del rol", func(t *testing.T) {
		tokenScopes := []Scope{ScopeRepoRead, ScopeRepoWrite, ScopeAdmin}
		ownerEff := EffectiveScopes(RoleOwner, AuthMethodPATPersonal, tokenScopes)
		if !slices.Equal(ownerEff, []Scope{ScopeRepoRead, ScopeRepoWrite, ScopeAdmin}) {
			t.Fatalf("owner PAT efectivo inesperado: %v", ownerEff)
		}
		viewerEff := EffectiveScopes(RoleViewer, AuthMethodPATPersonal, tokenScopes)
		if !slices.Equal(viewerEff, []Scope{ScopeRepoRead}) {
			t.Fatalf("viewer PAT degradado debía conservar solo repo:read, obtuve: %v", viewerEff)
		}
	})

	t.Run("RF-1: Techo duro kind=agent bloquea pr:review, pr:merge, admin y RequireHumanSession con AGENT_ACTION_FORBIDDEN", func(t *testing.T) {
		for _, forbidden := range []Scope{ScopePRReview, ScopePRMerge, ScopeAdmin} {
			_, err := ValidatePATScopes(RoleOwner, TokenKindAgent, []Scope{ScopeRepoRead, forbidden})
			assertDomainCode(t, err, ErrCodeAgentActionForbidden)

			err = Authorize(AccessRequest{
				LiveRole:      RoleOwner,
				Method:        AuthMethodPATAgent,
				TokenScopes:   []Scope{ScopeRepoRead, forbidden}, // incluso si llegaran inyectados
				RequiredScope: forbidden,
			})
			assertDomainCode(t, err, ErrCodeAgentActionForbidden)

			eff := EffectiveScopes(RoleOwner, AuthMethodPATAgent, []Scope{ScopeRepoRead, forbidden})
			if slices.Contains(eff, forbidden) {
				t.Fatalf("EffectiveScopes nunca debe exponer %s para pat_agent", forbidden)
			}
		}

		// RequireHumanSession para pat_agent siempre produce AGENT_ACTION_FORBIDDEN.
		err := Authorize(AccessRequest{
			LiveRole:            RoleOwner,
			Method:              AuthMethodPATAgent,
			TokenScopes:         []Scope{ScopeRepoRead},
			RequireHumanSession: true,
		})
		assertDomainCode(t, err, ErrCodeAgentActionForbidden)
	})

	t.Run("RF-1: RequireHumanSession bloquea pat_personal con HUMAN_SESSION_REQUIRED y permite session", func(t *testing.T) {
		err := Authorize(AccessRequest{
			LiveRole:            RoleOwner,
			Method:              AuthMethodPATPersonal,
			TokenScopes:         []Scope{ScopePRMerge, ScopeAdmin},
			RequiredScope:       ScopePRMerge,
			RequireHumanSession: true,
		})
		assertDomainCode(t, err, ErrCodeHumanSessionRequired)

		err = Authorize(AccessRequest{
			LiveRole:            RoleOwner,
			Method:              AuthMethodSession,
			RequiredScope:       ScopePRMerge,
			RequireHumanSession: true,
		})
		if err != nil {
			t.Fatalf("session humana owner debía poder pasar RequireHumanSession: %v", err)
		}
	})

	t.Run("RF-1: Falta de scope sin violar agente ni HITL devuelve FORBIDDEN", func(t *testing.T) {
		err := Authorize(AccessRequest{
			LiveRole:      RoleEditor,
			Method:        AuthMethodSession,
			RequiredScope: ScopeAdmin,
		})
		assertDomainCode(t, err, ErrCodeForbidden)

		err = Authorize(AccessRequest{
			LiveRole:      RoleApprover,
			Method:        AuthMethodPATPersonal,
			TokenScopes:   []Scope{ScopeRepoRead},
			RequiredScope: ScopePRReview,
		})
		assertDomainCode(t, err, ErrCodeForbidden)
	})

	t.Run("RF-1: ValidatePATScopes deduplica en orden canonico y rechaza escalacion o vacios", func(t *testing.T) {
		got, err := ValidatePATScopes(RoleEditor, TokenKindAgent, []Scope{ScopePRDraft, ScopeRepoRead, ScopePRDraft})
		if err != nil {
			t.Fatalf("scopes válidos de agente rechazados: %v", err)
		}
		if !slices.Equal(got, []Scope{ScopeRepoRead, ScopePRDraft}) {
			t.Fatalf("orden canónico/dedup inesperado: %v", got)
		}

		_, err = ValidatePATScopes(RoleEditor, TokenKindPersonal, []Scope{ScopeAdmin})
		assertDomainCode(t, err, ErrCodeForbidden)

		_, err = ValidatePATScopes(RoleEditor, TokenKindPersonal, nil)
		assertDomainCode(t, err, ErrCodeInvalidRequest)
	})

	t.Run("RF-1: Parsers rechazan valores desconocidos", func(t *testing.T) {
		if _, err := ParseRole("superadmin"); err == nil {
			t.Fatal("esperaba error para rol inválido")
		}
		if _, err := ParseScope("repo:delete"); err == nil {
			t.Fatal("esperaba error para scope inválido")
		}
		if _, err := ParseTokenKind("oauth"); err == nil {
			t.Fatal("esperaba error para token kind inválido")
		}
	})
}
