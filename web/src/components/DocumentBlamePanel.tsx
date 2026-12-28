import { Link } from "@tanstack/react-router";
import { useQuery } from "@tanstack/react-query";
import {
  ArrowLeft,
  ArrowUpDown,
  GitCommitHorizontal,
  History,
  Layers,
  Pencil,
  PlusCircle,
  Trash2,
} from "lucide-react";
import { getDocumentBlame } from "@/lib/api/client";
import { isApiProblemError } from "@/lib/api/errors";
import {
  blameEventLabel,
  formatDateTime,
  shortHash,
  signerTypeLabel,
} from "@/lib/utils";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { CopyButton } from "@/components/CopyButton";

interface DocumentBlamePanelProps {
  orgId: string;
  repoId: string;
  branch: string;
  docKey: string;
  clauseId?: string;
  onSelectClauseHistory: (clauseId: string) => void;
  onClearClauseHistory: () => void;
}

function eventMeta(event: string) {
  switch (event) {
    case "added":
      return {
        variant: "success" as const,
        Icon: PlusCircle,
      };
    case "modified":
      return {
        variant: "info" as const,
        Icon: Pencil,
      };
    case "moved":
      return {
        variant: "warning" as const,
        Icon: ArrowUpDown,
      };
    case "level_changed":
      return {
        variant: "warning" as const,
        Icon: Layers,
      };
    case "removed":
      return {
        variant: "danger" as const,
        Icon: Trash2,
      };
    default:
      return {
        variant: "neutral" as const,
        Icon: GitCommitHorizontal,
      };
  }
}

