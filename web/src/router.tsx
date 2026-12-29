import { Suspense, lazy, useEffect } from "react";
import {
  Link,
  Outlet,
  createRootRoute,
  createRoute,
  createRouter,
  useNavigate,
  type RouterHistory,
} from "@tanstack/react-router";
import { useQuery } from "@tanstack/react-query";
import {
  getBranchTree,
  getRepo,
  listRepos,
  type EvidenceKind,
  type PRStatusFilter,
  type SearchMode,
} from "@/lib/api/client";
import { isApiProblemError } from "@/lib/api/errors";
import { useWorkspace } from "@/lib/workspace-context";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { BranchWorkspaceLayout } from "@/components/BranchWorkspaceLayout";
import { TopBar } from "@/components/TopBar";
import { CommitHistoryPage } from "@/pages/CommitHistoryPage";
import { DocumentViewerPage } from "@/pages/DocumentViewerPage";
import { EvidencePage } from "@/pages/EvidencePage";
import { PRWorkspacePage } from "@/pages/PRWorkspacePage";
import { ReposIndexPage } from "@/pages/ReposIndexPage";
import { SearchClausesPage } from "@/pages/SearchClausesPage";

const DagGraphPage = lazy(() =>
  import("@/pages/DagGraphPage").then((m) => ({ default: m.DagGraphPage })),
);
const NewDocumentPage = lazy(() =>
  import("@/pages/NewDocumentPage").then((m) => ({
    default: m.NewDocumentPage,
  })),
);
const PRConflictsPage = lazy(() =>
  import("@/pages/PRConflictsPage").then((m) => ({
    default: m.PRConflictsPage,
  })),
);
const RulesViewerPage = lazy(() =>
  import("@/pages/RulesViewerPage").then((m) => ({
    default: m.RulesViewerPage,
  })),
);

function RouteLoadingFallback({ label }: { label: string }) {
  return (
    <main
      role="status"
      aria-live="polite"
      data-testid="route-loading-fallback"
      className="mx-auto max-w-5xl px-4 py-10 space-y-4"
    >
      <p className="text-sm text-[#5A5349]">{label}</p>
      <Skeleton className="h-8 w-64" />
      <Skeleton className="h-64 w-full" />
    </main>
  );
}

function cleanString(value: unknown): string | undefined {
  if (typeof value !== "string") return undefined;
  const trimmed = value.trim();
  return trimmed.length > 0 ? trimmed : undefined;
}

function cleanBoolean(value: unknown): boolean | undefined {
  if (value === true || value === "true" || value === "1") return true;
  return undefined;
}

function cleanPanel(value: unknown): "reader" | "blame" | "edit" | undefined {
  if (value === "blame" || value === "reader" || value === "edit") return value;
  return undefined;
}

function cleanRulesMode(value: unknown): "view" | "edit" | undefined {
  if (value === "view" || value === "edit") return value;
  return undefined;
}

function cleanEvidenceKind(value: unknown): EvidenceKind | undefined {
  if (
    value === "clause_ref" ||
    value === "attachment" ||
    value === "external_url"
  ) {
    return value;
  }
  return undefined;
}

function cleanPRStatus(value: unknown): PRStatusFilter | undefined {
  if (
    value === "open" ||
    value === "merged" ||
    value === "closed" ||
    value === "all"
  ) {
    return value;
  }
  return undefined;
}

function cleanSearchMode(value: unknown): SearchMode | undefined {
  if (value === "hybrid" || value === "fts" || value === "vector") return value;
  return undefined;
}

function RootShell() {
  return (
    <div className="min-h-screen bg-[#FAF8F4] text-[#1E2028]">
      <TopBar />
      <Outlet />
    </div>
  );
}

function NotFoundView() {
  const { session } = useWorkspace();
  const firstOrgId = session.memberships?.[0]?.organization_id;

  return (
    <main className="mx-auto max-w-xl px-4 py-16">
      <Alert variant="warning">
        <AlertTitle>Página no encontrada (404)</AlertTitle>
        <AlertDescription className="space-y-3">
          <p>
            La ruta solicitada no existe o no está disponible en este espacio de
            trabajo.
          </p>
          {firstOrgId ? (
            <Button asChild variant="outline" size="sm">
              <Link to="/orgs/$orgId/repos" params={{ orgId: firstOrgId }}>
                Volver al espacio de trabajo
              </Link>
            </Button>
          ) : (
            <Button asChild variant="outline" size="sm">
              <Link to="/">Volver al espacio de trabajo</Link>
            </Button>
          )}
        </AlertDescription>
      </Alert>
    </main>
  );
}

