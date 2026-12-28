import { useQuery } from "@tanstack/react-query";
import { AlertTriangle, FileDiff, FileMinus2, FilePlus2, GitMerge, Scale } from "lucide-react";
import {
  getBranchDocument,
  parseMarkdown,
  type ClauseChangeDetail,
  type ClauseSnapshot,
  type DocDiffDetail,
  type DocumentSnapshot,
  type PRDetail,
  type PRDiffReport,
} from "@/lib/api/client";
import { conflictKindLabel } from "@/lib/api/errors";
import { canWriteRole } from "@/lib/utils";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";

interface PRDiffTabProps {
  orgId: string;
  repoId: string;
  pr: PRDetail;
  activeRole?: string;
  diff: PRDiffReport | undefined;
  loading: boolean;
  errorMessage: string | null;
  onOpenConflicts?: () => void;
}

function clauseTags(ch: ClauseChangeDetail): { label: string; variant: "success" | "danger" | "warning" | "info" | "neutral" }[] {
  const tags: { label: string; variant: "success" | "danger" | "warning" | "info" | "neutral" }[] = [];
  if (ch.added) tags.push({ label: "Añadida", variant: "success" });
  if (ch.removed) tags.push({ label: "Eliminada", variant: "danger" });
  if (ch.modified) tags.push({ label: "Modificada", variant: "warning" });
  if (ch.moved) tags.push({ label: "Movida", variant: "info" });
  if (ch.level_changed) tags.push({ label: "Nivel cambiado", variant: "neutral" });
  return tags;
}

function findClause(doc: DocumentSnapshot | undefined, id: string): ClauseSnapshot | undefined {
  return doc?.clauses?.find((c) => c.id === id);
}

interface ModifiedDocCardProps {
  orgId: string;
  repoId: string;
  pr: PRDetail;
  docDiff: DocDiffDetail;
}

