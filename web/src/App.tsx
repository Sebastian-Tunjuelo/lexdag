import { useCallback, useEffect, useMemo, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { RouterProvider, type RouterHistory } from "@tanstack/react-router";
import {
  fetchMe,
  logout,
  setUnauthorizedHandler,
  type LoginOutputBody,
  type MeOutputBody,
} from "@/lib/api/client";
import { WorkspaceProvider } from "@/lib/workspace-context";
import { Skeleton } from "@/components/ui/skeleton";
import { LoginView } from "@/components/LoginView";
import { createAppRouter } from "@/router";

const SESSION_EXPIRED_NOTICE =
  "Tu sesión ha expirado o fue revocada. Inicia sesión nuevamente para continuar.";

const ORG_SCOPED_QUERY_KEYS = [
  "repos",
  "repo",
  "branches",
  "branch-tree",
  "branch-doc",
  "branch-rules",
  "doc-blame",
  "evidence",
  "commits",
  "dag-commits",
  "commit-detail",
  "commit-verify",
  "prs",
  "pr-detail",
  "pr-diff",
  "parse-preamble",
] as const;

interface AppProps {
  history?: RouterHistory;
}

export function App({ history }: AppProps = {}) {
  const queryClient = useQueryClient();

  const [session, setSession] = useState<MeOutputBody | null>(null);
  const [authChecked, setAuthChecked] = useState(false);
  const [sessionNotice, setSessionNotice] = useState<string | null>(null);
  const [loggingOut, setLoggingOut] = useState(false);

  const router = useMemo(() => createAppRouter(history), [history]);

  const clearSessionState = useCallback(
    (notice: string | null) => {
      setSession(null);
      setSessionNotice(notice);
      queryClient.clear();
    },
    [queryClient],
  );

  // Elimina todas las queries cacheadas de la organización previa para impedir fugas cross-tenant.
  const clearOrgCache = useCallback(
    (prevOrgId: string) => {
      for (const prefix of ORG_SCOPED_QUERY_KEYS) {
        queryClient.removeQueries({ queryKey: [prefix, prevOrgId] });
      }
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

  const handleLogout = useCallback(async () => {
    setLoggingOut(true);
    try {
      await logout();
    } catch {
      // Aunque falle el backend, limpiamos estado en memoria del cliente.
    } finally {
      setLoggingOut(false);
      clearSessionState(null);
    }
  }, [clearSessionState]);

  const workspaceValue = useMemo(
    () =>
      session
        ? {
            session,
            loggingOut,
            onLogout: () => void handleLogout(),
            clearOrgCache,
          }
        : null,
    [session, loggingOut, handleLogout, clearOrgCache],
  );

  if (!authChecked) {
    return (
      <main className="flex min-h-screen items-center justify-center bg-[#FAF8F4] p-6">
        <div
          className="w-full max-w-md space-y-3"
          aria-busy="true"
          aria-label="Verificando sesión"
        >
          <Skeleton className="h-8 w-36" />
          <Skeleton className="h-44 w-full" />
        </div>
      </main>
    );
  }

  if (!session || !workspaceValue) {
    return (
      <LoginView
        sessionNotice={sessionNotice}
        onSuccess={handleLoginSuccess}
      />
    );
  }

  return (
    <WorkspaceProvider value={workspaceValue}>
      <RouterProvider router={router} />
    </WorkspaceProvider>
  );
}
