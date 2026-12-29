import { useNavigate } from "@tanstack/react-router";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Download, FileCheck2, Plus } from "lucide-react";
import {
  evidenceDownloadUrl,
  listEvidence,
  type EvidenceKind,
} from "@/lib/api/client";
import { isApiProblemError } from "@/lib/api/errors";
import { useWorkspace } from "@/lib/workspace-context";
import {
  canWriteRole,
  evidenceKindLabel,
  formatByteSize,
  formatDateTime,
  shortHash,
} from "@/lib/utils";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";
import { CopyButton } from "@/components/CopyButton";
import { EvidenceCreateForm } from "@/components/EvidenceCreateForm";

interface EvidencePageProps {
  orgId: string;
  repoId: string;
  kindFilter?: EvidenceKind;
}

const FILTER_OPTIONS: { value: EvidenceKind | "all"; label: string }[] = [
  { value: "all", label: "Todas" },
  { value: "clause_ref", label: "Cláusula interna" },
  { value: "attachment", label: "Adjunto" },
  { value: "external_url", label: "URL externa" },
];

export function EvidencePage({
  orgId,
  repoId,
  kindFilter,
}: EvidencePageProps) {
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const { session } = useWorkspace();

  const activeRole = (session.memberships ?? []).find(
    (m) => m.organization_id === orgId,
  )?.role;
  const canWrite = canWriteRole(activeRole);

  const evidenceQuery = useQuery({
    queryKey: ["evidence", orgId, repoId, kindFilter ?? "all"],
    queryFn: () => listEvidence(orgId, repoId, kindFilter),
  });

  const items = evidenceQuery.data ?? [];

  const handleFilterChange = (next: EvidenceKind | "all") => {
    void navigate({
      to: "/orgs/$orgId/repos/$repoId/evidence",
      params: { orgId, repoId },
      search: next === "all" ? {} : { kind: next },
    });
  };

  return (
    <main data-testid="evidence-page" className="mx-auto max-w-[1440px] px-4 py-6 sm:px-6 space-y-6">
      <div className="flex flex-wrap items-end justify-between gap-4 border-b border-[#C8C0B2] pb-4">
        <div>
          <h1 className="flex items-center gap-2 font-serif text-3xl font-semibold tracking-tight text-[#1E2028]">
            <FileCheck2 className="h-6 w-6 text-[#1E3A5F]" aria-hidden="true" />
            Evidencias trazables
          </h1>
          <p className="mt-1 text-sm text-[#545863]">
            Catálogo verificable por SHA-256 para respaldar citas de la
            Compuerta 1 en propuestas de cambio.
          </p>
        </div>

        <div
          role="group"
          aria-label="Filtrar evidencias por tipo"
          className="inline-flex flex-wrap rounded-md border border-[#8F8677] bg-white p-0.5"
        >
          {FILTER_OPTIONS.map((opt) => {
            const active = (kindFilter ?? "all") === opt.value;
            return (
              <button
                key={opt.value}
                type="button"
                aria-pressed={active}
                onClick={() => handleFilterChange(opt.value)}
                className={`cursor-pointer rounded px-3 py-1 text-xs font-medium transition-colors ${
                  active
                    ? "bg-[#1E3A5F] text-white"
                    : "text-[#545863] hover:text-[#1E2028]"
                }`}
              >
                {opt.label}
              </button>
            );
          })}
        </div>
      </div>

      {canWrite ? (
        <Card>
          <CardHeader className="pb-3">
            <CardTitle className="flex items-center gap-2 text-lg">
              <Plus className="h-4 w-4 text-[#1E3A5F]" aria-hidden="true" />
              Registrar nueva evidencia
            </CardTitle>
            <CardDescription>
              Vincula una cláusula inmutable, sube un archivo adjunto o archiva
              una copia de una URL externa.
            </CardDescription>
          </CardHeader>
          <CardContent>
            <EvidenceCreateForm
              orgId={orgId}
              repoId={repoId}
              onCreated={() => {
                void queryClient.invalidateQueries({
                  queryKey: ["evidence", orgId, repoId],
                });
              }}
            />
          </CardContent>
        </Card>
      ) : null}

      <Card>
        <CardHeader className="pb-3">
          <CardTitle className="text-lg">
            Catálogo del repositorio ({items.length})
          </CardTitle>
        </CardHeader>
        <CardContent>
          {evidenceQuery.isLoading ? (
            <div className="space-y-3" aria-busy="true">
              <Skeleton className="h-10 w-full" />
              <Skeleton className="h-16 w-full" />
            </div>
          ) : evidenceQuery.isError ? (
            <Alert variant="danger" role="alert">
              <AlertTitle>Error al cargar evidencias</AlertTitle>
              <AlertDescription className="space-y-2">
                <p>
                  {isApiProblemError(evidenceQuery.error)
                    ? evidenceQuery.error.detail
                    : "No fue posible consultar el catálogo de evidencias."}
                </p>
                <Button
                  variant="outline"
                  size="sm"
                  onClick={() => void evidenceQuery.refetch()}
                >
                  Reintentar
                </Button>
              </AlertDescription>
            </Alert>
          ) : items.length === 0 ? (
            <p className="text-sm text-[#545863]">
              No hay evidencias registradas para el filtro seleccionado.
            </p>
          ) : (
            <div className="overflow-x-auto rounded-md border border-[#C8C0B2]">
              <table data-testid="evidence-list" className="w-full text-left text-sm">
                <thead className="border-b border-[#C8C0B2] bg-[#F3EFE7] text-xs font-semibold text-[#545863]">
                  <tr>
                    <th className="px-3 py-2">Título</th>
                    <th className="px-3 py-2">Tipo</th>
                    <th className="px-3 py-2">SHA-256</th>
                    <th className="px-3 py-2">Referencia / Metadatos</th>
                    <th className="whitespace-nowrap px-3 py-2">Fecha</th>
                    <th className="px-3 py-2">Acción</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-[#EFEAE0]">
                  {items.map((ev) => {
                    const href = evidenceDownloadUrl(orgId, repoId, ev.id);
                    return (
                      <tr key={ev.id}>
                        <td className="px-3 py-2.5">
                          <div className="font-medium text-[#1E2028]">
                            {ev.title}
                          </div>
                          {ev.description ? (
                            <div className="text-xs text-[#545863]">
                              {ev.description}
                            </div>
                          ) : null}
                        </td>
                        <td className="px-3 py-2.5">
                          <Badge variant="neutral">
                            {evidenceKindLabel(ev.kind)}
                          </Badge>
                        </td>
                        <td className="px-3 py-2.5">
                          <div className="flex items-center gap-1">
                            <code
                              className="font-mono text-xs text-[#545863]"
                              title={ev.content_sha256}
                            >
                              {shortHash(ev.content_sha256, 12)}
                            </code>
                            <CopyButton
                              value={ev.content_sha256}
                              label={`Copiar SHA-256 de ${ev.title}`}
                              className="h-6 w-6"
                            />
                          </div>
                        </td>
                        <td className="px-3 py-2.5 text-xs text-[#545863]">
                          {ev.kind === "clause_ref" ? (
                            <span className="font-mono">
                              {ev.ref_doc_key}#{ev.ref_clause_id} @{" "}
                              {shortHash(ev.ref_commit_hash, 8)}
                            </span>
                          ) : (
                            <span>
                              {ev.content_type || "binario"} ·{" "}
                              {formatByteSize(ev.byte_size ?? 0)}
                            </span>
                          )}
                        </td>
                        <td className="whitespace-nowrap px-3 py-2.5 text-xs text-[#545863]">
                          {formatDateTime(ev.created_at)}
                        </td>
                        <td className="px-3 py-2.5">
                          {ev.downloadable ? (
                            <a
                              href={href}
                              download
                              rel="noopener noreferrer"
                              className="inline-flex items-center gap-1 text-xs font-medium text-[#1E3A5F] underline underline-offset-2 hover:text-[#162B47]"
                            >
                              <Download className="h-3.5 w-3.5" aria-hidden="true" />
                              Descargar
                            </a>
                          ) : (
                            <span className="text-xs text-[#545863]">
                              Interna
                            </span>
                          )}
                        </td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </div>
          )}
        </CardContent>
      </Card>
    </main>
  );
}
