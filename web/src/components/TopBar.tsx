import { Building2, FolderGit2, LogOut, ShieldCheck } from "lucide-react";
import type { MembershipSummary, RepoSummary } from "@/lib/api/client";
import { roleLabel } from "@/lib/utils";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";

interface TopBarProps {
  displayName: string;
  memberships: MembershipSummary[];
  selectedOrgId: string | null;
  activeRole?: string;
  repos: RepoSummary[];
  reposLoading: boolean;
  selectedRepoId: string | null;
  loggingOut: boolean;
  onSelectOrg: (orgId: string) => void;
  onSelectRepo: (repoId: string) => void;
  onLogout: () => void;
}

export function TopBar({
  displayName,
  memberships,
  selectedOrgId,
  activeRole,
  repos,
  reposLoading,
  selectedRepoId,
  loggingOut,
  onSelectOrg,
  onSelectRepo,
  onLogout,
}: TopBarProps) {
  const activeMembership = memberships.find(
    (m) => m.organization_id === selectedOrgId,
  );

  return (
    <header className="sticky top-0 z-30 border-b border-[#C8C0B2] bg-[#FAF8F4]/95 backdrop-blur-sm">
      <div className="mx-auto flex max-w-[1440px] flex-wrap items-center justify-between gap-3 px-4 py-3 sm:px-6">
        <div className="flex flex-wrap items-center gap-3">
          <div className="flex items-center gap-2 pr-2">
            <span className="inline-flex h-8 w-8 items-center justify-center rounded-md border border-[#C8C0B2] bg-[#F3EFE7] text-[#1E3A5F]">
              <ShieldCheck className="h-4 w-4" aria-hidden="true" />
            </span>
            <span className="font-serif text-xl font-semibold tracking-tight text-[#1E2028]">
              lexdag
            </span>
          </div>

          <div className="flex items-center gap-1.5">
            <Building2
              className="h-4 w-4 shrink-0 text-[#545863]"
              aria-hidden="true"
            />
            {memberships.length > 1 ? (
              <label className="sr-only" htmlFor="org-selector">
                Organización activa
              </label>
            ) : null}
            {memberships.length > 1 ? (
              <select
                id="org-selector"
                value={selectedOrgId ?? ""}
                onChange={(e) => onSelectOrg(e.target.value)}
                className="h-8 rounded-md border border-[#8F8677] bg-white px-2.5 text-sm text-[#1E2028] focus-visible:outline-2 focus-visible:outline-[#1E3A5F]"
              >
                {memberships.map((m) => (
                  <option key={m.organization_id} value={m.organization_id}>
                    {m.org_name}
                  </option>
                ))}
              </select>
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
              value={selectedRepoId ?? ""}
              onChange={(e) => onSelectRepo(e.target.value)}
              disabled={reposLoading || repos.length === 0}
              className="h-8 max-w-[260px] rounded-md border border-[#8F8677] bg-white px-2.5 text-sm text-[#1E2028] disabled:bg-[#F3EFE7] disabled:opacity-60 focus-visible:outline-2 focus-visible:outline-[#1E3A5F]"
            >
              {reposLoading ? (
                <option value="">Cargando repositorios…</option>
              ) : repos.length === 0 ? (
                <option value="">Sin repositorios</option>
              ) : (
                repos.map((r) => (
                  <option key={r.id} value={r.id}>
                    {r.name}
                  </option>
                ))
              )}
            </select>
          </div>
        </div>

        <div className="flex items-center gap-3">
          <span
            className="text-sm text-[#545863]"
            data-testid="user-display-name"
          >
            {displayName}
          </span>
          <Button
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
