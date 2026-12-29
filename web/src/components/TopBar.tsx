import { Link, useLocation, useNavigate } from "@tanstack/react-router";
import { useQuery } from "@tanstack/react-query";
import {
  Building2,
  FileCheck2,
  FileText,
  FolderGit2,
  GitPullRequest,
  History,
  LogOut,
  Network,
  Search,
  ShieldCheck,
} from "lucide-react";
import { getRepo, listRepos } from "@/lib/api/client";
import { useWorkspace } from "@/lib/workspace-context";
import { cn, roleLabel } from "@/lib/utils";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";

function parseActiveRouteContext(pathname: string): {
  orgId: string | null;
  repoId: string | null;
  branch: string | null;
  section: "docs" | "prs" | "evidence" | "history" | "graph" | "search" | "repos" | null;
} {
  const orgMatch = pathname.match(/^\/orgs\/([^/]+)/);
  const orgId = orgMatch?.[1] ? decodeURIComponent(orgMatch[1]) : null;
  const repoMatch = pathname.match(/^\/orgs\/[^/]+\/repos\/([^/]+)/);
  const repoId = repoMatch?.[1] ? decodeURIComponent(repoMatch[1]) : null;
  const branchMatch = pathname.match(
    /^\/orgs\/[^/]+\/repos\/[^/]+\/branches\/([^/]+)/,
  );
  const branch = branchMatch?.[1] ? decodeURIComponent(branchMatch[1]) : null;

  let section: "docs" | "prs" | "evidence" | "history" | "graph" | "search" | "repos" | null = null;
  if (/\/branches\/[^/]+\/(docs|rules)(\/|$)/.test(pathname)) {
    section = "docs";
  } else if (/\/prs(\/|$)/.test(pathname)) {
    section = "prs";
  } else if (/\/evidence(\/|$)/.test(pathname)) {
    section = "evidence";
  } else if (/\/graph(\/|$)/.test(pathname)) {
    section = "graph";
  } else if (/\/branches\/[^/]+\/history(\/|$)/.test(pathname)) {
    section = "history";
  } else if (/\/branches\/[^/]+\/search(\/|$)/.test(pathname)) {
    section = "search";
  } else if (/^\/orgs\/[^/]+\/repos\/?$/.test(pathname)) {
    section = "repos";
  }

  return { orgId, repoId, branch, section };
}