function RootIndexRedirect() {
  const { session } = useWorkspace();
  const navigate = useNavigate();
  const search = indexRoute.useSearch();

  const memberships = session.memberships ?? [];
  const legacyOrg = search.org;
  const legacyRepo = search.repo;
  const legacyPR = search.pr;

  const hasLegacyOrg = Boolean(legacyOrg);
  const firstOrgId = memberships[0]?.organization_id ?? null;

  const reposQuery = useQuery({
    queryKey: ["repos", firstOrgId, false],
    queryFn: () => listRepos(firstOrgId as string, false),
    enabled: !hasLegacyOrg && Boolean(firstOrgId),
  });

  useEffect(() => {
    // Redirección compatible de URLs heredadas de SPEC-12 (/?org=&repo=&pr=).
    if (legacyOrg && legacyRepo && legacyPR) {
      void navigate({
        to: "/orgs/$orgId/repos/$repoId/prs/$prId",
        params: { orgId: legacyOrg, repoId: legacyRepo, prId: legacyPR },
        search: {},
        replace: true,
      });
      return;
    }
    if (legacyOrg && legacyRepo) {
      void navigate({
        to: "/orgs/$orgId/repos/$repoId/prs",
        params: { orgId: legacyOrg, repoId: legacyRepo },
        search: {},
        replace: true,
      });
      return;
    }
    if (legacyOrg) {
      void navigate({
        to: "/orgs/$orgId/repos",
        params: { orgId: legacyOrg },
        search: {},
        replace: true,
      });
      return;
    }

    if (!firstOrgId) return;
    if (reposQuery.isLoading) return;

    const firstRepo = reposQuery.data?.[0];
    if (firstRepo) {
      void navigate({
        to: "/orgs/$orgId/repos/$repoId/branches/$branch/docs",
        params: {
          orgId: firstOrgId,
          repoId: firstRepo.id,
          branch: firstRepo.default_branch || "main",
        },
        replace: true,
      });
    } else {
      void navigate({
        to: "/orgs/$orgId/repos",
        params: { orgId: firstOrgId },
        search: {},
        replace: true,
      });
    }
  }, [
    legacyOrg,
    legacyRepo,
    legacyPR,
    firstOrgId,
    reposQuery.isLoading,
    reposQuery.data,
    navigate,
  ]);

  if (!hasLegacyOrg && !firstOrgId) {
    return (
      <main className="mx-auto max-w-[1440px] px-4 py-6 sm:px-6">
        <Alert variant="warning">
          <AlertTitle>Sin organizaciones activas</AlertTitle>
          <AlertDescription>
            Tu usuario no tiene membresías activas en ninguna organización.
          </AlertDescription>
        </Alert>
      </main>
    );
  }

  return (
    <main className="mx-auto max-w-[1440px] px-4 py-6 sm:px-6">
      <div className="space-y-3" aria-busy="true" aria-label="Redirigiendo al espacio de trabajo">
        <Skeleton className="h-8 w-52" />
        <Skeleton className="h-40 w-full" />
      </div>
    </main>
  );
}

function RepoIndexRedirect() {
  const { orgId, repoId } = repoIndexRoute.useParams();
  const navigate = useNavigate();

  const repoQuery = useQuery({
    queryKey: ["repo", orgId, repoId],
    queryFn: () => getRepo(orgId, repoId),
  });

  useEffect(() => {
    if (!repoQuery.data) return;
    void navigate({
      to: "/orgs/$orgId/repos/$repoId/branches/$branch/docs",
      params: {
        orgId,
        repoId,
        branch: repoQuery.data.default_branch || "main",
      },
      replace: true,
    });
  }, [orgId, repoId, repoQuery.data, navigate]);

  if (repoQuery.isError) {
    return (
      <main className="mx-auto max-w-[1440px] px-4 py-6 sm:px-6">
        <Alert variant="danger" role="alert">
          <AlertTitle>Repositorio no encontrado</AlertTitle>
          <AlertDescription className="space-y-3">
            <p>
              {isApiProblemError(repoQuery.error)
                ? repoQuery.error.detail
                : "No fue posible consultar el repositorio."}
            </p>
            <Button asChild variant="outline" size="sm">
              <Link to="/orgs/$orgId/repos" params={{ orgId }} search={{}}>
                Volver a repositorios
              </Link>
            </Button>
          </AlertDescription>
        </Alert>
      </main>
    );
  }

  return (
    <main className="mx-auto max-w-[1440px] px-4 py-6 sm:px-6">
      <Skeleton className="h-44 w-full" aria-busy="true" />
    </main>
  );
}