function ModifiedDocCard({ orgId, repoId, pr, docDiff }: ModifiedDocCardProps) {
  const canFetchBranchDocs = pr.status === "open" && !pr.source_branch_missing;

  const targetDocQuery = useQuery({
    queryKey: ["branch-doc", orgId, repoId, pr.target_branch, docDiff.doc_key],
    queryFn: () => getBranchDocument(orgId, repoId, pr.target_branch, docDiff.doc_key),
    enabled: canFetchBranchDocs,
  });

  const sourceDocQuery = useQuery({
    queryKey: ["branch-doc", orgId, repoId, pr.source_branch, docDiff.doc_key],
    queryFn: () => getBranchDocument(orgId, repoId, pr.source_branch, docDiff.doc_key),
    enabled: canFetchBranchDocs,
  });

  const targetRaw = targetDocQuery.data?.raw_markdown;
  const sourceRaw = sourceDocQuery.data?.raw_markdown;

  // Únicamente invoca POST /api/v1/parse cuando preamble_changed === true (fuente única Go).
  const targetPreambleQuery = useQuery({
    queryKey: ["parse-preamble", orgId, repoId, pr.target_branch, docDiff.doc_key, targetDocQuery.data?.doc_tree_hash],
    queryFn: () => parseMarkdown(targetRaw ?? ""),
    enabled: canFetchBranchDocs && Boolean(docDiff.preamble_changed) && Boolean(targetRaw),
  });

  const sourcePreambleQuery = useQuery({
    queryKey: ["parse-preamble", orgId, repoId, pr.source_branch, docDiff.doc_key, sourceDocQuery.data?.doc_tree_hash],
    queryFn: () => parseMarkdown(sourceRaw ?? ""),
    enabled: canFetchBranchDocs && Boolean(docDiff.preamble_changed) && Boolean(sourceRaw),
  });

  const termChanges = docDiff.term_changes ?? [];
  const clauses = docDiff.clauses ?? [];

  return (
    <Card>
      <CardHeader className="border-b border-[#EFEAE0] pb-3">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <CardTitle className="flex items-center gap-2 text-lg">
            <FileDiff className="h-4 w-4 text-[#1E3A5F]" aria-hidden="true" />
            <span className="font-mono text-base">{docDiff.doc_key}</span>
          </CardTitle>
          <div className="flex flex-wrap gap-1.5">
            {docDiff.metadata_changed ? (
              <Badge variant="info">Metadatos modificados</Badge>
            ) : null}
            {docDiff.preamble_changed ? (
              <Badge variant="warning">Preámbulo modificado</Badge>
            ) : null}
            {termChanges.length > 0 ? (
              <Badge variant="neutral">{termChanges.length} término(s)</Badge>
            ) : null}
            {clauses.length > 0 ? (
              <Badge variant="neutral">{clauses.length} cláusula(s)</Badge>
            ) : null}
          </div>
        </div>
      </CardHeader>

      <CardContent className="space-y-5 pt-4">
        {docDiff.metadata_changed ? (
          <section className="space-y-2">
            <h3 className="text-xs font-semibold tracking-wide text-[#545863] uppercase">
              Metadatos del documento
            </h3>
            <div className="grid gap-2 rounded-md border border-[#E2DACB] bg-[#FAF8F4] p-3 text-sm">
              {docDiff.old_title !== docDiff.new_title ? (
                <div className="space-y-1">
                  <span className="font-mono text-xs text-[#545863]">title</span>
                  <div className="flex flex-col gap-1">
                    {docDiff.old_title ? (
                      <div>
                        <del className="lex-del">− {docDiff.old_title}</del>
                      </div>
                    ) : null}
                    {docDiff.new_title ? (
                      <div>
                        <ins className="lex-ins">+ {docDiff.new_title}</ins>
                      </div>
                    ) : null}
                  </div>
                </div>
              ) : null}
              {docDiff.old_doc_type !== docDiff.new_doc_type ? (
                <div className="space-y-1">
                  <span className="font-mono text-xs text-[#545863]">doc_type</span>
                  <div className="flex flex-col gap-1">
                    {docDiff.old_doc_type ? (
                      <div>
                        <del className="lex-del">− {docDiff.old_doc_type}</del>
                      </div>
                    ) : null}
                    {docDiff.new_doc_type ? (
                      <div>
                        <ins className="lex-ins">+ {docDiff.new_doc_type}</ins>
                      </div>
                    ) : null}
                  </div>
                </div>
              ) : null}
            </div>
          </section>
        ) : null}

        {termChanges.length > 0 ? (
          <section className="space-y-2">
            <h3 className="text-xs font-semibold tracking-wide text-[#545863] uppercase">
              Términos de portada (terms:)
            </h3>
            <div className="overflow-x-auto rounded-md border border-[#C8C0B2]">
              <table className="w-full text-left text-sm">
                <thead className="border-b border-[#C8C0B2] bg-[#F3EFE7] text-xs font-semibold text-[#545863]">
                  <tr>
                    <th className="px-3 py-2">Término</th>
                    <th className="px-3 py-2">Anterior</th>
                    <th className="px-3 py-2">Nuevo</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-[#EFEAE0]">
                  {termChanges.map((tc) => (
                    <tr key={tc.key}>
                      <td className="px-3 py-2 font-mono text-xs text-[#1E2028]">
                        {tc.key}
                      </td>
                      <td className="px-3 py-2 font-mono text-xs">
                        {tc.old ? (
                          <del className="lex-del">− {tc.old}</del>
                        ) : (
                          <span className="text-[#545863]">(ausente)</span>
                        )}
                      </td>
                      <td className="px-3 py-2 font-mono text-xs">
                        {tc.new ? (
                          <ins className="lex-ins">+ {tc.new}</ins>
                        ) : (
                          <span className="text-[#545863]">(eliminado)</span>
                        )}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </section>
        ) : null}

        {docDiff.preamble_changed ? (
          <section className="space-y-2">
            <h3 className="text-xs font-semibold tracking-wide text-[#545863] uppercase">
              Preámbulo (#preambulo)
            </h3>
            {!canFetchBranchDocs ? (
              <p className="text-sm text-[#545863]">
                El preámbulo cambió respecto a la base. La rama origen ya no está disponible para mostrar el texto comparado.
              </p>
            ) : targetPreambleQuery.isLoading || sourcePreambleQuery.isLoading ? (
              <Skeleton className="h-16 w-full" />
            ) : targetPreambleQuery.isError || sourcePreambleQuery.isError ? (
              <Alert variant="warning">
                <AlertDescription>
                  No fue posible parsear el preámbulo desde Go para comparar el texto.
                </AlertDescription>
              </Alert>
            ) : (
              <div className="space-y-2 rounded-md border border-[#E2DACB] bg-[#FAF8F4] p-3 clause-prose text-[15px]">
                {targetPreambleQuery.data?.preamble ? (
                  <div>
                    <del className="lex-del whitespace-pre-wrap">
                      − {targetPreambleQuery.data.preamble}
                    </del>
                  </div>
                ) : null}
                {sourcePreambleQuery.data?.preamble ? (
                  <div>
                    <ins className="lex-ins whitespace-pre-wrap">
                      + {sourcePreambleQuery.data.preamble}
                    </ins>
                  </div>
                ) : null}
              </div>
            )}
          </section>
        ) : null}

        {clauses.length > 0 ? (
          <section className="space-y-3">
            <h3 className="text-xs font-semibold tracking-wide text-[#545863] uppercase">
              Cláusulas modificadas
            </h3>
            <div className="space-y-3">
              {clauses.map((ch) => {
                const oldClause = findClause(targetDocQuery.data, ch.id);
                const newClause = findClause(sourceDocQuery.data, ch.id);
                const tags = clauseTags(ch);
                const parentChanged = ch.old_parent !== ch.new_parent;
                const levelChanged = ch.level_changed || ch.old_level !== ch.new_level;

                return (
                  <article
                    key={ch.id}
                    className="rounded-md border border-[#C8C0B2] bg-[#FAF8F4] p-4"
                  >
                    <header className="flex flex-wrap items-center justify-between gap-2">
                      <span className="font-mono text-xs font-semibold text-[#1E3A5F]">
                        #{ch.id}
                      </span>
                      <div className="flex flex-wrap gap-1.5">
                        {tags.map((tag) => (
                          <Badge key={tag.label} variant={tag.variant}>
                            {tag.label}
                          </Badge>
                        ))}
                      </div>
                    </header>

                    <div className="mt-2 flex flex-wrap gap-x-4 gap-y-1 text-xs text-[#545863]">
                      {parentChanged ? (
                        <span>
                          Padre:{" "}
                          <span className="font-mono">
                            {ch.old_parent || "(raíz)"} → {ch.new_parent || "(raíz)"}
                          </span>
                        </span>
                      ) : null}
                      {levelChanged ? (
                        <span>
                          Nivel:{" "}
                          <span className="font-mono">
                            H{ch.old_level} → H{ch.new_level}
                          </span>
                        </span>
                      ) : null}
                      {ch.old_pos !== ch.new_pos && !ch.added && !ch.removed ? (
                        <span>
                          Posición:{" "}
                          <span className="font-mono">
                            {ch.old_pos} → {ch.new_pos}
                          </span>
                        </span>
                      ) : null}
                    </div>

                    {canFetchBranchDocs ? (
                      <div className="mt-3 space-y-2 clause-prose text-[15px]">
                        {targetDocQuery.isLoading || sourceDocQuery.isLoading ? (
                          <Skeleton className="h-12 w-full" />
                        ) : (
                          <>
                            {oldClause && (ch.removed || ch.modified) ? (
                              <div className="space-y-1">
                                <div className="text-sm font-semibold text-[#7D1F1F]">
                                  <del className="lex-del">
                                    − {oldClause.normalized_heading}
                                  </del>
                                </div>
                                {oldClause.normalized_body ? (
                                  <p className="whitespace-pre-wrap">
                                    <del className="lex-del">
                                      − {oldClause.normalized_body}
                                    </del>
                                  </p>
                                ) : null}
                              </div>
                            ) : null}

                            {newClause && (ch.added || ch.modified) ? (
                              <div className="space-y-1">
                                <div className="text-sm font-semibold text-[#165435]">
                                  <ins className="lex-ins">
                                    + {newClause.normalized_heading}
                                  </ins>
                                </div>
                                {newClause.normalized_body ? (
                                  <p className="whitespace-pre-wrap">
                                    <ins className="lex-ins">
                                      + {newClause.normalized_body}
                                    </ins>
                                  </p>
                                ) : null}
                              </div>
                            ) : null}

                            {!ch.added && !ch.removed && !ch.modified && newClause ? (
                              <div className="text-sm text-[#1E2028]">
                                <span className="font-semibold">
                                  {newClause.normalized_heading}
                                </span>
                                {newClause.normalized_body ? (
                                  <p className="mt-1 whitespace-pre-wrap text-[#545863]">
                                    {newClause.normalized_body}
                                  </p>
                                ) : null}
                              </div>
                            ) : null}
                          </>
                        )}
                      </div>
                    ) : null}
                  </article>
                );
              })}
            </div>
          </section>
        ) : null}
      </CardContent>
    </Card>
  );
}

export function PRDiffTab({
  orgId,
  repoId,
  pr,
  activeRole,
  diff,
  loading,
  errorMessage,
  onOpenConflicts,
}: PRDiffTabProps) {
  if (loading) {
    return (
      <div className="space-y-3" aria-busy="true" aria-label="Cargando diff estructural">
        <Skeleton className="h-24 w-full" />
        <Skeleton className="h-44 w-full" />
      </div>
    );
  }

  if (errorMessage) {
    return (
      <Alert variant="danger" role="alert">
        <AlertTitle>No se pudo calcular el diff</AlertTitle>
        <AlertDescription>{errorMessage}</AlertDescription>
      </Alert>
    );
  }

  if (!diff) {
    return (
      <Alert variant="neutral">
        <AlertDescription>No hay información de cambios disponible.</AlertDescription>
      </Alert>
    );
  }

  const conflicts = diff.conflicts ?? [];
  const addedDocs = diff.added_docs ?? [];
  const removedDocs = diff.removed_docs ?? [];
  const modifiedDocs = diff.modified_docs ?? [];
  const noChanges =
    !diff.rules_changed &&
    addedDocs.length === 0 &&
    removedDocs.length === 0 &&
    modifiedDocs.length === 0 &&
    conflicts.length === 0;

  return (
    <div data-testid="pr-diff-tab" className="space-y-4">
      {pr.status !== "open" || pr.source_branch_missing ? (
        <Alert variant="info">
          <AlertTitle>Vista estructural histórica</AlertTitle>
          <AlertDescription>
            {pr.source_branch_missing
              ? "La rama origen ya no existe en el repositorio; se muestra el diff estructural completo sin consultar documentos por rama."
              : "Esta propuesta ya no está abierta; se muestra el diff estructural registrado."}
          </AlertDescription>
        </Alert>
      ) : null}

      {diff.has_conflicts && conflicts.length > 0 ? (
        <Alert variant="danger" role="alert">
          <div className="flex items-start gap-2">
            <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0" aria-hidden="true" />
            <div className="w-full space-y-3">
              <div>
                <AlertTitle>
                  Conflictos de fusión 3-way detectados ({conflicts.length})
                </AlertTitle>
                <AlertDescription className="space-y-2">
                  <p>
                    Resuelve estos conflictos visualmente en la web o desde la
                    CLI con{" "}
                    <code className="rounded bg-white/70 px-1 py-0.5 font-mono text-xs">
                      lexdag pr sync
                    </code>{" "}
                    y{" "}
                    <code className="rounded bg-white/70 px-1 py-0.5 font-mono text-xs">
                      lexdag commit --sign
                    </code>
                    .
                  </p>
                  {pr.status === "open" && canWriteRole(activeRole) && onOpenConflicts ? (
                    <Button type="button" size="sm" variant="outline" onClick={onOpenConflicts}>
                      <GitMerge className="h-3.5 w-3.5" aria-hidden="true" />
                      Resolver conflictos visualmente
                    </Button>
                  ) : null}
                </AlertDescription>
              </div>
              <div className="space-y-2">
                {conflicts.map((c, idx) => (
                  <div
                    key={`${c.doc_key}-${c.kind}-${c.target}-${idx}`}
                    className="rounded-md border border-[#D99B9B] bg-white p-3 text-xs text-[#1E2028]"
                  >
                    <div className="flex flex-wrap items-center gap-2">
                      <Badge variant="danger">{conflictKindLabel(c.kind)}</Badge>
                      <span className="font-mono font-semibold">
                        {c.doc_key || ".lexdag/rules.yaml"}
                      </span>
                      {c.target ? (
                        <span className="font-mono text-[#545863]">
                          objetivo: {c.target}
                        </span>
                      ) : null}
                    </div>
                    <dl className="mt-2 grid gap-2 sm:grid-cols-3">
                      <div className="rounded bg-[#F3EFE7] p-2">
                        <dt className="font-semibold text-[#545863]">Base (LCA)</dt>
                        <dd className="mt-0.5 whitespace-pre-wrap font-mono break-words">
                          {c.base || "—"}
                        </dd>
                      </div>
                      <div className="rounded bg-[#EAF4EE] p-2">
                        <dt className="font-semibold text-[#165435]">Nuestra rama (ours)</dt>
                        <dd className="mt-0.5 whitespace-pre-wrap font-mono break-words">
                          {c.ours || "—"}
                        </dd>
                      </div>
                      <div className="rounded bg-[#FAEDED] p-2">
                        <dt className="font-semibold text-[#7D1F1F]">Rama main (theirs)</dt>
                        <dd className="mt-0.5 whitespace-pre-wrap font-mono break-words">
                          {c.theirs || "—"}
                        </dd>
                      </div>
                    </dl>
                  </div>
                ))}
              </div>
            </div>
          </div>
        </Alert>
      ) : null}

      {diff.rules_changed ? (
        <Alert variant="warning">
          <div className="flex items-center gap-2">
            <Scale className="h-4 w-4 shrink-0" aria-hidden="true" />
            <AlertDescription className="mt-0">
              Se modificó el archivo de reglas interdocumento{" "}
              <code className="font-mono text-xs">.lexdag/rules.yaml</code>.
            </AlertDescription>
          </div>
        </Alert>
      ) : null}

      {addedDocs.length > 0 || removedDocs.length > 0 ? (
        <div className="grid gap-3 sm:grid-cols-2">
          {addedDocs.length > 0 ? (
            <Card className="border-[#8CC0A4] bg-[#EAF4EE]/60">
              <CardHeader className="pb-2">
                <CardTitle className="flex items-center gap-2 text-base text-[#165435]">
                  <FilePlus2 className="h-4 w-4" aria-hidden="true" />
                  Documentos añadidos ({addedDocs.length})
                </CardTitle>
              </CardHeader>
              <CardContent>
                <ul className="space-y-1 font-mono text-xs text-[#165435]">
                  {addedDocs.map((d) => (
                    <li key={d}>
                      <ins className="lex-ins">+ {d}</ins>
                    </li>
                  ))}
                </ul>
              </CardContent>
            </Card>
          ) : null}
          {removedDocs.length > 0 ? (
            <Card className="border-[#D99B9B] bg-[#FAEDED]/60">
              <CardHeader className="pb-2">
                <CardTitle className="flex items-center gap-2 text-base text-[#7D1F1F]">
                  <FileMinus2 className="h-4 w-4" aria-hidden="true" />
                  Documentos eliminados ({removedDocs.length})
                </CardTitle>
              </CardHeader>
              <CardContent>
                <ul className="space-y-1 font-mono text-xs text-[#7D1F1F]">
                  {removedDocs.map((d) => (
                    <li key={d}>
                      <del className="lex-del">− {d}</del>
                    </li>
                  ))}
                </ul>
              </CardContent>
            </Card>
          ) : null}
        </div>
      ) : null}

      {modifiedDocs.map((docDiff) => (
        <ModifiedDocCard
          key={docDiff.doc_key}
          orgId={orgId}
          repoId={repoId}
          pr={pr}
          docDiff={docDiff}
        />
      ))}

      {noChanges ? (
        <Alert variant="neutral">
          <AlertDescription>
            No se detectaron diferencias estructurales entre la rama origen y la base.
          </AlertDescription>
        </Alert>
      ) : null}
    </div>
  );
}
