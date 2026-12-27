import { useNavigate } from "@tanstack/react-router";
import { useQuery } from "@tanstack/react-query";
import { listPRs, type PRStatusFilter } from "@/lib/api/client";
import { isApiProblemError } from "@/lib/api/errors";
import { useWorkspace } from "@/lib/workspace-context";
import { PRDetailView } from "@/components/PRDetailView";
import { PRListPanel } from "@/components/PRListPanel";

interface PRWorkspacePageProps {
  orgId: string;
  repoId: string;
  prId?: string;
  statusFilter: PRStatusFilter;
}

export function PRWorkspacePage({
  orgId,
  repoId,
  prId,
  statusFilter,
}: PRWorkspacePageProps) {
  const { session } = useWorkspace();
  const navigate = useNavigate();

  const activeRole = (session.memberships ?? []).find(
    (m) => m.organization_id === orgId,
  )?.role;

  const prsQuery = useQuery({
    queryKey: ["prs", orgId, repoId, statusFilter],
    queryFn: () => listPRs(orgId, repoId, statusFilter),
  });

  const prs = prsQuery.data ?? [];

  const handleStatusFilterChange = (nextStatus: PRStatusFilter) => {
    if (prId) {
      void navigate({
        to: "/orgs/$orgId/repos/$repoId/prs/$prId",
        params: { orgId, repoId, prId },
        search: { status: nextStatus },
      });
    } else {
      void navigate({
        to: "/orgs/$orgId/repos/$repoId/prs",
        params: { orgId, repoId },
        search: { status: nextStatus },
      });
    }
  };

  const handleSelectPR = (nextPRId: string) => {
    void navigate({
      to: "/orgs/$orgId/repos/$repoId/prs/$prId",
      params: { orgId, repoId, prId: nextPRId },
      search: { status: statusFilter },
    });
  };

  const handleResetPRSelection = () => {
    void navigate({
      to: "/orgs/$orgId/repos/$repoId/prs",
      params: { orgId, repoId },
      search: { status: statusFilter },
      replace: true,
    });
  };

  return (
    <main className="mx-auto max-w-[1440px] px-4 py-5 sm:px-6">
      <div className="grid grid-cols-1 gap-5 lg:grid-cols-[320px_minmax(0,1fr)]">
        <PRListPanel
          statusFilter={statusFilter}
          onStatusFilterChange={handleStatusFilterChange}
          prs={prs}
          loading={prsQuery.isLoading}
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
          selectedPRId={prId ?? null}
          onSelectPR={handleSelectPR}
          onResetSelection={handleResetPRSelection}
        />

        <div className="min-w-0">
          {prId ? (
            <PRDetailView
              orgId={orgId}
              repoId={repoId}
              prId={prId}
              activeRole={activeRole}
              onResetPRSelection={handleResetPRSelection}
            />
          ) : (
            <div className="flex min-h-[260px] flex-col items-center justify-center rounded-lg border border-dashed border-[#C8C0B2] bg-white/60 p-8 text-center">
              <p className="font-serif text-lg text-[#1E2028]">
                Selecciona una propuesta de cambio para revisar sus compuertas
              </p>
              <p className="mt-1 text-sm text-[#545863]">
                Elige una propuesta del panel izquierdo para inspeccionar el diff
                estructural, las citas verificables, las verificaciones y emitir
                decisiones humanas (HITL).
              </p>
            </div>
          )}
        </div>
      </div>
    </main>
  );
}
