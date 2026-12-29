import { useState } from "react";
import {
  CheckCircle2,
  GitMerge,
  Lock,
  MessageSquareWarning,
  ShieldCheck,
  XCircle,
} from "lucide-react";
import type { MergePRResponse, PRDetail, ReviewDecision } from "@/lib/api/client";
import type { GateFailureDetail, TreeConflictDetail } from "@/lib/api/errors";
import { conflictKindLabel } from "@/lib/api/errors";
import {
  canReviewOrMergeRole,
  formatDateTime,
  roleLabel,
  shortHash,
} from "@/lib/utils";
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
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Field, FieldLabel } from "@/components/ui/field";
import { Textarea } from "@/components/ui/textarea";
import { CopyButton } from "@/components/CopyButton";

const MAX_COMMENT_CHARS = 2000;
const MAX_MERGE_MESSAGE_CHARS = 500;

interface PRGovernanceTabProps {
  pr: PRDetail;
  activeRole?: string;
  reviewPending: boolean;
  reviewError: string | null;
  reviewErrorStatus?: number;
  reviewSuccess: string | null;
  mergePending: boolean;
  mergeError: string | null;
  mergeFailedGates: GateFailureDetail[];
  mergeConflicts: TreeConflictDetail[];
  mergeResult: MergePRResponse | null;
  onSubmitReview: (decision: ReviewDecision, comment: string) => Promise<boolean>;
  onConfirmMerge: (message: string) => Promise<boolean>;
  onRefresh: () => void;
}

