import { GitPullRequest } from "lucide-react";
import type { PRStatusFilter, PRSummary } from "@/lib/api/client";
import { cn, formatDateTime, prStatusLabel, shortHash } from "@/lib/utils";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";

const FILTERS: { value: PRStatusFilter; label: string }[] = [
  { value: "open", label: "Abiertas" },
  { value: "merged", label: "Fusionadas" },
  { value: "closed", label: "Cerradas" },
  { value: "all", label: "Todas" },
];

interface PRListPanelProps {
  statusFilter: PRStatusFilter;
  onStatusFilterChange: (next: PRStatusFilter) => void;
  prs: PRSummary[];
  loading: boolean;
  errorMessage: string | null;
  errorStatus?: number;
  selectedPRId: string | null;
  onSelectPR: (prId: string) => void;
  onResetSelection?: () => void;
}

function statusBadgeVariant(status: string) {
  switch (status) {
    case "open":
      return "info" as const;
    case "merged":
      return "success" as const;
    case "closed":
      return "neutral" as const;
    default:
      return "neutral" as const;
  }
}

export function PRListPanel({
  statusFilter,
  onStatusFilterChange,
  prs,
  loading,
  errorMessage,
  errorStatus,
  selectedPRId,
  onSelectPR,
  onResetSelection,
}: PRListPanelProps) {
  return (
    <aside
      data-testid="pr-list-panel"
      aria-label="Listado de propuestas de cambio"
      className="flex flex-col gap-3 rounded-lg border border-[#C8C0B2] bg-[#F3EFE7]/65 p-3"
    >
      <div className="flex items-center justify-between gap-2 px-1">
        <h2 className="flex items-center gap-1.5 text-sm font-semibold text-[#1E2028]">
          <GitPullRequest
            className="h-4 w-4 text-[#1E3A5F]"
            aria-hidden="true"
          />
          Propuestas de cambio
        </h2>
        <span className="text-xs text-[#545863]">{prs.length}</span>
      </div>

      <div
        role="tablist"
        aria-label="Filtrar propuestas por estado"
        className="grid grid-cols-2 gap-1 rounded-md border border-[#C8C0B2] bg-[#FAF8F4] p-1 sm:grid-cols-4 lg:grid-cols-2"
      >
        {FILTERS.map((f) => {
          const active = statusFilter === f.value;
          return (
            <button
              key={f.value}
              type="button"
              role="tab"
              aria-selected={active}
              onClick={() => onStatusFilterChange(f.value)}
              className={cn(
                "rounded-sm px-2 py-1 text-xs font-medium transition-colors cursor-pointer",
                active
                  ? "bg-[#1E3A5F] text-white"
                  : "text-[#545863] hover:bg-[#EFEAE0] hover:text-[#1E2028]",
              )}
            >
              {f.label}
            </button>
          );
        })}
      </div>

      {loading ? (
        <div className="space-y-2" aria-busy="true" aria-label="Cargando propuestas">
          <Skeleton className="h-20 w-full" />
          <Skeleton className="h-20 w-full" />
          <Skeleton className="h-20 w-full" />
        </div>
      ) : errorMessage ? (
        <Alert variant="danger" role="alert">
          <AlertTitle>
            {errorStatus === 404
              ? "Repositorio no encontrado"
              : "Error al cargar propuestas"}
          </AlertTitle>
          <AlertDescription className="space-y-2">
            <p>{errorMessage}</p>
            {onResetSelection ? (
              <Button variant="outline" size="sm" onClick={onResetSelection}>
                Volver al listado válido
              </Button>
            ) : null}
          </AlertDescription>
        </Alert>
      ) : prs.length === 0 ? (
        <div className="rounded-md border border-dashed border-[#C8C0B2] bg-[#FAF8F4] px-3 py-6 text-center text-sm text-[#545863]">
          No hay propuestas en estado{" "}
          <strong>
            {FILTERS.find((f) => f.value === statusFilter)?.label.toLowerCase()}
          </strong>
          .
        </div>
      ) : (
        <ul className="space-y-2" role="list">
          {prs.map((pr) => {
            const selected = pr.id === selectedPRId;
            return (
              <li key={pr.id}>
                <button
                  type="button"
                  onClick={() => onSelectPR(pr.id)}
                  aria-current={selected ? "true" : undefined}
                  className={cn(
                    "w-full rounded-md border p-3 text-left transition-colors cursor-pointer",
                    selected
                      ? "border-[#1E3A5F] bg-white shadow-[0_1px_3px_rgba(30,58,95,0.14)]"
                      : "border-[#C8C0B2] bg-[#FAF8F4] hover:border-[#8F8677] hover:bg-white",
                  )}
                >
                  <div className="flex items-start justify-between gap-2">
                    <span className="font-mono text-xs text-[#545863]">
                      #{pr.pr_number}
                    </span>
                    <Badge variant={statusBadgeVariant(pr.status)}>
                      {prStatusLabel(pr.status)}
                    </Badge>
                  </div>
                  <p className="mt-1 font-serif text-[15px] font-medium leading-snug text-[#1E2028]">
                    {pr.title}
                  </p>
                  <p className="mt-1.5 font-mono text-[11px] text-[#545863]">
                    {pr.source_branch} → {pr.target_branch}
                  </p>
                  <div className="mt-2 flex items-center justify-between gap-2 text-[11px] text-[#545863]">
                    <span className="font-mono">
                      {shortHash(pr.head_commit_hash, 8)}
                    </span>
                    <span>{formatDateTime(pr.updated_at)}</span>
                  </div>
                </button>
              </li>
            );
          })}
        </ul>
      )}
    </aside>
  );
}