function BranchDocsIndexView() {
  const { orgId, repoId, branch } = branchDocsIndexRoute.useParams();
  const navigate = useNavigate();

  const treeQuery = useQuery({
    queryKey: ["branch-tree", orgId, repoId, branch],
    queryFn: () => getBranchTree(orgId, repoId, branch),
  });

  const firstDocKey = treeQuery.data?.documents?.[0]?.doc_key;

  useEffect(() => {
    if (!firstDocKey) return;
    void navigate({
      to: "/orgs/$orgId/repos/$repoId/branches/$branch/docs/$docKey",
      params: { orgId, repoId, branch, docKey: firstDocKey },
      search: {},
      replace: true,
    });
  }, [orgId, repoId, branch, firstDocKey, navigate]);

  return (
    <BranchWorkspaceLayout
      orgId={orgId}
      repoId={repoId}
      branch={branch}
      activeSection="docs"
    >
      {treeQuery.isLoading || firstDocKey ? (
        <div className="space-y-3" aria-busy="true" aria-label="Cargando documentos">
          <Skeleton className="h-10 w-64" />
          <Skeleton className="h-56 w-full" />
        </div>
      ) : treeQuery.isError ? (
        <Alert variant="danger" role="alert">
          <AlertTitle>No se pudo cargar el árbol documental</AlertTitle>
          <AlertDescription>
            {isApiProblemError(treeQuery.error)
              ? treeQuery.error.detail
              : "Error al consultar el manifiesto de la rama."}
          </AlertDescription>
        </Alert>
      ) : (
        <Alert variant="neutral">
          <AlertTitle>Rama sin documentos</AlertTitle>
          <AlertDescription>
            La rama <code className="font-mono text-xs">{branch}</code> todavía
            no contiene documentos contractuales en su HEAD vigente.
          </AlertDescription>
        </Alert>
      )}
    </BranchWorkspaceLayout>
  );
}

const rootRoute = createRootRoute({
  component: RootShell,
  notFoundComponent: NotFoundView,
});

const indexRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/",
  validateSearch: (
    search: Record<string, unknown>,
  ): { org?: string; repo?: string; pr?: string } => ({
    org: cleanString(search.org),
    repo: cleanString(search.repo),
    pr: cleanString(search.pr),
  }),
  component: RootIndexRedirect,
});

const reposIndexRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/orgs/$orgId/repos",
  validateSearch: (search: Record<string, unknown>): { archived?: boolean } => ({
    archived: cleanBoolean(search.archived),
  }),
  component: function ReposIndexRouteComponent() {
    const { orgId } = reposIndexRoute.useParams();
    const { archived } = reposIndexRoute.useSearch();
    return <ReposIndexPage orgId={orgId} includeArchived={Boolean(archived)} />;
  },
});

const repoIndexRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/orgs/$orgId/repos/$repoId",
  component: RepoIndexRedirect,
});

const branchDocsIndexRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/orgs/$orgId/repos/$repoId/branches/$branch/docs",
  component: BranchDocsIndexView,
});

const newDocumentRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/orgs/$orgId/repos/$repoId/branches/$branch/docs/new",
  component: function NewDocumentRouteComponent() {
    const { orgId, repoId, branch } = newDocumentRoute.useParams();
    return (
      <Suspense fallback={<RouteLoadingFallback label="Cargando editor…" />}>
        <NewDocumentPage orgId={orgId} repoId={repoId} branch={branch} />
      </Suspense>
    );
  },
});

const docViewerRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/orgs/$orgId/repos/$repoId/branches/$branch/docs/$docKey",
  validateSearch: (
    search: Record<string, unknown>,
  ): { clause?: string; panel?: "reader" | "blame" | "edit" } => ({
    clause: cleanString(search.clause),
    panel: cleanPanel(search.panel),
  }),
  component: function DocViewerRouteComponent() {
    const { orgId, repoId, branch, docKey } = docViewerRoute.useParams();
    const { clause, panel } = docViewerRoute.useSearch();
    return (
      <DocumentViewerPage
        orgId={orgId}
        repoId={repoId}
        branch={branch}
        docKey={docKey}
        clauseId={clause}
        panel={panel ?? "reader"}
      />
    );
  },
});

const rulesViewerRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/orgs/$orgId/repos/$repoId/branches/$branch/rules",
  validateSearch: (
    search: Record<string, unknown>,
  ): { mode?: "view" | "edit" } => ({
    mode: cleanRulesMode(search.mode),
  }),
  component: function RulesViewerRouteComponent() {
    const { orgId, repoId, branch } = rulesViewerRoute.useParams();
    const { mode } = rulesViewerRoute.useSearch();
    return (
      <Suspense fallback={<RouteLoadingFallback label="Cargando reglas…" />}>
        <RulesViewerPage
          orgId={orgId}
          repoId={repoId}
          branch={branch}
          mode={mode ?? "view"}
        />
      </Suspense>
    );
  },
});

const evidenceRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/orgs/$orgId/repos/$repoId/evidence",
  validateSearch: (
    search: Record<string, unknown>,
  ): { kind?: EvidenceKind } => ({
    kind: cleanEvidenceKind(search.kind),
  }),
  component: function EvidenceRouteComponent() {
    const { orgId, repoId } = evidenceRoute.useParams();
    const { kind } = evidenceRoute.useSearch();
    return <EvidencePage orgId={orgId} repoId={repoId} kindFilter={kind} />;
  },
});

const historyRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/orgs/$orgId/repos/$repoId/branches/$branch/history",
  validateSearch: (search: Record<string, unknown>): { commit?: string } => ({
    commit: cleanString(search.commit),
  }),
  component: function HistoryRouteComponent() {
    const { orgId, repoId, branch } = historyRoute.useParams();
    const { commit } = historyRoute.useSearch();
    return (
      <CommitHistoryPage
        orgId={orgId}
        repoId={repoId}
        branch={branch}
        selectedCommitHash={commit}
      />
    );
  },
});

const graphRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/orgs/$orgId/repos/$repoId/graph",
  validateSearch: (
    search: Record<string, unknown>,
  ): { branch?: string; commit?: string } => ({
    branch: cleanString(search.branch),
    commit: cleanString(search.commit),
  }),
  component: function GraphRouteComponent() {
    const { orgId, repoId } = graphRoute.useParams();
    const { branch, commit } = graphRoute.useSearch();
    return (
      <Suspense
        fallback={<RouteLoadingFallback label="Cargando grafo Merkle DAG…" />}
      >
        <DagGraphPage
          orgId={orgId}
          repoId={repoId}
          branch={branch}
          selectedCommitHash={commit}
        />
      </Suspense>
    );
  },
});

const searchRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/orgs/$orgId/repos/$repoId/branches/$branch/search",
  validateSearch: (search: Record<string, unknown>): { mode?: SearchMode } => ({
    mode: cleanSearchMode(search.mode),
  }),
  component: function SearchRouteComponent() {
    const { orgId, repoId, branch } = searchRoute.useParams();
    const { mode } = searchRoute.useSearch();
    return (
      <SearchClausesPage
        orgId={orgId}
        repoId={repoId}
        branch={branch}
        initialMode={mode ?? "hybrid"}
      />
    );
  },
});

const prsIndexRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/orgs/$orgId/repos/$repoId/prs",
  validateSearch: (
    search: Record<string, unknown>,
  ): { status?: PRStatusFilter; newFrom?: string } => ({
    status: cleanPRStatus(search.status),
    newFrom: cleanString(search.newFrom),
  }),
  component: function PRsIndexRouteComponent() {
    const { orgId, repoId } = prsIndexRoute.useParams();
    const { status, newFrom } = prsIndexRoute.useSearch();
    return (
      <PRWorkspacePage
        orgId={orgId}
        repoId={repoId}
        statusFilter={status ?? "open"}
        newFromBranch={newFrom}
      />
    );
  },
});

const prDetailRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/orgs/$orgId/repos/$repoId/prs/$prId",
  validateSearch: (
    search: Record<string, unknown>,
  ): { status?: PRStatusFilter; resolved?: string } => ({
    status: cleanPRStatus(search.status),
    resolved: cleanString(search.resolved),
  }),
  component: function PRDetailRouteComponent() {
    const { orgId, repoId, prId } = prDetailRoute.useParams();
    const { status, resolved } = prDetailRoute.useSearch();
    return (
      <PRWorkspacePage
        orgId={orgId}
        repoId={repoId}
        prId={prId}
        statusFilter={status ?? "open"}
        resolvedNotice={resolved === "1"}
      />
    );
  },
});

const prConflictsRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/orgs/$orgId/repos/$repoId/prs/$prId/conflicts",
  component: function PRConflictsRouteComponent() {
    const { orgId, repoId, prId } = prConflictsRoute.useParams();
    return (
      <Suspense
        fallback={
          <RouteLoadingFallback label="Cargando resolución de conflictos…" />
        }
      >
        <PRConflictsPage
          key={`${orgId}:${repoId}:${prId}`}
          orgId={orgId}
          repoId={repoId}
          prId={prId}
        />
      </Suspense>
    );
  },
});

export const routeTree = rootRoute.addChildren([
  indexRoute,
  reposIndexRoute,
  repoIndexRoute,
  branchDocsIndexRoute,
  newDocumentRoute,
  docViewerRoute,
  rulesViewerRoute,
  evidenceRoute,
  historyRoute,
  graphRoute,
  searchRoute,
  prsIndexRoute,
  prDetailRoute,
  prConflictsRoute,
]);

export function createAppRouter(history?: RouterHistory) {
  return createRouter({
    routeTree,
    history,
    defaultPreload: false,
  });
}

export type AppRouter = ReturnType<typeof createAppRouter>;

declare module "@tanstack/react-router" {
  interface Register {
    router: AppRouter;
  }
}
