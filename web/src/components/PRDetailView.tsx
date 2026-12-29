import { useEffect, useRef, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import {
  AlertTriangle,
  GitBranch,
  GitMerge,
  RefreshCw,
  Terminal,
  XCircle,
} from "lucide-react";
import {
  createPRReview,
  getPR,
  getPRDiff,
  mergePR,
  retryPRChecks,
  syncPR,
  updatePR,
  type MergePRResponse,
  type PRDetail,
  type ReviewDecision,
} from "@/lib/api/client";
import {
  conflictKindLabel,
  isApiProblemError,
  type GateFailureDetail,
  type TreeConflictDetail,
} from "@/lib/api/errors";
import { canWriteRole, formatDateTime, prStatusLabel, shortHash } from "@/lib/utils";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import {
  AlertDialog,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { CopyButton } from "@/components/CopyButton";
import { MergeGatesBar } from "@/components/MergeGatesBar";
import { PRChecksTab } from "@/components/PRChecksTab";
import { PRCitationsTab } from "@/components/PRCitationsTab";
import { PRDiffTab } from "@/components/PRDiffTab";
import { PRGovernanceTab } from "@/components/PRGovernanceTab";

interface PRDetailViewProps {
  orgId: string;
  repoId: string;
  prId: string;
  activeRole?: string;
  resolvedNotice?: boolean;
  onOpenConflicts?: () => void;
  onResetPRSelection: () => void;
}

const MAX_POLL_FAILURES = 3;
const MAX_POLL_ATTEMPTS = 20;

function computePollDelayMs(attempts: number): number {
  if (attempts < 4) return 5000;
  if (attempts < 10) return 10000;
  return 20000;
}

function shouldPollChecks(pr: PRDetail | undefined): boolean {
  if (!pr || pr.status !== "open") return false;
  const checks = pr.checks ?? [];
  return checks.some((c) => c.status === "pending" || c.status === "running");
}

function statusBadgeVariant(status: string) {
  switch (status) {
    case "open":
      return "info" as const;
    case "merged":
      return "success" as const;
    default:
      return "neutral" as const;
  }
}

export function PRDetailView({
  orgId,
  repoId,
  prId,
  activeRole,
  resolvedNotice = false,
  onOpenConflicts,
  onResetPRSelection,
}: PRDetailViewProps) {
  const queryClient = useQueryClient();

  const [activeTab, setActiveTab] = useState("diff");
  const [syncPending, setSyncPending] = useState(false);
  const [syncNotice, setSyncNotice] = useState<string | null>(null);
  const [syncError, setSyncError] = useState<string | null>(null);
  const [syncConflicts, setSyncConflicts] = useState<TreeConflictDetail[]>([]);
  const [closeOpen, setCloseOpen] = useState(false);
  const [closing, setClosing] = useState(false);
  const [closeError, setCloseError] = useState<string | null>(null);

  const [retryPending, setRetryPending] = useState(false);
  const [retryError, setRetryError] = useState<string | null>(null);
  const [retrySuccess, setRetrySuccess] = useState<string | null>(null);

  const [reviewPending, setReviewPending] = useState(false);
  const [reviewError, setReviewError] = useState<string | null>(null);
  const [reviewErrorStatus, setReviewErrorStatus] = useState<number | undefined>();
  const [reviewSuccess, setReviewSuccess] = useState<string | null>(null);

  const [mergePending, setMergePending] = useState(false);
  const [mergeError, setMergeError] = useState<string | null>(null);
  const [mergeFailedGates, setMergeFailedGates] = useState<GateFailureDetail[]>([]);
  const [mergeConflicts, setMergeConflicts] = useState<TreeConflictDetail[]>([]);
  const [mergeResult, setMergeResult] = useState<MergePRResponse | null>(null);
  const pollAttemptsRef = useRef(0);
  const consecutivePollFailuresRef = useRef(0);
  const [pollPausedReason, setPollPausedReason] = useState<"errors" | "limit" | null>(null);

  // Reinicia mensajes transitorios al cambiar de PR.
  useEffect(() => {
    setSyncNotice(null);
    setSyncError(null);
    setSyncConflicts([]);
    setRetryError(null);
    setRetrySuccess(null);
    setReviewError(null);
    setReviewErrorStatus(undefined);
    setReviewSuccess(null);
    setMergeError(null);
    setMergeFailedGates([]);
    setMergeConflicts([]);
    setMergeResult(null);
    pollAttemptsRef.current = 0;
    consecutivePollFailuresRef.current = 0;
    setPollPausedReason(null);
  }, [orgId, repoId, prId]);

  const prQuery = useQuery({
    queryKey: ["pr-detail", orgId, repoId, prId],
    queryFn: async () => {
      const existing = queryClient.getQueryData<PRDetail>(["pr-detail", orgId, repoId, prId]);
      if (pollAttemptsRef.current > 0 || shouldPollChecks(existing)) {
        pollAttemptsRef.current += 1;
      }
      try {
        const res = await getPR(orgId, repoId, prId);
        consecutivePollFailuresRef.current = 0;
        return res;
      } catch (err) {
        consecutivePollFailuresRef.current += 1;
        throw err;
      }
    },
    refetchInterval: (query) => {
      if (!shouldPollChecks(query.state.data)) return false;
      if (consecutivePollFailuresRef.current >= MAX_POLL_FAILURES) return false;
      if (pollAttemptsRef.current >= MAX_POLL_ATTEMPTS) return false;
      return computePollDelayMs(pollAttemptsRef.current);
    },
  });

  // Reinicia backoff de polling al avanzar el head del PR.
  const currentHeadHash = prQuery.data?.head_commit_hash;
  useEffect(() => {
    pollAttemptsRef.current = 0;
    consecutivePollFailuresRef.current = 0;
    setPollPausedReason(null);
  }, [currentHeadHash]);

  // Refleja si el polling automático se detuvo por errores consecutivos o límite de intentos.
  useEffect(() => {
    const hasPending = shouldPollChecks(prQuery.data);
    let nextReason: "errors" | "limit" | null = null;
    if (hasPending && consecutivePollFailuresRef.current >= MAX_POLL_FAILURES) {
      nextReason = "errors";
    } else if (hasPending && pollAttemptsRef.current >= MAX_POLL_ATTEMPTS) {
      nextReason = "limit";
    }
    setPollPausedReason((prev) => (prev === nextReason ? prev : nextReason));
  }, [prQuery.data, prQuery.failureCount, prQuery.dataUpdatedAt, prQuery.errorUpdatedAt]);

  const diffQuery = useQuery({
    queryKey: ["pr-diff", orgId, repoId, prId, prQuery.data?.head_commit_hash],
    queryFn: () => getPRDiff(orgId, repoId, prId),
    enabled: Boolean(prQuery.data),
  });

  const invalidatePR = async () => {
    await Promise.all([
      queryClient.invalidateQueries({ queryKey: ["pr-detail", orgId, repoId, prId] }),
      queryClient.invalidateQueries({ queryKey: ["pr-diff", orgId, repoId, prId] }),
      queryClient.invalidateQueries({ queryKey: ["prs", orgId, repoId] }),
      queryClient.invalidateQueries({ queryKey: ["branches", orgId, repoId] }),
      queryClient.invalidateQueries({ queryKey: ["commits", orgId, repoId] }),
    ]);
  };

  const handleRefresh = () => {
    pollAttemptsRef.current = 0;
    consecutivePollFailuresRef.current = 0;
    setPollPausedReason(null);
    void invalidatePR();
  };

  const handleSync = async () => {
    setSyncPending(true);
    setSyncNotice(null);
    setSyncError(null);
    setSyncConflicts([]);
    try {
      const res = await syncPR(orgId, repoId, prId);
      if (res.synced) {
        setSyncNotice(
          `Rama sincronizada con main (nuevo head ${shortHash(res.commit_hash, 12)}). Esta actualización exige una nueva aprobación humana antes de fusionar.`,
        );
      } else {
        setSyncNotice("La rama origen ya estaba al día respecto a main.");
      }
      await invalidatePR();
    } catch (err) {
      if (isApiProblemError(err)) {
        setSyncError(err.detail);
        if (err.conflicts.length > 0) {
          setSyncConflicts(err.conflicts);
        }
      } else {
        setSyncError("No fue posible sincronizar la rama con main.");
      }
    } finally {
      setSyncPending(false);
    }
  };

  const handleRetryChecks = async () => {
    setRetryPending(true);
    setRetryError(null);
    setRetrySuccess(null);
    try {
      const res = await retryPRChecks(orgId, repoId, prId);
      setRetrySuccess(
        res.all_resolved
          ? "Verificaciones re-ejecutadas y resueltas para el par vigente."
          : "Verificaciones re-ejecutadas; todavía existen checks pendientes o con hallazgos.",
      );
      await invalidatePR();
    } catch (err) {
      if (isApiProblemError(err)) {
        setRetryError(err.detail);
      } else {
        setRetryError("No se pudieron re-ejecutar las verificaciones.");
      }
    } finally {
      setRetryPending(false);
    }
  };

  const handleSubmitReview = async (
    decision: ReviewDecision,
    comment: string,
  ): Promise<boolean> => {
    const pr = prQuery.data;
    if (!pr) return false;
    setReviewPending(true);
    setReviewError(null);
    setReviewErrorStatus(undefined);
    setReviewSuccess(null);
    try {
      await createPRReview(orgId, repoId, prId, {
        commit_hash: pr.head_commit_hash,
        decision,
        comment,
      });
      setReviewSuccess(
        decision === "approved"
          ? "Aprobación humana registrada sobre el head vigente."
          : "Solicitud de cambios registrada sobre el head vigente.",
      );
      await invalidatePR();
      return true;
    } catch (err) {
      if (isApiProblemError(err)) {
        setReviewError(err.detail);
        setReviewErrorStatus(err.status);
      } else {
        setReviewError("No fue posible registrar la revisión.");
      }
      return false;
    } finally {
      setReviewPending(false);
    }
  };

  const handleConfirmMerge = async (message: string): Promise<boolean> => {
    setMergePending(true);
    setMergeError(null);
    setMergeFailedGates([]);
    setMergeConflicts([]);
    try {
      const res = await mergePR(orgId, repoId, prId, message);
      setMergeResult(res);
      await invalidatePR();
      return true;
    } catch (err) {
      if (isApiProblemError(err)) {
        setMergeError(err.detail);
        setMergeFailedGates(err.failedGates);
        setMergeConflicts(err.conflicts);
      } else {
        setMergeError("No fue posible fusionar la propuesta en main.");
      }
      await invalidatePR();
      return false;
    } finally {
      setMergePending(false);
    }
  };

  if (prQuery.isLoading) {
    return (
      <div className="space-y-4" aria-busy="true" aria-label="Cargando detalle de propuesta">
        <Skeleton className="h-24 w-full" />
        <Skeleton className="h-20 w-full" />
        <Skeleton className="h-64 w-full" />
      </div>
    );
  }

  if (
    prQuery.isError &&
    (!prQuery.data ||
      (isApiProblemError(prQuery.error) && prQuery.error.status === 404))
  ) {
    const err = prQuery.error;
    const is404 = isApiProblemError(err) && err.status === 404;
    return (
      <Alert variant="danger" role="alert">
        <AlertTitle>
          {is404
            ? "Propuesta de cambio no encontrada"
            : "Error al cargar la propuesta"}
        </AlertTitle>
        <AlertDescription className="space-y-3">
          <p>
            {isApiProblemError(err)
              ? err.detail
              : "No fue posible consultar el detalle de la propuesta."}
          </p>
          <Button variant="outline" size="sm" onClick={onResetPRSelection}>
            Volver al listado válido
          </Button>
        </AlertDescription>
      </Alert>
    );
  }

  const pr = prQuery.data;
  if (!pr) return null;

  const handleConfirmClose = async () => {
    setCloseError(null);
    setClosing(true);
    try {
      await updatePR(orgId, repoId, prId, { status: "closed" });
      setCloseOpen(false);
      await invalidatePR();
    } catch (err) {
      if (isApiProblemError(err)) {
        setCloseError(err.detail);
      } else {
        setCloseError("No fue posible cerrar la propuesta de cambio.");
      }
    } finally {
      setClosing(false);
    }
  };

  const canSync = pr.status === "open" && canWriteRole(activeRole);

  return (
    <section
      data-testid="pr-detail-view"
      aria-label={`Propuesta de cambio #${pr.pr_number}`}
      className="space-y-4"
    >
      <header className="rounded-lg border border-[#C8C0B2] bg-white p-5 shadow-[0_1px_2px_rgba(30,32,40,0.04)]">
        <div className="flex flex-wrap items-start justify-between gap-3">
          <div className="space-y-1.5">
            <div className="flex flex-wrap items-center gap-2">
              <span className="font-mono text-sm text-[#545863]">
                #{pr.pr_number}
              </span>
              <Badge data-testid="pr-status-badge" variant={statusBadgeVariant(pr.status)}>
                {prStatusLabel(pr.status)}
              </Badge>
              <span className="inline-flex items-center gap-1 rounded bg-[#F3EFE7] px-2 py-0.5 font-mono text-xs text-[#1E2028]">
                <GitBranch className="h-3 w-3 text-[#545863]" aria-hidden="true" />
                {pr.source_branch} → {pr.target_branch}
              </span>
            </div>
            <h1 className="font-serif text-2xl font-semibold tracking-tight text-[#1E2028]">
              {pr.title}
            </h1>
            {pr.description ? (
              <p className="max-w-[75ch] text-sm leading-relaxed text-[#545863]">
                {pr.description}
              </p>
            ) : null}
          </div>

          <div className="flex flex-wrap items-center gap-2">
            <Button
              variant="outline"
              size="sm"
              onClick={handleRefresh}
              disabled={prQuery.isFetching}
            >
              <RefreshCw
                className={`h-3.5 w-3.5 ${prQuery.isFetching ? "animate-spin" : ""}`}
                aria-hidden="true"
              />
              Actualizar
            </Button>
            {canSync ? (
              <>
                <Button
                  data-testid="pr-sync-button"
                  variant="secondary"
                  size="sm"
                  onClick={() => void handleSync()}
                  disabled={syncPending}
                >
                  <GitBranch className="h-3.5 w-3.5" aria-hidden="true" />
                  {syncPending ? "Sincronizando…" : "Sincronizar con main"}
                </Button>
                <Button
                  data-testid="pr-close-button"
                  variant="outline"
                  size="sm"
                  className="text-[#9B2C2C] hover:text-[#7D1F1F]"
                  onClick={() => setCloseOpen(true)}
                >
                  <XCircle className="h-3.5 w-3.5" aria-hidden="true" />
                  Cerrar propuesta
                </Button>
              </>
            ) : null}
          </div>
        </div>

        <div className="mt-3 flex flex-wrap items-center gap-x-4 gap-y-1 border-t border-[#EFEAE0] pt-3 text-xs text-[#545863]">
          <span className="inline-flex items-center gap-1">
            Head vigente:{" "}
            <code className="font-mono text-[#1E2028]" title={pr.head_commit_hash}>
              {shortHash(pr.head_commit_hash, 12)}
            </code>
            <CopyButton
              value={pr.head_commit_hash}
              label="Copiar head_commit_hash"
            />
          </span>
          <span>Actualizada: {formatDateTime(pr.updated_at)}</span>
        </div>
      </header>

      {resolvedNotice ? (
        <Alert variant="success" aria-live="polite">
          <AlertTitle>Conflictos resueltos en el Merkle DAG</AlertTitle>
          <AlertDescription>
            Se registró un commit de 2 padres con{" "}
            <code className="font-mono">is_pure_sync: false</code>. La Compuerta
            3 quedó desbloqueada y el nuevo head exige aprobación de un
            aprobador elegible (D-10).
          </AlertDescription>
        </Alert>
      ) : null}

      {syncNotice ? (
        <Alert variant="info" aria-live="polite">
          <AlertDescription>{syncNotice}</AlertDescription>
        </Alert>
      ) : null}

      {syncError ? (
        <Alert variant="danger" role="alert" aria-live="assertive">
          <div className="flex items-start gap-2">
            <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0" aria-hidden="true" />
            <div className="w-full space-y-2">
              <AlertTitle>
                {syncConflicts.length > 0
                  ? "Conflicto al sincronizar con main (409 MERGE_CONFLICT)"
                  : "Error al sincronizar con main"}
              </AlertTitle>
              <AlertDescription className="space-y-3">
                <p>{syncError}</p>
                {syncConflicts.length > 0 ? (
                  <>
                    <div className="space-y-2">
                      {syncConflicts.map((c, idx) => (
                        <div
                          key={`${c.doc_key}-${c.kind}-${c.target}-${idx}`}
                          className="rounded-md border border-[#D99B9B] bg-white p-3 text-xs text-[#1E2028]"
                        >
                          <div className="flex flex-wrap items-center gap-2">
                            <Badge variant="danger">
                              {conflictKindLabel(c.kind)}
                            </Badge>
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
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <p className="flex items-center gap-1.5 text-xs">
                        <Terminal className="h-3.5 w-3.5 shrink-0" aria-hidden="true" />
                        <span>
                          También puedes resolver en CLI con{" "}
                          <code className="font-mono">lexdag pr sync</code> y{" "}
                          <code className="font-mono">lexdag commit --sign</code>.
                        </span>
                      </p>
                      {canSync && onOpenConflicts ? (
                        <Button data-testid="pr-open-conflicts-button" type="button" size="sm" variant="outline" onClick={onOpenConflicts}>
                          <GitMerge className="h-3.5 w-3.5" aria-hidden="true" />
                          Resolver conflictos visualmente
                        </Button>
                      ) : null}
                    </div>
                  </>
                ) : null}
              </AlertDescription>
            </div>
          </div>
        </Alert>
      ) : null}

      {pollPausedReason ? (
        <Alert
          variant="warning"
          role="status"
          data-testid="pr-polling-paused-alert"
        >
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div>
              <AlertTitle>Actualización automática pausada</AlertTitle>
              <AlertDescription>
                {pollPausedReason === "errors"
                  ? "Se detuvo la consulta periódica de verificaciones tras varios errores consecutivos del servidor."
                  : "Se alcanzó el límite de intentos automáticos mientras existen verificaciones en curso."}
              </AlertDescription>
            </div>
            <Button
              type="button"
              variant="outline"
              size="sm"
              onClick={handleRefresh}
            >
              <RefreshCw className="h-3.5 w-3.5" aria-hidden="true" />
              Actualizar ahora
            </Button>
          </div>
        </Alert>
      ) : null}

      <MergeGatesBar gates={pr.gates} prStatus={pr.status} />

      <Tabs value={activeTab} onValueChange={setActiveTab}>
        <TabsList>
          <TabsTrigger data-testid="pr-tab-diff" value="diff">Cambios</TabsTrigger>
          <TabsTrigger data-testid="pr-tab-citations" value="citations">
            Citas y evidencias ({(pr.citations ?? []).length})
          </TabsTrigger>
          <TabsTrigger data-testid="pr-tab-checks" value="checks">
            Verificaciones ({(pr.checks ?? []).length})
          </TabsTrigger>
          <TabsTrigger data-testid="pr-tab-governance" value="hitl">Revisión y fusión (HITL)</TabsTrigger>
        </TabsList>

        <TabsContent value="diff">
          <PRDiffTab
            orgId={orgId}
            repoId={repoId}
            pr={pr}
            activeRole={activeRole}
            diff={diffQuery.data}
            loading={diffQuery.isLoading}
            onOpenConflicts={onOpenConflicts}
            errorMessage={
              diffQuery.isError
                ? isApiProblemError(diffQuery.error)
                  ? diffQuery.error.detail
                  : "No fue posible obtener el diff."
                : null
            }
          />
        </TabsContent>

        <TabsContent value="citations">
          <PRCitationsTab
            orgId={orgId}
            repoId={repoId}
            pr={pr}
            activeRole={activeRole}
          />
        </TabsContent>

        <TabsContent value="checks">
          <PRChecksTab
            pr={pr}
            activeRole={activeRole}
            retrying={retryPending}
            retryError={retryError}
            retrySuccess={retrySuccess}
            onRetryChecks={() => void handleRetryChecks()}
          />
        </TabsContent>

        <TabsContent value="hitl">
          <PRGovernanceTab
            pr={pr}
            activeRole={activeRole}
            reviewPending={reviewPending}
            reviewError={reviewError}
            reviewErrorStatus={reviewErrorStatus}
            reviewSuccess={reviewSuccess}
            mergePending={mergePending}
            mergeError={mergeError}
            mergeFailedGates={mergeFailedGates}
            mergeConflicts={mergeConflicts}
            mergeResult={mergeResult}
            onSubmitReview={handleSubmitReview}
            onConfirmMerge={handleConfirmMerge}
            onRefresh={handleRefresh}
          />
        </TabsContent>
      </Tabs>

      <AlertDialog open={closeOpen} onOpenChange={setCloseOpen}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Cerrar propuesta #{pr.pr_number}</AlertDialogTitle>
            <AlertDialogDescription>
              La propuesta cambiará a estado <strong>Cerrada</strong> sin
              fusionar cambios en <code className="font-mono">{pr.target_branch}</code>.
              La rama origen se conserva intacta.
            </AlertDialogDescription>
          </AlertDialogHeader>
          {closeError ? (
            <Alert variant="danger" role="alert">
              <AlertDescription>{closeError}</AlertDescription>
            </Alert>
          ) : null}
          <AlertDialogFooter>
            <Button
              type="button"
              variant="outline"
              onClick={() => setCloseOpen(false)}
              disabled={closing}
            >
              Cancelar
            </Button>
            <Button
              type="button"
              variant="destructive"
              disabled={closing}
              onClick={() => void handleConfirmClose()}
            >
              {closing ? "Cerrando…" : "Confirmar cierre"}
            </Button>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </section>
  );
}