export function DocumentBlamePanel({
  orgId,
  repoId,
  branch,
  docKey,
  clauseId,
  onSelectClauseHistory,
  onClearClauseHistory,
}: DocumentBlamePanelProps) {
  const isClauseMode = Boolean(clauseId);

  const blameQuery = useQuery({
    queryKey: ["doc-blame", orgId, repoId, branch, docKey, clauseId ?? ""],
    queryFn: () =>
      getDocumentBlame(orgId, repoId, branch, docKey, {
        clauseId: clauseId || undefined,
        limit: isClauseMode ? 50 : undefined,
      }),
  });

  const entries = blameQuery.data?.entries ?? [];

  return (
    <section
      data-testid="document-blame-panel"
      aria-label="Atribución por cláusula e historial estructural"
      className="space-y-4 rounded-lg border border-[#C8C0B2] bg-white p-5 sm:p-6 shadow-[0_1px_2px_rgba(30,32,40,0.04)]"
    >
      <div className="flex flex-wrap items-start justify-between gap-3 border-b border-[#EFEAE0] pb-4">
        <div>
          <h2 className="font-serif text-2xl font-semibold text-[#1E2028]">
            {isClauseMode
              ? `Historial estructural de #${clauseId}`
              : "Atribución por cláusula (Blame)"}
          </h2>
          <p className="mt-1 max-w-2xl text-xs leading-relaxed text-[#545863]">
            La atribución se calcula por identidad semántica{" "}
            <code className="font-mono text-[#1E2028]">{"{#clause-id}"}</code> y
            hash canónico, manteniéndose invariante ante renumeraciones ordinales
            (D-06).
          </p>
        </div>

        {isClauseMode ? (
          <Button variant="outline" size="sm" onClick={onClearClauseHistory}>
            <ArrowLeft className="h-3.5 w-3.5" aria-hidden="true" />
            Ver todas las cláusulas
          </Button>
        ) : null}
      </div>

      {blameQuery.isLoading ? (
        <div className="space-y-2.5" aria-busy="true" aria-label="Cargando atribución">
          <Skeleton className="h-10 w-full" />
          <Skeleton className="h-10 w-full" />
          <Skeleton className="h-10 w-full" />
        </div>
      ) : blameQuery.isError ? (
        <Alert variant="danger" role="alert" aria-live="assertive">
          <AlertTitle>No se pudo cargar la atribución</AlertTitle>
          <AlertDescription>
            {isApiProblemError(blameQuery.error)
              ? blameQuery.error.detail
              : "Error al consultar el historial estructural del documento."}
          </AlertDescription>
        </Alert>
      ) : entries.length === 0 ? (
        <Alert variant="neutral">
          <AlertDescription>
            {isClauseMode
              ? `No se encontraron eventos registrados para #${clauseId} en esta rama.`
              : "Este documento aún no tiene entradas de atribución registradas."}
          </AlertDescription>
        </Alert>
      ) : isClauseMode ? (
        <ol className="space-y-3" aria-label={`Línea temporal de #${clauseId}`}>
          {entries.map((entry, idx) => {
            const { variant, Icon } = eventMeta(entry.event);
            return (
              <li
                key={`${entry.commit_hash}-${entry.event}-${idx}`}
                className="rounded-md border border-[#C8C0B2] bg-[#FAF8F4] p-4"
              >
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="flex flex-wrap items-center gap-2">
                    <Badge variant={variant}>
                      <Icon className="h-3 w-3" aria-hidden="true" />
                      {blameEventLabel(entry.event)}
                    </Badge>
                    {entry.raw_heading ? (
                      <span className="font-serif text-sm font-medium text-[#1E2028]">
                        {entry.raw_heading}
                      </span>
                    ) : null}
                  </div>
                  <span className="text-xs text-[#545863]">
                    {formatDateTime(entry.server_received_at)}
                  </span>
                </div>

                <p className="mt-2 text-sm text-[#1E2028]">{entry.message}</p>

                <dl className="mt-3 grid grid-cols-1 gap-2 border-t border-[#E4DDD0] pt-3 text-xs text-[#545863] sm:grid-cols-2 lg:grid-cols-4">
                  <div>
                    <dt className="font-medium text-[#545863]">Confirmación</dt>
                    <dd className="mt-0.5 flex items-center gap-1 font-mono text-[#1E2028]">
                      <Link
                        to="/orgs/$orgId/repos/$repoId/branches/$branch/history"
                        params={{ orgId, repoId, branch }}
                        search={{ commit: entry.commit_hash }}
                        className="text-[#1E3A5F] underline-offset-2 hover:underline"
                      >
                        {shortHash(entry.commit_hash, 10)}
                      </Link>
                      <CopyButton
                        value={entry.commit_hash}
                        label="Copiar hash de confirmación"
                        className="h-6 w-6"
                      />
                    </dd>
                  </div>

                  <div>
                    <dt className="font-medium text-[#545863]">Autor (ID opaco)</dt>
                    <dd className="mt-0.5 flex items-center gap-1 font-mono text-[#1E2028]">
                      <span>{shortHash(entry.author_id, 8)}</span>
                      <CopyButton
                        value={entry.author_id}
                        label="Copiar author_id opaco"
                        className="h-6 w-6"
                      />
                    </dd>
                  </div>

                  <div>
                    <dt className="font-medium text-[#545863]">Firmante</dt>
                    <dd className="mt-0.5 text-[#1E2028]">
                      {signerTypeLabel(entry.signer_type)}{" "}
                      <span className="font-mono text-[#545863]">
                        ({shortHash(entry.signer_key_id, 8)})
                      </span>
                    </dd>
                  </div>

                  <div>
                    <dt className="font-medium text-[#545863]">Estructura</dt>
                    <dd className="mt-0.5 font-mono text-[#1E2028]">
                      {entry.level ? `H${entry.level}` : "—"} · pos{" "}
                      {entry.position ?? "—"}
                      {entry.parent_id ? ` · padre #${entry.parent_id}` : ""}
                    </dd>
                  </div>
                </dl>

                {entry.clause_hash ? (
                  <div className="mt-2 flex items-center gap-1 font-mono text-[11px] text-[#545863]">
                    <span>Hash cláusula: {shortHash(entry.clause_hash, 14)}</span>
                    <CopyButton
                      value={entry.clause_hash}
                      label="Copiar hash de cláusula"
                      className="h-5 w-5"
                    />
                  </div>
                ) : null}
              </li>
            );
          })}
        </ol>
      ) : (
        <div className="overflow-x-auto rounded-md border border-[#C8C0B2]">
          <table className="w-full text-left text-xs">
            <thead className="border-b border-[#C8C0B2] bg-[#F3EFE7] font-semibold text-[#545863]">
              <tr>
                <th className="px-3 py-2.5">Cláusula</th>
                <th className="px-3 py-2.5">Evento</th>
                <th className="px-3 py-2.5">Hash</th>
                <th className="px-3 py-2.5">Confirmación</th>
                <th className="px-3 py-2.5">Autor (UUID opaco)</th>
                <th className="px-3 py-2.5">Firmante</th>
                <th className="px-3 py-2.5">Fecha servidor</th>
                <th className="px-3 py-2.5">Mensaje</th>
                <th className="px-3 py-2.5 text-right">Detalle</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-[#EFEAE0]">
              {entries.map((entry) => {
                const { variant, Icon } = eventMeta(entry.event);
                return (
                  <tr
                    key={`${entry.clause_id}-${entry.commit_hash}`}
                    className="align-top hover:bg-[#FAF8F4]"
                  >
                    <td className="px-3 py-2.5">
                      <div className="font-mono font-medium text-[#1E3A5F]">
                        #{entry.clause_id}
                      </div>
                      {entry.raw_heading ? (
                        <div className="mt-0.5 text-[#545863]">
                          {entry.raw_heading}
                        </div>
                      ) : null}
                    </td>
                    <td className="px-3 py-2.5">
                      <Badge variant={variant}>
                        <Icon className="h-3 w-3" aria-hidden="true" />
                        {blameEventLabel(entry.event)}
                      </Badge>
                    </td>
                    <td className="px-3 py-2.5 font-mono text-[#545863]">
                      {shortHash(entry.clause_hash, 10)}
                    </td>
                    <td className="px-3 py-2.5 font-mono">
                      <Link
                        to="/orgs/$orgId/repos/$repoId/branches/$branch/history"
                        params={{ orgId, repoId, branch }}
                        search={{ commit: entry.commit_hash }}
                        className="text-[#1E3A5F] underline-offset-2 hover:underline"
                      >
                        {shortHash(entry.commit_hash, 10)}
                      </Link>
                    </td>
                    <td className="px-3 py-2.5">
                      <div className="flex items-center gap-1 font-mono text-[#1E2028]">
                        <span>{shortHash(entry.author_id, 8)}</span>
                        <CopyButton
                          value={entry.author_id}
                          label={`Copiar author_id de ${entry.clause_id}`}
                          className="h-6 w-6"
                        />
                      </div>
                    </td>
                    <td className="px-3 py-2.5 text-[#545863]">
                      <div>{signerTypeLabel(entry.signer_type)}</div>
                      <div className="font-mono text-[11px]">
                        {shortHash(entry.signer_key_id, 8)}
                      </div>
                    </td>
                    <td className="px-3 py-2.5 whitespace-nowrap text-[#545863]">
                      {formatDateTime(entry.server_received_at)}
                    </td>
                    <td className="max-w-[220px] px-3 py-2.5 text-[#1E2028]">
                      {entry.message}
                    </td>
                    <td className="px-3 py-2.5 text-right">
                      <Button
                        variant="ghost"
                        size="sm"
                        onClick={() => onSelectClauseHistory(entry.clause_id)}
                      >
                        <History className="h-3.5 w-3.5" aria-hidden="true" />
                        Línea temporal
                      </Button>
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}
    </section>
  );
}
