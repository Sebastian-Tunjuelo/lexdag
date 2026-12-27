import type { ReactNode } from "react";
import type { ClauseSnapshot } from "@/lib/api/client";
import {
  EditorialSidebar,
  type BranchSection,
} from "@/components/EditorialSidebar";

interface BranchWorkspaceLayoutProps {
  orgId: string;
  repoId: string;
  branch: string;
  activeSection: BranchSection;
  activeDocKey?: string;
  activeClauseId?: string;
  hasPreamble?: boolean;
  clauses?: ClauseSnapshot[];
  children: ReactNode;
}

export function BranchWorkspaceLayout({
  orgId,
  repoId,
  branch,
  activeSection,
  activeDocKey,
  activeClauseId,
  hasPreamble,
  clauses,
  children,
}: BranchWorkspaceLayoutProps) {
  return (
    <div className="mx-auto flex max-w-[1440px] flex-col gap-5 px-4 py-5 sm:px-6 lg:flex-row lg:items-start">
      <EditorialSidebar
        orgId={orgId}
        repoId={repoId}
        branch={branch}
        activeSection={activeSection}
        activeDocKey={activeDocKey}
        activeClauseId={activeClauseId}
        hasPreamble={hasPreamble}
        clauses={clauses}
      />
      <main className="min-w-0 flex-1">{children}</main>
    </div>
  );
}