export function PRGovernanceTab({
  pr,
  activeRole,
  reviewPending,
  reviewError,
  reviewErrorStatus,
  reviewSuccess,
  mergePending,
  mergeError,
  mergeFailedGates,
  mergeConflicts,
  mergeResult,
  onSubmitReview,
  onConfirmMerge,
  onRefresh,
}: PRGovernanceTabProps) {
  const [comment, setComment] = useState("");
  const [mergeMessage, setMergeMessage] = useState("");
  const [mergeDialogOpen, setMergeDialogOpen] = useState(false);

  const isPrivileged = canReviewOrMergeRole(activeRole);
  const isOpen = pr.status === "open";
  const readyToMerge = Boolean(pr.gates?.ready_to_merge);
  const mergeButtonEnabled = isOpen && isPrivileged && readyToMerge && !mergePending;
  const reviews = pr.reviews ?? [];

  const displayMergeHash = mergeResult?.merge_commit_hash ?? pr.merge_commit_hash;
  const displayAttestationHash =
    mergeResult?.gate_attestation_hash ?? pr.gate_attestation_hash;

  const handleReviewClick = async (decision: ReviewDecision) => {
    const ok = await onSubmitReview(decision, comment);
    if (ok) {
      setComment("");
    }
  };

  const handleConfirmMerge = async () => {
    const ok = await onConfirmMerge(mergeMessage);
    if (ok) {
      setMergeDialogOpen(false);
      setMergeMessage("");
    } else {
      setMergeDialogOpen(false);
    }
  };

  return (
    <div data-testid="pr-governance-tab" className="space-y-4">
      {pr.status === "merged" || mergeResult?.merged ? (
        <Card data-testid="pr-merged-summary" className="border-[#8CC0A4] bg-[#EAF4EE]/70">
          <CardHeader className="pb-2">
            <CardTitle className="flex items-center gap-2 text-lg text-[#165435]">
              <ShieldCheck className="h-5 w-5" aria-hidden="true" />
              Propuesta fusionada en {pr.target_branch}
            </CardTitle>
          </CardHeader>
          <CardContent className="space-y-3 text-sm text-[#165435]">
            {mergeResult?.idempotent_replay ? (
              <p className="text-xs font-medium">
                Confirmación idempotente: esta propuesta ya había sido fusionada
                previamente.
              </p>
            ) : null}
            <dl className="grid gap-3 sm:grid-cols-2">
              <div className="rounded-md border border-[#8CC0A4] bg-white p-3">
                <dt className="text-xs font-semibold text-[#545863]">
                  Hash de confirmación de fusión (merge_commit_hash)
                </dt>
                <dd className="mt-1 flex items-center justify-between gap-2">
                  <code className="break-all font-mono text-xs text-[#1E2028]">
                    {displayMergeHash || "—"}
                  </code>
                  {displayMergeHash ? (
                    <CopyButton
                      value={displayMergeHash}
                      label="Copiar merge_commit_hash"
                    />
                  ) : null}
                </dd>
              </div>
              <div className="rounded-md border border-[#8CC0A4] bg-white p-3">
                <dt className="text-xs font-semibold text-[#545863]">
                  Hash de atestación de compuertas (gate_attestation_hash)
                </dt>
                <dd className="mt-1 flex items-center justify-between gap-2">
                  <code className="break-all font-mono text-xs text-[#1E2028]">
                    {displayAttestationHash || "—"}
                  </code>
                  {displayAttestationHash ? (
                    <CopyButton
                      value={displayAttestationHash}
                      label="Copiar gate_attestation_hash"
                    />
                  ) : null}
                </dd>
              </div>
            </dl>
          </CardContent>
        </Card>
      ) : null}

      {!isPrivileged ? (
        <Alert variant="info">
          <div className="flex items-start gap-2">
            <Lock className="mt-0.5 h-4 w-4 shrink-0" aria-hidden="true" />
            <div>
              <AlertTitle>Acciones HITL restringidas</AlertTitle>
              <AlertDescription>
                Aprobar, solicitar cambios y fusionar en{" "}
                <code className="font-mono text-xs">main</code> requieren rol{" "}
                <strong>Aprobador</strong> o <strong>Propietario</strong> en sesión web
                opaca. Tu rol actual es{" "}
                <strong>{roleLabel(activeRole)}</strong>.
              </AlertDescription>
            </div>
          </div>
        </Alert>
      ) : isOpen ? (
        <Card>
          <CardHeader className="pb-3">
            <CardTitle className="text-lg">
              Emitir revisión humana (HITL)
            </CardTitle>
          </CardHeader>
          <CardContent className="space-y-4">
            <p className="text-xs text-[#545863]">
              La revisión se vinculará exactamente al commit vigente{" "}
              <code className="rounded bg-[#F3EFE7] px-1.5 py-0.5 font-mono text-[#1E2028]">
                {shortHash(pr.head_commit_hash, 12)}
              </code>
              . Si la rama avanza, deberás revisar el nuevo diff antes de aprobar.
            </p>

            {reviewSuccess ? (
              <Alert variant="success" aria-live="polite">
                <AlertDescription>{reviewSuccess}</AlertDescription>
              </Alert>
            ) : null}

            {reviewError ? (
              <Alert variant="danger" role="alert" aria-live="assertive">
                <AlertTitle>No se pudo registrar la revisión</AlertTitle>
                <AlertDescription className="space-y-2">
                  <p>{reviewError}</p>
                  {reviewErrorStatus === 409 ? (
                    <Button variant="outline" size="sm" onClick={onRefresh}>
                      Actualizar propuesta
                    </Button>
                  ) : null}
                </AlertDescription>
              </Alert>
            ) : null}

            <Field>
              <FieldLabel htmlFor="hitl-review-comment">
                Comentario de revisión (opcional)
              </FieldLabel>
              <Textarea
                id="hitl-review-comment"
                value={comment}
                onChange={(e) => setComment(e.target.value)}
                maxLength={MAX_COMMENT_CHARS}
                placeholder="Describe el fundamento de tu aprobación o los cambios requeridos (sin datos personales sensibles)."
                disabled={reviewPending}
              />
              <span className="text-right text-xs text-[#545863]">
                {comment.length}/{MAX_COMMENT_CHARS}
              </span>
            </Field>

            <div className="flex flex-wrap gap-2">
              <Button
                data-testid="pr-approve-button"
                variant="success"
                disabled={reviewPending}
                onClick={() => void handleReviewClick("approved")}
              >
                <CheckCircle2 className="h-4 w-4" aria-hidden="true" />
                {reviewPending ? "Enviando…" : "Aprobar revisión"}
              </Button>
              <Button
                data-testid="pr-request-changes-button"
                variant="destructive"
                disabled={reviewPending}
                onClick={() => void handleReviewClick("changes_requested")}
              >
                <MessageSquareWarning className="h-4 w-4" aria-hidden="true" />
                Solicitar cambios
              </Button>
            </div>
          </CardContent>
        </Card>
      ) : null}

      {isPrivileged && isOpen ? (
        <Card>
          <CardHeader className="pb-3">
            <CardTitle className="flex items-center gap-2 text-lg">
              <GitMerge className="h-4 w-4 text-[#1E3A5F]" aria-hidden="true" />
              Fusión atómica (CAS) en {pr.target_branch}
            </CardTitle>
          </CardHeader>
          <CardContent className="space-y-3">
            {mergeError ? (
              <Alert variant="danger" role="alert" aria-live="assertive">
                <AlertTitle>No se pudo fusionar la propuesta</AlertTitle>
                <AlertDescription className="space-y-2">
                  <p>{mergeError}</p>
                  {mergeFailedGates.length > 0 ? (
                    <ul className="list-disc space-y-0.5 pl-4 text-xs">
                      {mergeFailedGates.map((fg, idx) => (
                        <li key={`${fg.gate}-${fg.code}-${idx}`}>
                          <span className="font-mono font-semibold">{fg.code}</span>
                          {": "}
                          {fg.detail}
                        </li>
                      ))}
                    </ul>
                  ) : null}
                  {mergeConflicts.length > 0 ? (
                    <ul className="list-disc space-y-0.5 pl-4 text-xs">
                      {mergeConflicts.map((c, idx) => (
                        <li key={`${c.doc_key}-${c.target}-${idx}`}>
                          <span className="font-mono">{c.doc_key || ".lexdag/rules.yaml"}</span>{" "}
                          ({conflictKindLabel(c.kind)}) — objetivo{" "}
                          <span className="font-mono">{c.target}</span>
                        </li>
                      ))}
                    </ul>
                  ) : null}
                </AlertDescription>
              </Alert>
            ) : null}

            {!readyToMerge ? (
              <p className="text-xs text-[#7D1F1F]" id="merge-blocked-reason">
                El botón está deshabilitado porque al menos una de las 4
                compuertas de fusión se encuentra bloqueada o pendiente.
              </p>
            ) : (
              <p className="text-xs text-[#165435]">
                Las 4 compuertas de fusión están en verde. Puedes confirmar la
                fusión atómica en <code className="font-mono">main</code>.
              </p>
            )}

            <Button
              data-testid="pr-merge-button"
              variant="default"
              disabled={!mergeButtonEnabled}
              aria-describedby={!readyToMerge ? "merge-blocked-reason" : undefined}
              onClick={() => setMergeDialogOpen(true)}
            >
              <GitMerge className="h-4 w-4" aria-hidden="true" />
              {mergePending ? "Fusionando…" : "Fusionar en main"}
            </Button>

            <AlertDialog open={mergeDialogOpen} onOpenChange={setMergeDialogOpen}>
              <AlertDialogContent data-testid="pr-merge-confirm-dialog">
                <AlertDialogHeader>
                  <AlertDialogTitle>Confirmar fusión en main</AlertDialogTitle>
                  <AlertDialogDescription>
                    Esta acción creará una confirmación de fusión verificable con
                    atestación de las 4 compuertas e idempotencia CAS.
                  </AlertDialogDescription>
                </AlertDialogHeader>

                <div className="space-y-3 text-sm">
                  <dl className="grid grid-cols-2 gap-2 rounded-md border border-[#C8C0B2] bg-white p-3 text-xs">
                    <div>
                      <dt className="text-[#545863]">Propuesta</dt>
                      <dd className="font-medium text-[#1E2028]">
                        #{pr.pr_number} · {pr.title}
                      </dd>
                    </div>
                    <div>
                      <dt className="text-[#545863]">Ramas</dt>
                      <dd className="font-mono text-[#1E2028]">
                        {pr.source_branch} → {pr.target_branch}
                      </dd>
                    </div>
                    <div>
                      <dt className="text-[#545863]">Head vigente</dt>
                      <dd className="font-mono text-[#1E2028]">
                        {shortHash(pr.head_commit_hash, 12)}
                      </dd>
                    </div>
                    <div>
                      <dt className="text-[#545863]">Compuertas</dt>
                      <dd className="font-semibold text-[#165435]">
                        4/4 cumplidas
                      </dd>
                    </div>
                  </dl>

                  <Field>
                    <FieldLabel htmlFor="merge-message">
                      Mensaje de fusión (opcional)
                    </FieldLabel>
                    <Textarea
                      id="merge-message"
                      value={mergeMessage}
                      onChange={(e) => setMergeMessage(e.target.value)}
                      maxLength={MAX_MERGE_MESSAGE_CHARS}
                      placeholder={`Fusionar PR #${pr.pr_number}: ${pr.title}`}
                      disabled={mergePending}
                    />
                  </Field>
                </div>

                <AlertDialogFooter>
                  <Button
                    variant="outline"
                    disabled={mergePending}
                    onClick={() => setMergeDialogOpen(false)}
                  >
                    Cancelar
                  </Button>
                  <Button
                    data-testid="pr-merge-confirm-button"
                    variant="success"
                    disabled={mergePending}
                    onClick={() => void handleConfirmMerge()}
                  >
                    {mergePending ? "Fusionando…" : "Confirmar fusión"}
                  </Button>
                </AlertDialogFooter>
              </AlertDialogContent>
            </AlertDialog>
          </CardContent>
        </Card>
      ) : null}

      <Card>
        <CardHeader className="pb-3">
          <CardTitle className="text-lg">
            Historial de revisiones ({reviews.length})
          </CardTitle>
        </CardHeader>
        <CardContent>
          {reviews.length === 0 ? (
            <p className="text-sm text-[#545863]">
              No hay revisiones registradas todavía.
            </p>
          ) : (
            <ul className="space-y-2.5">
              {reviews.map((rev) => {
                const isCurrent = rev.commit_hash === pr.head_commit_hash;
                return (
                  <li
                    key={rev.id}
                    className="rounded-md border border-[#C8C0B2] bg-[#FAF8F4] p-3 text-sm"
                  >
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <div className="flex flex-wrap items-center gap-2">
                        {rev.decision === "approved" ? (
                          <Badge variant="success">
                            <CheckCircle2 className="h-3 w-3" aria-hidden="true" />
                            Aprobada
                          </Badge>
                        ) : (
                          <Badge variant="danger">
                            <XCircle className="h-3 w-3" aria-hidden="true" />
                            Cambios solicitados
                          </Badge>
                        )}
                        {!isCurrent ? (
                          <Badge variant="warning">
                            Histórica — commit anterior
                          </Badge>
                        ) : (
                          <Badge variant="info">Vigente en head</Badge>
                        )}
                        {rev.reviewer_live_role ? (
                          <span className="text-xs text-[#545863]">
                            {roleLabel(rev.reviewer_live_role)}
                          </span>
                        ) : null}
                      </div>
                      <span className="text-xs text-[#545863]">
                        {formatDateTime(rev.created_at)}
                      </span>
                    </div>
                    <p className="mt-1.5 font-mono text-[11px] text-[#545863]">
                      Commit: {shortHash(rev.commit_hash, 12)} · Revisor:{" "}
                      {shortHash(rev.reviewer_id, 8)}
                    </p>
                    {rev.comment ? (
                      <p className="mt-2 whitespace-pre-wrap text-sm text-[#1E2028]">
                        {rev.comment}
                      </p>
                    ) : null}
                  </li>
                );
              })}
            </ul>
          )}
        </CardContent>
      </Card>
    </div>
  );
}