export function TopBar() {
  const { session, loggingOut, onLogout, clearOrgCache } = useWorkspace();
  const location = useLocation();
  const navigate = useNavigate();

  const ctx = parseActiveRouteContext(location.pathname);
  const memberships = session.memberships ?? [];
  const selectedOrgId =
    memberships.find((m) => m.organization_id === ctx.orgId)?.organization_id ??
    memberships[0]?.organization_id ??
    null;
  const activeMembership = memberships.find(
    (m) => m.organization_id === selectedOrgId,
  );
  const activeRole = activeMembership?.role;

  const reposQuery = useQuery({
    queryKey: ["repos", selectedOrgId, false],
    queryFn: () => listRepos(selectedOrgId as string, false),
    enabled: Boolean(selectedOrgId),
  });

  const repos = reposQuery.data ?? [];
  const selectedRepoId = ctx.repoId;
  const listedRepo = repos.find((r) => r.id === selectedRepoId) ?? null;

  const missingRepoQuery = useQuery({
    queryKey: ["repo", selectedOrgId, selectedRepoId],
    queryFn: () => getRepo(selectedOrgId as string, selectedRepoId as string),
    enabled:
      Boolean(selectedOrgId && selectedRepoId) &&
      !reposQuery.isLoading &&
      !listedRepo,
  });

  const activeRepo = listedRepo ?? missingRepoQuery.data ?? null;
  const activeBranch = ctx.branch ?? activeRepo?.default_branch ?? "main";

  const handleSelectOrg = (nextOrgId: string) => {
    if (!nextOrgId || nextOrgId === selectedOrgId) return;
    if (selectedOrgId) {
      clearOrgCache(selectedOrgId);
    }
    void navigate({
      to: "/orgs/$orgId/repos",
      params: { orgId: nextOrgId },
      search: {},
    });
  };

  const handleSelectRepo = (nextRepoId: string) => {
    if (!selectedOrgId) return;
    if (!nextRepoId) {
      void navigate({
        to: "/orgs/$orgId/repos",
        params: { orgId: selectedOrgId },
        search: {},
      });
      return;
    }
    const targetRepo = repos.find((r) => r.id === nextRepoId);
    const targetBranch = targetRepo?.default_branch ?? "main";
    if (ctx.section === "prs") {
      void navigate({
        to: "/orgs/$orgId/repos/$repoId/prs",
        params: { orgId: selectedOrgId, repoId: nextRepoId },
        search: {},
      });
    } else if (ctx.section === "evidence") {
      void navigate({
        to: "/orgs/$orgId/repos/$repoId/evidence",
        params: { orgId: selectedOrgId, repoId: nextRepoId },
        search: {},
      });
    } else if (ctx.section === "graph") {
      void navigate({
        to: "/orgs/$orgId/repos/$repoId/graph",
        params: { orgId: selectedOrgId, repoId: nextRepoId },
        search: {},
      });
    } else if (ctx.section === "history") {
      void navigate({
        to: "/orgs/$orgId/repos/$repoId/branches/$branch/history",
        params: {
          orgId: selectedOrgId,
          repoId: nextRepoId,
          branch: targetBranch,
        },
        search: {},
      });
    } else if (ctx.section === "search") {
      void navigate({
        to: "/orgs/$orgId/repos/$repoId/branches/$branch/search",
        params: {
          orgId: selectedOrgId,
          repoId: nextRepoId,
          branch: targetBranch,
        },
        search: {},
      });
    } else {
      void navigate({
        to: "/orgs/$orgId/repos/$repoId/branches/$branch/docs",
        params: {
          orgId: selectedOrgId,
          repoId: nextRepoId,
          branch: targetBranch,
        },
      });
    }
  };

  const navItemClass = (active: boolean) =>
    cn(
      "inline-flex items-center gap-1.5 rounded-md px-2.5 py-1.5 text-sm font-medium transition-colors whitespace-nowrap focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-[#1E3A5F]",
      active
        ? "bg-[#1E3A5F] text-white"
        : "text-[#545863] hover:bg-[#EFEAE0] hover:text-[#1E2028]",
    );

  return (
    <header data-testid="top-bar" className="sticky top-0 z-30 border-b border-[#C8C0B2] bg-[#FAF8F4]/95 backdrop-blur-sm">
      <div className="mx-auto flex max-w-[1440px] flex-wrap items-center justify-between gap-3 px-4 py-2.5 sm:px-6">
        <div className="flex flex-wrap items-center gap-3">
          {selectedOrgId ? (
            <Link
              to="/orgs/$orgId/repos"
              params={{ orgId: selectedOrgId }}
              className="flex items-center gap-2 pr-2 rounded-md focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-[#1E3A5F]"
            >
              <span className="inline-flex h-8 w-8 items-center justify-center rounded-md border border-[#C8C0B2] bg-[#F3EFE7] text-[#1E3A5F]">
                <ShieldCheck className="h-4 w-4" aria-hidden="true" />
              </span>
              <span className="font-serif text-xl font-semibold tracking-tight text-[#1E2028]">
                lexdag
              </span>
            </Link>
          ) : (
            <Link
              to="/"
              className="flex items-center gap-2 pr-2 rounded-md focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-[#1E3A5F]"
            >
              <span className="inline-flex h-8 w-8 items-center justify-center rounded-md border border-[#C8C0B2] bg-[#F3EFE7] text-[#1E3A5F]">
                <ShieldCheck className="h-4 w-4" aria-hidden="true" />
              </span>
              <span className="font-serif text-xl font-semibold tracking-tight text-[#1E2028]">
                lexdag
              </span>
            </Link>
          )}

          <div className="flex items-center gap-1.5">
            <Building2
              className="h-4 w-4 shrink-0 text-[#545863]"
              aria-hidden="true"
            />
            {memberships.length > 1 ? (
              <>
                <label className="sr-only" htmlFor="org-selector">
                  Organización activa
                </label>
                <select
                  id="org-selector"
                  data-testid="org-selector"
                  value={selectedOrgId ?? ""}
                  onChange={(e) => handleSelectOrg(e.target.value)}
                  className="h-8 min-w-0 max-w-[220px] truncate whitespace-nowrap rounded-md border border-[#8F8677] bg-white px-2.5 py-0 text-sm leading-normal text-[#1E2028] focus-visible:outline-2 focus-visible:outline-[#1E3A5F]"
                >
                  {memberships.map((m) => (
                    <option key={m.organization_id} value={m.organization_id}>
                      {m.org_name}
                    </option>
                  ))}
                </select>
              </>
            ) : (
              <span className="text-sm font-medium text-[#1E2028]">
                {activeMembership?.org_name ?? "Sin organización"}
              </span>
            )}
            {activeRole ? (
              <Badge variant="info" data-testid="active-role-badge">
                {roleLabel(activeRole)}
              </Badge>
            ) : null}
          </div>

          <div className="flex items-center gap-1.5">
            <FolderGit2
              className="h-4 w-4 shrink-0 text-[#545863]"
              aria-hidden="true"
            />
            <label className="sr-only" htmlFor="repo-selector">
              Repositorio contractual
            </label>
            <select
              id="repo-selector"
              data-testid="repo-selector"
              value={selectedRepoId ?? ""}
              onChange={(e) => handleSelectRepo(e.target.value)}
              disabled={reposQuery.isLoading || repos.length === 0}
              className="h-8 min-w-0 max-w-[220px] truncate whitespace-nowrap rounded-md border border-[#8F8677] bg-white px-2.5 py-0 text-sm leading-normal text-[#1E2028] disabled:bg-[#F3EFE7] disabled:opacity-60 focus-visible:outline-2 focus-visible:outline-[#1E3A5F]"
            >
              {reposQuery.isLoading ? (
                <option value="">Cargando repositorios…</option>
              ) : repos.length === 0 ? (
                <option value="">Sin repositorios</option>
              ) : (
                <>
                  {!selectedRepoId ? (
                    <option value="">Todos los repositorios</option>
                  ) : null}
                  {selectedRepoId && !listedRepo && activeRepo ? (
                    <option value={activeRepo.id}>
                      {activeRepo.name}
                      {activeRepo.archived_at ? " (Archivado)" : ""}
                    </option>
                  ) : null}
                  {repos.map((r) => (
                    <option key={r.id} value={r.id}>
                      {r.name}
                    </option>
                  ))}
                </>
              )}
            </select>
          </div>
        </div>

        {selectedOrgId && selectedRepoId ? (
          <nav
            aria-label="Navegación principal del repositorio"
            className="flex flex-wrap items-center gap-1"
          >
            <Link
              data-testid="nav-docs"
              to="/orgs/$orgId/repos/$repoId/branches/$branch/docs"
              params={{
                orgId: selectedOrgId,
                repoId: selectedRepoId,
                branch: activeBranch,
              }}
              aria-current={ctx.section === "docs" ? "page" : undefined}
              className={navItemClass(ctx.section === "docs")}
            >
              <FileText className="h-3.5 w-3.5" aria-hidden="true" />
              Documentos
            </Link>
            <Link
              data-testid="nav-prs"
              to="/orgs/$orgId/repos/$repoId/prs"
              params={{ orgId: selectedOrgId, repoId: selectedRepoId }}
              search={{}}
              aria-current={ctx.section === "prs" ? "page" : undefined}
              className={navItemClass(ctx.section === "prs")}
            >
              <GitPullRequest className="h-3.5 w-3.5" aria-hidden="true" />
              Propuestas (PRs)
            </Link>
            <Link
              data-testid="nav-evidence"
              to="/orgs/$orgId/repos/$repoId/evidence"
              params={{ orgId: selectedOrgId, repoId: selectedRepoId }}
              search={{}}
              aria-current={ctx.section === "evidence" ? "page" : undefined}
              className={navItemClass(ctx.section === "evidence")}
            >
              <FileCheck2 className="h-3.5 w-3.5" aria-hidden="true" />
              Evidencias
            </Link>
            <Link
              data-testid="nav-history"
              to="/orgs/$orgId/repos/$repoId/branches/$branch/history"
              params={{
                orgId: selectedOrgId,
                repoId: selectedRepoId,
                branch: activeBranch,
              }}
              search={{}}
              aria-current={ctx.section === "history" ? "page" : undefined}
              className={navItemClass(ctx.section === "history")}
            >
              <History className="h-3.5 w-3.5" aria-hidden="true" />
              Historial
            </Link>
            <Link
              data-testid="nav-graph"
              to="/orgs/$orgId/repos/$repoId/graph"
              params={{
                orgId: selectedOrgId,
                repoId: selectedRepoId,
              }}
              search={{}}
              aria-current={ctx.section === "graph" ? "page" : undefined}
              className={navItemClass(ctx.section === "graph")}
            >
              <Network className="h-3.5 w-3.5" aria-hidden="true" />
              Grafo DAG
            </Link>
            <Link
              data-testid="nav-search"
              to="/orgs/$orgId/repos/$repoId/branches/$branch/search"
              params={{
                orgId: selectedOrgId,
                repoId: selectedRepoId,
                branch: activeBranch,
              }}
              search={{}}
              aria-current={ctx.section === "search" ? "page" : undefined}
              className={navItemClass(ctx.section === "search")}
            >
              <Search className="h-3.5 w-3.5" aria-hidden="true" />
              Buscar
            </Link>
          </nav>
        ) : null}

        <div className="flex items-center gap-3">
          <span
            className="text-sm text-[#545863]"
            data-testid="user-display-name"
          >
            {session.display_name}
          </span>
          <Button
            data-testid="logout-button"
            variant="outline"
            size="sm"
            onClick={onLogout}
            disabled={loggingOut}
          >
            <LogOut className="h-3.5 w-3.5" aria-hidden="true" />
            {loggingOut ? "Cerrando…" : "Cerrar sesión"}
          </Button>
        </div>
      </div>
    </header>
  );
}
