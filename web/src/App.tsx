import { useCallback, useEffect, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import {
  fetchMe,
  listPRs,
  listRepos,
  logout,
  setUnauthorizedHandler,
  type LoginOutputBody,
  type MeOutputBody,
  type PRStatusFilter,
} from "@/lib/api/client";
import { isApiProblemError } from "@/lib/api/errors";
import {
  readUrlSelection,
  writeUrlSelection,
  type UrlSelection,
} from "@/lib/url-state";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { LoginView } from "@/components/LoginView";
import { PRDetailView } from "@/components/PRDetailView";
import { PRListPanel } from "@/components/PRListPanel";
import { TopBar } from "@/components/TopBar";

const SESSION_EXPIRED_NOTICE =
  "Tu sesión ha expirado o fue revocada. Inicia sesión nuevamente para continuar.";

export function App() {
  const queryClient = useQueryClient();

  const [session, setSession] = useState<MeOutputBody | null>(null);
  const [authChecked, setAuthChecked] = useState(false);
  const [sessionNotice, setSessionNotice] = useState<string | null>(null);
  const [loggingOut, setLoggingOut] = useState(false);

  const [urlSel, setUrlSel] = useState<UrlSelection>(() => readUrlSelection());
  const [statusFilter, setStatusFilter] = useState<PRStatusFilter>("open");

  const clearSessionState = useCallback(
    (notice: string | null) => {
      setSession(null);
      setSessionNotice(notice);
      queryClient.clear();
    },
    [queryClient],
  );

  // Registra manejador global para 401 UNAUTHORIZED en peticiones autenticadas.
  useEffect(() => {
    setUnauthorizedHandler(() => {
      clearSessionState(SESSION_EXPIRED_NOTICE);
    });
    return () => {
      setUnauthorizedHandler(null);
    };
  }, [clearSessionState]);

  // Verifica sesión humana al cargar la aplicación.
  useEffect(() => {
    let active = true;
    fetchMe({ suppressUnauthorized: true })
      .then((me) => {
        if (!active) return;
        setSession(me);
        setSessionNotice(null);
      })
      .catch(() => {
        if (!active) return;
        setSession(null);
      })
      .finally(() => {
        if (active) setAuthChecked(true);
      });
    return () => {
      active = false;
    };
  }, []);

  // Sincronización con navegación atrás/adelante del navegador.
  useEffect(() => {
    const onPopState = () => {
      setUrlSel(readUrlSelection());
    };
    window.addEventListener("popstate", onPopState);
    return () => window.removeEventListener("popstate", onPopState);
  }, []);

  const updateSelection = useCallback(
    (next: UrlSelection, mode: "push" | "replace" = "push") => {
      setUrlSel(next);
      writeUrlSelection(next, mode);
    },
    [],
  );

  const memberships = session?.memberships ?? [];
  const validOrg = memberships.find((m) => m.organization_id === urlSel.orgId);
  const selectedOrgId =
    validOrg?.organization_id ?? memberships[0]?.organization_id ?? null;
  const activeRole = memberships.find(
    (m) => m.organization_id === selectedOrgId,
  )?.role;

  // Normaliza ?org= si no había o no pertenecía a las membresías activas.
  useEffect(() => {
    if (!session || !selectedOrgId) return;
    if (urlSel.orgId !== selectedOrgId) {
      updateSelection(
        {
          orgId: selectedOrgId,
          repoId: urlSel.orgId ? null : urlSel.repoId,
          prId: urlSel.orgId ? null : urlSel.prId,
        },
        "replace",
      );
    }
  }, [session, selectedOrgId, urlSel.orgId, urlSel.repoId, urlSel.prId, updateSelection]);

  const reposQuery = useQuery({
    queryKey: ["repos", selectedOrgId],
    queryFn: () => listRepos(selectedOrgId as string),
    enabled: Boolean(session && selectedOrgId),
  });

  const repos = reposQuery.data ?? [];
  const repoFromUrl = urlSel.repoId;
  const selectedRepoId =
    repoFromUrl ?? repos[0]?.id ?? null;

  // Autoselecciona el primer repositorio si no hay ?repo= en URL.
  useEffect(() => {
    if (!session || !selectedOrgId || reposQuery.isLoading) return;
    if (!urlSel.repoId && repos[0]?.id) {
      updateSelection(
        { orgId: selectedOrgId, repoId: repos[0].id, prId: urlSel.prId },
        "replace",
      );
    }
  }, [session, selectedOrgId, reposQuery.isLoading, repos, urlSel.repoId, urlSel.prId, updateSelection]);

  const prsQuery = useQuery({
    queryKey: ["prs", selectedOrgId, selectedRepoId, statusFilter],
    queryFn: () =>
      listPRs(selectedOrgId as string, selectedRepoId as string, statusFilter),
    enabled: Boolean(session && selectedOrgId && selectedRepoId),
  });

  const prs = prsQuery.data ?? [];
  const selectedPRId = urlSel.prId;

  const handleLoginSuccess = (loginRes: LoginOutputBody) => {
    queryClient.clear();
    setSessionNotice(null);
    setSession({
      user_id: loginRes.user_id,
      display_name: loginRes.display_name,
      auth_method: "session",
      memberships: loginRes.memberships,
    });
  };

  const handleLogout = async () => {
    setLoggingOut(true);
    try {
      await logout();
    } catch {
      // Aunque falle el backend, limpiamos estado en memoria del cliente.
    } finally {
      setLoggingOut(false);
      clearSessionState(null);
      updateSelection({ orgId: null, repoId: null, prId: null }, "replace");
    }
  };

  const handleSelectOrg = (nextOrgId: string) => {
    if (nextOrgId === selectedOrgId) return;
    if (selectedOrgId) {
      queryClient.removeQueries({ queryKey: ["repos", selectedOrgId] });
      queryClient.removeQueries({ queryKey: ["prs", selectedOrgId] });
      queryClient.removeQueries({ queryKey: ["pr-detail", selectedOrgId] });
      queryClient.removeQueries({ queryKey: ["pr-diff", selectedOrgId] });
      queryClient.removeQueries({ queryKey: ["branch-doc", selectedOrgId] });
      queryClient.removeQueries({ queryKey: ["parse-preamble", selectedOrgId] });
    }
    updateSelection({ orgId: nextOrgId, repoId: null, prId: null }, "push");
  };

  const handleSelectRepo = (nextRepoId: string) => {
    if (!selectedOrgId) return;
    updateSelection(
      { orgId: selectedOrgId, repoId: nextRepoId || null, prId: null },
      "push",
    );
  };

  const handleSelectPR = (nextPRId: string) => {
    if (!selectedOrgId || !selectedRepoId) return;
    updateSelection(
      { orgId: selectedOrgId, repoId: selectedRepoId, prId: nextPRId },
      "push",
    );
  };

  const handleResetRepoSelection = () => {
    if (!selectedOrgId) return;
    updateSelection(
      { orgId: selectedOrgId, repoId: repos[0]?.id ?? null, prId: null },
      "replace",
    );
  };

  const handleResetPRSelection = () => {
    if (!selectedOrgId) return;
    updateSelection(
      { orgId: selectedOrgId, repoId: selectedRepoId, prId: null },
      "replace",
    );
  };

  if (!authChecked) {
    return (
      <main className="flex min-h-screen items-center justify-center bg-[#FAF8F4] p-6">
        <div className="w-full max-w-md space-y-3" aria-busy="true" aria-label="Verificando sesión">
          <Skeleton className="h-8 w-36" />
          <Skeleton className="h-44 w-full" />
        </div>
      </main>
    );
  }

  if (!session) {
    return (
      <LoginView
        sessionNotice={sessionNotice}
        onSuccess={handleLoginSuccess}
      />
    );
  }

  return (
    <div className="min-h-screen bg-[#FAF8F4] text-[#1E2028]">
      <TopBar
        displayName={session.display_name}
        memberships={memberships}
        selectedOrgId={selectedOrgId}
        activeRole={activeRole}
        repos={repos}
        reposLoading={reposQuery.isLoading}
        selectedRepoId={selectedRepoId}
        loggingOut={loggingOut}
        onSelectOrg={handleSelectOrg}
        onSelectRepo={handleSelectRepo}
        onLogout={() => void handleLogout()}
      />

      <main className="mx-auto max-w-[1440px] px-4 py-5 sm:px-6">
        {!selectedOrgId ? (
          <Alert variant="warning">
            <AlertTitle>Sin organizaciones activas</AlertTitle>
            <AlertDescription>
              Tu usuario no tiene membresías activas en ninguna organización.
            </AlertDescription>
          </Alert>
        ) : reposQuery.isError ? (
          <Alert variant="danger" role="alert">
            <AlertTitle>Error al cargar repositorios</AlertTitle>
            <AlertDescription className="space-y-2">
              <p>
                {isApiProblemError(reposQuery.error)
                  ? reposQuery.error.detail
                  : "No fue posible consultar los repositorios."}
              </p>
              <Button
                variant="outline"
                size="sm"
                onClick={() => void reposQuery.refetch()}
              >
                Reintentar
              </Button>
            </AlertDescription>
          </Alert>
        ) : !selectedRepoId && !reposQuery.isLoading ? (
          <Alert variant="neutral">
            <AlertTitle>Sin repositorios contractuales</AlertTitle>
            <AlertDescription>
              Crea un repositorio desde la CLI (
              <code className="font-mono text-xs">lexdag repo create</code>) o
              siembra el dataset demostrativo con{" "}
              <code className="font-mono text-xs">just seed</code>.
            </AlertDescription>
          </Alert>
        ) : (
          <div className="grid grid-cols-1 gap-5 lg:grid-cols-[320px_minmax(0,1fr)]">
            <PRListPanel
              statusFilter={statusFilter}
              onStatusFilterChange={setStatusFilter}
              prs={prs}
              loading={reposQuery.isLoading || prsQuery.isLoading}
              errorMessage={
                prsQuery.isError
                  ? isApiProblemError(prsQuery.error)
                    ? prsQuery.error.detail
                    : "No fue posible consultar las propuestas de cambio."
                  : null
              }
              errorStatus={
                prsQuery.isError && isApiProblemError(prsQuery.error)
                  ? prsQuery.error.status
                  : undefined
              }
              selectedPRId={selectedPRId}
              onSelectPR={handleSelectPR}
              onResetSelection={
                repos.length > 0 ? handleResetRepoSelection : undefined
              }
            />

            <div className="min-w-0">
              {selectedRepoId && selectedPRId ? (
                <PRDetailView
                  orgId={selectedOrgId}
                  repoId={selectedRepoId}
                  prId={selectedPRId}
                  activeRole={activeRole}
                  onResetPRSelection={handleResetPRSelection}
                />
              ) : (
                <div className="flex min-h-[260px] flex-col items-center justify-center rounded-lg border border-dashed border-[#C8C0B2] bg-white/60 p-8 text-center">
                  <p className="font-serif text-lg text-[#1E2028]">
                    Selecciona una propuesta de cambio para revisar sus compuertas
                  </p>
                  <p className="mt-1 text-sm text-[#545863]">
                    Elige una propuesta del panel izquierdo para inspeccionar el
                    diff estructural, las citas verificables, las verificaciones
                    y emitir decisiones humanas (HITL).
                  </p>
                </div>
              )}
            </div>
          </div>
        )}
      </main>
    </div>
  );
}
