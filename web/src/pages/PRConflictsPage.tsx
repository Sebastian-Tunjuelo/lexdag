import { useEffect, useMemo, useState, type FormEvent } from "react";
import { Link, useNavigate } from "@tanstack/react-router";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import {
  AlertTriangle,
  ArrowLeft,
  CheckCircle2,
  GitMerge,
  Trash2,
} from "lucide-react";
import {
  getBranchDocument,
  getBranchRules,
  getPR,
  getPRDiff,
  resolvePRSyncConflicts,
} from "@/lib/api/client";
import { conflictKindLabel, isApiProblemError } from "@/lib/api/errors";
import { useWorkspace } from "@/lib/workspace-context";
import { canWriteRole, cn, shortHash } from "@/lib/utils";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Field, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Skeleton } from "@/components/ui/skeleton";
import { CodeMirrorEditor } from "@/components/CodeMirrorEditor";
import {
  MarkdownSplitEditor,
  type MarkdownValidationState,
} from "@/components/MarkdownSplitEditor";

const RULES_KEY = ".lexdag/rules.yaml";

interface FileResolutionState {
  mode: "pending" | "edit" | "delete";
  content: string;
  valid: boolean;
  parseError: string | null;
}

interface PRConflictsPageProps {
  orgId: string;
  repoId: string;
  prId: string;
}

