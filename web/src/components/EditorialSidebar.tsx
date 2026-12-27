import { useState } from "react";
import { Link, useNavigate } from "@tanstack/react-router";
import { useQuery } from "@tanstack/react-query";
import {
  FileText,
  GitBranch,
  PanelLeftClose,
  PanelLeftOpen,
  Scale,
  Shield,
} from "lucide-react";
import {
  getBranchTree,
  listBranches,
  type ClauseSnapshot,
} from "@/lib/api/client";
import { cn, shortHash } from "@/lib/utils";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";

export type BranchSection = "docs" | "rules" | "history" | "search";

interface EditorialSidebarProps {
  orgId: string;
  repoId: string;
  branch: string;
  activeSection: BranchSection;
  activeDocKey?: string;
  activeClauseId?: string;
  hasPreamble?: boolean;
  clauses?: ClauseSnapshot[];
}

export function EditorialSidebar({
  orgId,
  repoId,
  branch,
  activeSection,
  activeDocKey,
  activeClauseId,
  hasPreamble = false,
  clauses = [],
}: EditorialSidebarProps) {
  const navigate = useNavigate();
  const [collapsed, setCollapsed] = useState(false);

  const branchesQuery = useQuery({
    queryKey: ["branches", orgId, repoId],
    queryFn: () => listBranches(orgId, repoId),
  });

  const treeQuery = useQuery({
    queryKey: ["branch-tree", orgId, repoId, branch],
    queryFn: () => getBranchTree(orgId, repoId, branch),
  });

  const branches = branchesQuery.data ?? [];
  const currentBranchMeta = branches.find((b) => b.name === branch);
  const tree = treeQuery.data;
  const documents = tree?.documents ?? [];

  const handleBranchChange = (nextBranch: string) => {
    if (!nextBranch || nextBranch === branch) return;
    if (activeSection === "docs" && activeDocKey) {
      void navigate({
        to: "/orgs/$orgId/repos/$repoId/branches/$branch/docs/$docKey",
        params: { orgId, repoId, branch: nextBranch, docKey: activeDocKey },
        search: {},
      });
    } else if (activeSection === "rules") {
      void navigate({
        to: "/orgs/$orgId/repos/$repoId/branches/$branch/rules",
        params: { orgId, repoId, branch: nextBranch },
      });
    } else if (activeSection === "history") {
      void navigate({
        to: "/orgs/$orgId/repos/$repoId/branches/$branch/history",
        params: { orgId, repoId, branch: nextBranch },
        search: {},
      });
    } else if (activeSection === "search") {
      void navigate({
        to: "/orgs/$orgId/repos/$repoId/branches/$branch/search",
        params: { orgId, repoId, branch: nextBranch },
        search: {},
      });
    } else {
      void navigate({
        to: "/orgs/$orgId/repos/$repoId/branches/$branch/docs",
        params: { orgId, repoId, branch: nextBranch },
      });
    }
  };

  if (collapsed) {
    return (
      <aside
        aria-label="Navegación documental colapsada"
        className="flex items-start lg:w-12"
      >
        <Button
          variant="outline"
          size="icon"
          onClick={() => setCollapsed(false)}
          aria-expanded={false}
          aria-label="Expandir barra lateral documental"
          title="Expandir barra lateral"
          className="bg-[#F3EFE7]"
        >
          <PanelLeftOpen className="h-4 w-4" aria-hidden="true" />
        </Button>
      </aside>
    );
  }

  return (
    <aside
      aria-label="Árbol documental y tabla de contenidos"
      className="w-full shrink-0 rounded-lg border border-[#C8C0B2] bg-[#F3EFE7] p-4 lg:w-[280px]"
    >
      <div className="mb-3 flex items-center justify-between gap-2">
        <span className="text-xs font-semibold tracking-wider text-[#545863] uppercase">
          Rama y documentos
        </span>
        <Button
          variant="ghost"
          size="icon"
          onClick={() => setCollapsed(true)}
          aria-expanded={true}
          aria-label="Colapsar barra lateral documental"
          title="Colapsar barra lateral"
          className="h-7 w-7"
        >
          <PanelLeftClose className="h-4 w-4" aria-hidden="true" />
        </Button>
      </div>

      {/* Selector de rama */}
      <div className="space-y-1.5 border-b border-[#C8C0B2] pb-4">
        <label
          htmlFor="branch-selector"
          className="flex items-center gap-1.5 text-xs font-medium text-[#545863]"
        >
          <GitBranch className="h-3.5 w-3.5" aria-hidden="true" />
          Rama activa
        </label>
        <select
          id="branch-selector"
          value={branch}
          onChange={(e) => handleBranchChange(e.target.value)}
          disabled={branchesQuery.isLoading}
          className="h-9 w-full rounded-md border border-[#8F8677] bg-white px-2.5 font-mono text-xs text-[#1E2028] focus-visible:outline-2 focus-visible:outline-[#1E3A5F]"
        >
          {branches.length === 0 ? (
            <option value={branch}>{branch}</option>
          ) : (
            branches.map((b) => (
              <option key={b.name} value={b.name}>
                {b.name}
                {b.is_protected ? " (Protegida)" : ""}
              </option>
            ))
          )}
        </select>

        <div className="flex flex-wrap items-center justify-between gap-1 pt-1">
          {currentBranchMeta?.is_protected || tree?.is_protected ? (
            <Badge variant="info">
              <Shield className="h-3 w-3" aria-hidden="true" />
              Protegida
            </Badge>
          ) : (
            <Badge variant="neutral">Rama de trabajo</Badge>
          )}
          <span className="font-mono text-[11px] text-[#545863]">
            {shortHash(
              currentBranchMeta?.head_commit_hash ?? tree?.head_commit_hash,
              8,
            )}
          </span>
        </div>
      </div>

      {/* Manifiesto de documentos */}
      <nav aria-label="Documentos en la rama" className="mt-4 space-y-1">
        <p className="mb-1.5 text-xs font-semibold tracking-wider text-[#545863] uppercase">
          Documentos
        </p>

        {treeQuery.isLoading ? (
          <div className="space-y-2" aria-busy="true">
            <Skeleton className="h-8 w-full" />
            <Skeleton className="h-8 w-full" />
          </div>
        ) : documents.length === 0 ? (
          <p className="text-xs text-[#545863]">
            Esta rama aún no contiene documentos.
          </p>
        ) : (
          <ul className="space-y-1">
            {documents.map((doc) => {
              const isActive =
                activeSection === "docs" && activeDocKey === doc.doc_key;
              return (
                <li key={doc.doc_key}>
                  <Link
                    to="/orgs/$orgId/repos/$repoId/branches/$branch/docs/$docKey"
                    params={{ orgId, repoId, branch, docKey: doc.doc_key }}
                    search={{}}
                    aria-current={isActive ? "page" : undefined}
                    className={cn(
                      "flex flex-col rounded-md px-2.5 py-2 text-left transition-colors focus-visible:outline-2 focus-visible:outline-[#1E3A5F]",
                      isActive
                        ? "border border-[#1E3A5F]/25 bg-white text-[#1E2028] shadow-[0_1px_2px_rgba(30,32,40,0.05)]"
                        : "text-[#1E2028] hover:bg-[#E8E1D4]",
                    )}
                  >
                    <span className="flex items-center gap-1.5 text-sm font-medium leading-snug">
                      <FileText
                        className={cn(
                          "h-3.5 w-3.5 shrink-0",
                          isActive ? "text-[#1E3A5F]" : "text-[#545863]",
                        )}
                        aria-hidden="true"
                      />
                      <span className="truncate">{doc.title || doc.doc_key}</span>
                    </span>
                    <span className="mt-0.5 pl-5 font-mono text-[11px] text-[#545863]">
                      {doc.doc_key} · {doc.doc_type}
                    </span>
                  </Link>
                </li>
              );
            })}
          </ul>
        )}

        {tree?.has_rules ? (
          <div className="pt-2">
            <Link
              to="/orgs/$orgId/repos/$repoId/branches/$branch/rules"
              params={{ orgId, repoId, branch }}
              aria-current={activeSection === "rules" ? "page" : undefined}
              className={cn(
                "flex items-center gap-1.5 rounded-md px-2.5 py-2 text-xs font-medium transition-colors focus-visible:outline-2 focus-visible:outline-[#1E3A5F]",
                activeSection === "rules"
                  ? "border border-[#1E3A5F]/25 bg-white text-[#1E3A5F]"
                  : "text-[#1E2028] hover:bg-[#E8E1D4]",
              )}
            >
              <Scale className="h-3.5 w-3.5 shrink-0" aria-hidden="true" />
              <span>Reglas (.lexdag/rules.yaml)</span>
            </Link>
          </div>
        ) : null}
      </nav>

      {/* Tabla de contenidos jerárquica */}
      {activeSection === "docs" &&
      activeDocKey &&
      (hasPreamble || clauses.length > 0) ? (
        <nav
          aria-label="Tabla de contenidos del documento"
          className="mt-5 border-t border-[#C8C0B2] pt-4"
        >
          <p className="mb-2 text-xs font-semibold tracking-wider text-[#545863] uppercase">
            Contenido
          </p>
          <ul className="space-y-0.5 text-xs">
            {hasPreamble ? (
              <li>
                <Link
                  to="/orgs/$orgId/repos/$repoId/branches/$branch/docs/$docKey"
                  params={{ orgId, repoId, branch, docKey: activeDocKey }}
                  search={{ clause: "preambulo", panel: "reader" }}
                  aria-current={
                    activeClauseId === "preambulo" ? "location" : undefined
                  }
                  className={cn(
                    "block rounded px-2 py-1 transition-colors focus-visible:outline-2 focus-visible:outline-[#1E3A5F]",
                    activeClauseId === "preambulo"
                      ? "bg-white font-semibold text-[#1E3A5F]"
                      : "text-[#545863] hover:bg-[#E8E1D4] hover:text-[#1E2028]",
                  )}
                >
                  Preámbulo (#preambulo)
                </Link>
              </li>
            ) : null}
            {clauses.map((cl) => {
              const indent = Math.max(0, Math.min(cl.level - 1, 5)) * 10;
              const isCurrent = activeClauseId === cl.id;
              return (
                <li key={cl.id} style={{ paddingLeft: `${indent}px` }}>
                  <Link
                    to="/orgs/$orgId/repos/$repoId/branches/$branch/docs/$docKey"
                    params={{ orgId, repoId, branch, docKey: activeDocKey }}
                    search={{ clause: cl.id, panel: "reader" }}
                    aria-current={isCurrent ? "location" : undefined}
                    className={cn(
                      "block truncate rounded px-2 py-1 transition-colors focus-visible:outline-2 focus-visible:outline-[#1E3A5F]",
                      isCurrent
                        ? "bg-white font-semibold text-[#1E3A5F]"
                        : "text-[#545863] hover:bg-[#E8E1D4] hover:text-[#1E2028]",
                    )}
                    title={cl.normalized_heading || cl.raw_heading}
                  >
                    {cl.normalized_heading || cl.raw_heading}
                  </Link>
                </li>
              );
            })}
          </ul>
        </nav>
      ) : null}
    </aside>
  );
}