export function PRConflictsPage({ orgId, repoId, prId }: PRConflictsPageProps) {
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const { session } = useWorkspace();

  const activeRole = (session.memberships ?? []).find(
    (m) => m.organization_id === orgId,
  )?.role;
  const canWrite = canWriteRole(activeRole);

  const prQuery = useQuery({
    queryKey: ["pr-detail", orgId, repoId, prId],
    queryFn: () => getPR(orgId, repoId, prId),
  });

  const diffQuery = useQuery({
    queryKey: ["pr-diff", orgId, repoId, prId, prQuery.data?.head_commit_hash],
    queryFn: () => getPRDiff(orgId, repoId, prId),
    enabled: Boolean(prQuery.data),
  });

  const groupedFiles = useMemo(() => {
    const conflicts = diffQuery.data?.conflicts ?? [];
    const map = new Map<string, typeof conflicts>();
    for (const c of conflicts) {
      const key = c.doc_key || RULES_KEY;
      const list = map.get(key) ?? [];
      list.push(c);
      map.set(key, list);
    }
    return Array.from(map.entries()).sort(([a], [b]) => a.localeCompare(b));
  }, [diffQuery.data?.conflicts]);

  const [selectedFile, setSelectedFile] = useState<string | null>(null);
  const [resolutions, setResolutions] = useState<Record<string, FileResolutionState>>({});
  const [loadingSide, setLoadingSide] = useState<"ours" | "theirs" | null>(null);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [message, setMessage] = useState("");
  const [messageError, setMessageError] = useState<string | null>(null);
  const [submitError, setSubmitError] = useState<string | null>(null);
  const [isCASConflict, setIsCASConflict] = useState(false);
  const [submitting, setSubmitting] = useState(false);

  // Defensa adicional si el componente se reutiliza sin remontar (p. ej. pruebas sin router).
  useEffect(() => {
    setSelectedFile(null);
    setResolutions({});
    setLoadingSide(null);
    setLoadError(null);
    setMessage("");
    setMessageError(null);
    setSubmitError(null);
    setIsCASConflict(false);
    setSubmitting(false);
  }, [orgId, repoId, prId]);

  const activeFileKey =
    selectedFile && groupedFiles.some(([k]) => k === selectedFile)
      ? selectedFile
      : (groupedFiles[0]?.[0] ?? null);

  const activeConflicts =
    groupedFiles.find(([k]) => k === activeFileKey)?.[1] ?? [];
  const activeRes: FileResolutionState = activeFileKey
    ? (resolutions[activeFileKey] ?? {
        mode: "pending",
        content: "",
        valid: false,
        parseError: null,
      })
    : { mode: "pending", content: "", valid: false, parseError: null };

  const isRulesFile = activeFileKey === RULES_KEY;

  const resolvedCount = groupedFiles.filter(([k]) => {
    const r = resolutions[k];
    if (!r) return false;
    if (r.mode === "delete") return true;
    return r.mode === "edit" && r.valid && r.content.trim().length > 0;
  }).length;

  const allResolved =
    groupedFiles.length > 0 && resolvedCount === groupedFiles.length;

  const updateFileRes = (fileKey: string, patch: Partial<FileResolutionState>) => {
    setResolutions((prev) => {
      const current: FileResolutionState = prev[fileKey] ?? {
        mode: "pending",
        content: "",
        valid: false,
        parseError: null,
      };
      return {
        ...prev,
        [fileKey]: { ...current, ...patch },
      };
    });
  };

  const handleLoadSide = async (side: "ours" | "theirs") => {
    const pr = prQuery.data;
    if (!pr || !activeFileKey) return;
    const branch = side === "ours" ? pr.source_branch : pr.target_branch;
    setLoadingSide(side);
    setLoadError(null);
    try {
      if (isRulesFile) {
        const rulesSnap = await getBranchRules(orgId, repoId, branch);
        updateFileRes(activeFileKey, {
          mode: "edit",
          content: rulesSnap.rules_yaml,
          valid: rulesSnap.rules_yaml.trim().length > 0,
          parseError: null,
        });
      } else {
        const docSnap = await getBranchDocument(
          orgId,
          repoId,
          branch,
          activeFileKey,
        );
        setResolutions((prev) => {
          const current = prev[activeFileKey];
          const unchangedValid =
            current?.mode === "edit" && current.content === docSnap.raw_markdown;
          return {
            ...prev,
            [activeFileKey]: {
              mode: "edit",
              content: docSnap.raw_markdown,
              valid: unchangedValid ? current.valid : false,
              parseError: unchangedValid ? current.parseError : null,
            },
          };
        });
      }
    } catch (err) {
      if (isApiProblemError(err)) {
        setLoadError(
          `No se pudo cargar ${side} (${branch}): ${err.detail}`,
        );
      } else {
        setLoadError(`Error al cargar la versión ${side} desde ${branch}.`);
      }
    } finally {
      setLoadingSide(null);
    }
  };

  const handleValidationChange = (v: MarkdownValidationState) => {
    if (!activeFileKey || isRulesFile) return;
    if (activeRes.mode === "delete") return;
    if (activeRes.mode !== "edit") return;
    if (activeRes.valid === v.valid && activeRes.parseError === v.errorDetail) {
      return;
    }
    updateFileRes(activeFileKey, {
      valid: v.valid,
      parseError: v.errorDetail,
    });
  };

  const handleConfirmResolve = async (e: FormEvent) => {
    e.preventDefault();
    const diff = diffQuery.data;
    if (!diff || !allResolved) return;

    const msg = message.trim();
    if (!msg || msg.length > 500) {
      setMessageError(
        "Escribe un mensaje de confirmación de 1 a 500 caracteres (sin PII).",
      );
      return;
    }

    const documents: { markdown: string }[] = [];
    const deletedDocKeys: string[] = [];
    let rulesYAML: string | undefined;
    let deleteRules = false;

    for (const [fileKey] of groupedFiles) {
      const r = resolutions[fileKey];
      if (!r) continue;
      if (fileKey === RULES_KEY) {
        if (r.mode === "delete") deleteRules = true;
        else rulesYAML = r.content;
      } else {
        if (r.mode === "delete") deletedDocKeys.push(fileKey);
        else documents.push({ markdown: r.content });
      }
    }

    setMessageError(null);
    setSubmitError(null);
    setIsCASConflict(false);
    setSubmitting(true);
    try {
      await resolvePRSyncConflicts(orgId, repoId, prId, {
        expected_source_head: diff.source_head_hash,
        expected_target_head: diff.target_head_hash,
        message: msg,
        documents,
        deleted_doc_keys: deletedDocKeys,
        rules_yaml: rulesYAML,
        delete_rules: deleteRules,
      });

      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ["pr-detail", orgId, repoId, prId] }),
        queryClient.invalidateQueries({ queryKey: ["pr-diff", orgId, repoId, prId] }),
        queryClient.invalidateQueries({ queryKey: ["prs", orgId, repoId] }),
        queryClient.invalidateQueries({ queryKey: ["branches", orgId, repoId] }),
        queryClient.invalidateQueries({ queryKey: ["branch-tree", orgId, repoId] }),
        queryClient.invalidateQueries({ queryKey: ["branch-doc", orgId, repoId] }),
        queryClient.invalidateQueries({ queryKey: ["branch-rules", orgId, repoId] }),
        queryClient.invalidateQueries({ queryKey: ["commits", orgId, repoId] }),
      ]);

      void navigate({
        to: "/orgs/$orgId/repos/$repoId/prs/$prId",
        params: { orgId, repoId, prId },
        search: { resolved: "1" },
      });
    } catch (err) {
      if (isApiProblemError(err)) {
        setSubmitError(err.detail);
        setIsCASConflict(err.status === 409 && err.code === "NON_FAST_FORWARD");
      } else {
        setSubmitError("No fue posible confirmar la resolución de conflictos.");
      }
    } finally {
      setSubmitting(false);
    }
  };

  if (prQuery.isLoading || diffQuery.isLoading) {
    return (
      <main className="mx-auto max-w-[1440px] px-4 py-6 sm:px-6 space-y-4">
        <Skeleton className="h-16 w-full" />
        <Skeleton className="h-64 w-full" />
      </main>
    );
  }

  const pr = prQuery.data;
  const diff = diffQuery.data;

  if (!pr || !diff) {
    return (
      <main className="mx-auto max-w-[1440px] px-4 py-6 sm:px-6">
        <Alert variant="danger" role="alert">
          <AlertTitle>No se pudieron cargar los conflictos</AlertTitle>
          <AlertDescription className="space-y-3">
            <p>
              {isApiProblemError(prQuery.error)
                ? prQuery.error.detail
                : isApiProblemError(diffQuery.error)
                  ? diffQuery.error.detail
                  : "Error al consultar la propuesta de cambio."}
            </p>
            <Button asChild variant="outline" size="sm">
              <Link
                to="/orgs/$orgId/repos/$repoId/prs/$prId"
                params={{ orgId, repoId, prId }}
                search={{}}
              >
                Volver a la propuesta
              </Link>
            </Button>
          </AlertDescription>
        </Alert>
      </main>
    );
  }

  return (
    <main data-testid="pr-conflicts-page" className="mx-auto max-w-[1440px] px-4 py-6 sm:px-6 space-y-5">
      <header className="flex flex-wrap items-start justify-between gap-4 rounded-lg border border-[#C8C0B2] bg-white p-5">
        <div className="space-y-1.5">
          <Button asChild variant="ghost" size="sm" className="-ml-2 mb-1">
            <Link
              to="/orgs/$orgId/repos/$repoId/prs/$prId"
              params={{ orgId, repoId, prId }}
              search={{}}
            >
              <ArrowLeft className="h-3.5 w-3.5" aria-hidden="true" />
              Volver a PR #{pr.pr_number}
            </Link>
          </Button>
          <h1 className="font-serif text-2xl font-semibold text-[#1E2028]">
            Resolución visual de conflictos — PR #{pr.pr_number}: {pr.title}
          </h1>
          <p className="text-xs text-[#545863]">
            Rama origen{" "}
            <code className="font-mono text-[#1E2028]">{pr.source_branch}</code> (
            {shortHash(diff.source_head_hash, 10)}) ↔{" "}
            <code className="font-mono text-[#1E2028]">{pr.target_branch}</code> (
            {shortHash(diff.target_head_hash, 10)}). Se emitirá un commit de 2
            padres con <code className="font-mono">is_pure_sync: false</code>{" "}
            (requiere nueva aprobación independiente, D-10).
          </p>
        </div>

        <Badge variant={allResolved ? "success" : "warning"}>
          {allResolved ? (
            <CheckCircle2 className="h-3.5 w-3.5" aria-hidden="true" />
          ) : (
            <AlertTriangle className="h-3.5 w-3.5" aria-hidden="true" />
          )}
          Resueltos {resolvedCount} de {groupedFiles.length} archivos
        </Badge>
      </header>

      {!canWrite || pr.status !== "open" ? (
        <Alert variant="warning">
          <AlertTitle>Resolución no disponible</AlertTitle>
          <AlertDescription>
            Solo los usuarios con permisos de escritura pueden resolver
            conflictos en una propuesta abierta.
          </AlertDescription>
        </Alert>
      ) : groupedFiles.length === 0 ? (
        <Alert variant="success">
          <AlertTitle>Sin conflictos pendientes</AlertTitle>
          <AlertDescription className="space-y-3">
            <p>
              Esta propuesta no presenta conflictos 3-way merge con{" "}
              <code className="font-mono">{pr.target_branch}</code>. Puedes
              volver al detalle de la propuesta para sincronizar o fusionar.
            </p>
            <Button asChild size="sm" variant="outline">
              <Link
                to="/orgs/$orgId/repos/$repoId/prs/$prId"
                params={{ orgId, repoId, prId }}
                search={{}}
              >
                Volver a la propuesta
              </Link>
            </Button>
          </AlertDescription>
        </Alert>
      ) : (
        <form onSubmit={(e) => void handleConfirmResolve(e)} className="space-y-5">
          {submitError ? (
            <Alert variant="danger" role="alert" aria-live="assertive">
              <AlertTriangle className="h-4 w-4" aria-hidden="true" />
              <AlertTitle>
                {isCASConflict
                  ? "Conflicto de concurrencia (409 NON_FAST_FORWARD)"
                  : "No se pudo confirmar la resolución"}
              </AlertTitle>
              <AlertDescription className="space-y-2">
                <p>{submitError}</p>
                <p className="text-xs">
                  El contenido editado permanece intacto en pantalla.
                </p>
                {isCASConflict ? (
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    onClick={() => {
                      void prQuery.refetch();
                      void diffQuery.refetch();
                    }}
                  >
                    Recargar cabezas vigentes
                  </Button>
                ) : null}
              </AlertDescription>
            </Alert>
          ) : null}

          <div className="grid grid-cols-1 gap-5 lg:grid-cols-[260px_minmax(0,1fr)]">
            <aside className="rounded-lg border border-[#C8C0B2] bg-[#F3EFE7] p-3 space-y-2">
              <p className="px-1 text-xs font-semibold tracking-wider text-[#545863] uppercase">
                Archivos en conflicto ({groupedFiles.length})
              </p>
              <ul className="space-y-1">
                {groupedFiles.map(([fileKey, conflicts]) => {
                  const r = resolutions[fileKey];
                  const ready =
                    r &&
                    (r.mode === "delete" ||
                      (r.mode === "edit" && r.valid && r.content.trim().length > 0));
                  const hasErr = Boolean(r?.parseError);
                  const isActive = fileKey === activeFileKey;
                  return (
                    <li key={fileKey}>
                      <button
                        type="button"
                        onClick={() => setSelectedFile(fileKey)}
                        className={cn(
                          "w-full cursor-pointer rounded-md px-2.5 py-2 text-left transition-colors",
                          isActive
                            ? "border border-[#1E3A5F]/30 bg-white text-[#1E2028]"
                            : "hover:bg-[#E8E1D4] text-[#1E2028]",
                        )}
                      >
                        <div className="font-mono text-xs font-semibold truncate">
                          {fileKey}
                        </div>
                        <div className="mt-1 flex items-center justify-between gap-1">
                          <span className="text-[11px] text-[#545863]">
                            {conflicts.length} conflicto(s)
                          </span>
                          <Badge
                            variant={
                              ready ? "success" : hasErr ? "danger" : "warning"
                            }
                            className="text-[10px]"
                          >
                            {ready
                              ? r.mode === "delete"
                                ? "Eliminar"
                                : "Listo"
                              : hasErr
                                ? "Error Go"
                                : "Pendiente"}
                          </Badge>
                        </div>
                      </button>
                    </li>
                  );
                })}
              </ul>
            </aside>

            {activeFileKey ? (
              <div className="min-w-0 space-y-4">
                <Card>
                  <CardHeader className="border-b border-[#EFEAE0] pb-3">
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <CardTitle className="font-mono text-lg">
                        {activeFileKey}
                      </CardTitle>
                      <div className="flex flex-wrap gap-2">
                        <Button
                          type="button"
                          variant="outline"
                          size="sm"
                          disabled={loadingSide !== null}
                          onClick={() => void handleLoadSide("ours")}
                        >
                          {loadingSide === "ours"
                            ? "Cargando ours…"
                            : "Cargar versión de nuestra rama (ours)"}
                        </Button>
                        <Button
                          type="button"
                          variant="outline"
                          size="sm"
                          disabled={loadingSide !== null}
                          onClick={() => void handleLoadSide("theirs")}
                        >
                          {loadingSide === "theirs"
                            ? "Cargando theirs…"
                            : "Cargar versión de main (theirs)"}
                        </Button>
                        <Button
                          type="button"
                          variant={
                            activeRes.mode === "delete" ? "destructive" : "outline"
                          }
                          size="sm"
                          onClick={() =>
                            updateFileRes(activeFileKey, {
                              mode: "delete",
                              valid: true,
                              parseError: null,
                            })
                          }
                        >
                          <Trash2 className="h-3.5 w-3.5" aria-hidden="true" />
                          Marcar para eliminación
                        </Button>
                      </div>
                    </div>
                  </CardHeader>

                  <CardContent className="space-y-4 pt-4">
                    {loadError ? (
                      <Alert variant="danger" role="alert">
                        <AlertDescription>{loadError}</AlertDescription>
                      </Alert>
                    ) : null}

                    {/* Bloques Base / ours / theirs en texto escapado plano (sin diff3 intra-cláusula, D-05) */}
                    <div className="space-y-3">
                      {activeConflicts.map((c, idx) => (
                        <div
                          data-testid="conflict-card"
                          key={`${c.doc_key}-${c.kind}-${c.target}-${idx}`}
                          className="rounded-md border border-[#D99B9B] bg-[#FAF8F4] p-3 text-xs"
                        >
                          <div className="flex flex-wrap items-center gap-2">
                            <Badge variant="danger">
                              {conflictKindLabel(c.kind)}
                            </Badge>
                            {c.target ? (
                              <span className="font-mono text-[#545863]">
                                objetivo: {c.target}
                              </span>
                            ) : null}
                          </div>
                          <dl className="mt-2 grid gap-2 md:grid-cols-3">
                            <div className="rounded bg-[#EFEAE0] p-2.5">
                              <dt className="font-semibold text-[#545863]">
                                Base (LCA)
                              </dt>
                              <dd className="mt-1 whitespace-pre-wrap break-words font-mono text-[#1E2028]">
                                {c.base || "—"}
                              </dd>
                            </div>
                            <div className="rounded bg-[#EAF4EE] p-2.5">
                              <dt className="font-semibold text-[#165435]">
                                Nuestra rama (ours)
                              </dt>
                              <dd className="mt-1 whitespace-pre-wrap break-words font-mono text-[#1E2028]">
                                {c.ours || "—"}
                              </dd>
                            </div>
                            <div className="rounded bg-[#FAEDED] p-2.5">
                              <dt className="font-semibold text-[#7D1F1F]">
                                Rama main (theirs)
                              </dt>
                              <dd className="mt-1 whitespace-pre-wrap break-words font-mono text-[#1E2028]">
                                {c.theirs || "—"}
                              </dd>
                            </div>
                          </dl>
                        </div>
                      ))}
                    </div>

                    {activeRes.mode === "delete" ? (
                      <Alert variant="warning">
                        <AlertTitle>Marcado para eliminación</AlertTitle>
                        <AlertDescription className="space-y-2">
                          <p>
                            Al confirmar la resolución,{" "}
                            <code className="font-mono">{activeFileKey}</code> se
                            eliminará explícitamente en el commit de 2 padres.
                          </p>
                          <Button
                            type="button"
                            variant="outline"
                            size="sm"
                            onClick={() =>
                              updateFileRes(activeFileKey, {
                                mode: "pending",
                                valid: false,
                              })
                            }
                          >
                            Deshacer eliminación
                          </Button>
                        </AlertDescription>
                      </Alert>
                    ) : isRulesFile ? (
                      <div className="space-y-2">
                        <p className="text-xs font-semibold tracking-wider text-[#545863] uppercase">
                          YAML final para .lexdag/rules.yaml
                        </p>
                        <CodeMirrorEditor
                          key={activeFileKey}
                          value={activeRes.content}
                          onChange={(next) =>
                            updateFileRes(activeFileKey, {
                              mode: "edit",
                              content: next,
                              valid: next.trim().length > 0,
                              parseError: null,
                            })
                          }
                          language="yaml"
                          ariaLabel="Editor YAML de resolución de reglas"
                          minHeight="260px"
                        />
                      </div>
                    ) : (
                      <MarkdownSplitEditor
                        key={activeFileKey}
                        value={activeRes.content}
                        onChange={(next) =>
                          updateFileRes(activeFileKey, {
                            mode: "edit",
                            content: next,
                            valid: false,
                            parseError: null,
                          })
                        }
                        ariaLabel={`Editor de resolución para ${activeFileKey}`}
                        minHeight="320px"
                        onValidationChange={handleValidationChange}
                      />
                    )}
                  </CardContent>
                </Card>
              </div>
            ) : null}
          </div>

          <div className="rounded-lg border border-[#C8C0B2] bg-white p-4 space-y-3">
            <Field>
              <FieldLabel htmlFor="resolve-commit-msg">
                Mensaje de confirmación de la resolución (sin PII)
              </FieldLabel>
              <Input
                id="resolve-commit-msg"
                placeholder="Ejemplo: Reconciliar cambios de SLA con main"
                value={message}
                onChange={(e) => {
                  setMessage(e.target.value);
                  if (messageError) setMessageError(null);
                }}
                maxLength={500}
                aria-invalid={Boolean(messageError)}
              />
              {messageError ? <FieldError>{messageError}</FieldError> : null}
            </Field>
            <div className="flex flex-wrap items-center justify-between gap-2">
              <p className="text-xs text-[#545863]">
                El commit resultante tendrá 2 padres y{" "}
                <code className="font-mono">is_pure_sync: false</code>; inhabilita
                tu autoaprobación en Compuerta 2 (D-10).
              </p>
              <Button
                data-testid="conflict-resolve-submit"
                type="submit"
                disabled={submitting || !allResolved || !message.trim()}
              >
                <GitMerge className="h-3.5 w-3.5" aria-hidden="true" />
                {submitting
                  ? "Confirmando resolución…"
                  : "Confirmar resolución y sincronizar"}
              </Button>
            </div>
          </div>
        </form>
      )}
    </main>
  );
}
