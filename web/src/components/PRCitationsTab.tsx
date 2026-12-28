import { useState, type FormEvent } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import {
  CheckCircle2,
  Download,
  FileCheck2,
  Link2,
  Plus,
  Terminal,
  Trash2,
} from "lucide-react";
import {
  addPRCitation,
  deletePRCitation,
  evidenceDownloadUrl,
  listEvidence,
  type PRDetail,
} from "@/lib/api/client";
import { isApiProblemError } from "@/lib/api/errors";
import { canWriteRole, evidenceKindLabel, shortHash } from "@/lib/utils";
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
import { Field, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { CopyButton } from "@/components/CopyButton";
import { EvidenceCreateForm } from "@/components/EvidenceCreateForm";

interface PRCitationsTabProps {
  orgId: string;
  repoId: string;
  pr: PRDetail;
  activeRole?: string;
}

export function PRCitationsTab({
  orgId,
  repoId,
  pr,
  activeRole,
}: PRCitationsTabProps) {
  const queryClient = useQueryClient();
  const canManage = pr.status === "open" && canWriteRole(activeRole);

  const citations = pr.citations ?? [];
  const g1 = pr.gates?.gate1_citations;
  const requiredKeys = g1?.required_target_keys ?? [];
  const coveredKeys = g1?.covered_target_keys ?? [];
  const missingKeys = g1?.missing_target_keys ?? [];

  const evidenceQuery = useQuery({
    queryKey: ["evidence", orgId, repoId, "all"],
    queryFn: () => listEvidence(orgId, repoId),
    enabled: canManage,
  });
  const evidenceItems = evidenceQuery.data ?? [];

  const [targetKey, setTargetKey] = useState("");
  const [evidenceId, setEvidenceId] = useState("");
  const [note, setNote] = useState("");
  const [showInlineCreate, setShowInlineCreate] = useState(false);
  const [addError, setAddError] = useState<string | null>(null);
  const [adding, setAdding] = useState(false);

  const [deleteTarget, setDeleteTarget] = useState<{
    id: string;
    targetKey: string;
    title: string;
  } | null>(null);
  const [deleteError, setDeleteError] = useState<string | null>(null);
  const [deleting, setDeleting] = useState(false);

  const invalidatePR = async () => {
    await Promise.all([
      queryClient.invalidateQueries({
        queryKey: ["pr-detail", orgId, repoId, pr.id],
      }),
      queryClient.invalidateQueries({
        queryKey: ["prs", orgId, repoId],
      }),
    ]);
  };

  const handleAddCitation = async (e: FormEvent) => {
    e.preventDefault();
    if (!targetKey.trim() || !evidenceId) {
      setAddError("Selecciona el cambio (target_key) y la evidencia.");
      return;
    }
    setAddError(null);
    setAdding(true);
    try {
      await addPRCitation(orgId, repoId, pr.id, {
        target_key: targetKey.trim(),
        evidence_id: evidenceId,
        note,
      });
      setNote("");
      await invalidatePR();
    } catch (err) {
      if (isApiProblemError(err)) {
        setAddError(err.detail);
      } else {
        setAddError("No fue posible vincular la cita.");
      }
    } finally {
      setAdding(false);
    }
  };

  const handleConfirmDelete = async () => {
    if (!deleteTarget) return;
    setDeleteError(null);
    setDeleting(true);
    try {
      await deletePRCitation(orgId, repoId, pr.id, deleteTarget.id);
      setDeleteTarget(null);
      await invalidatePR();
    } catch (err) {
      if (isApiProblemError(err)) {
        setDeleteError(err.detail);
      } else {
        setDeleteError("No fue posible eliminar la cita.");
      }
    } finally {
      setDeleting(false);
    }
  };

  return (
    <div data-testid="pr-citations-tab" className="space-y-4">
      {g1 ? (
        <Card>
          <CardHeader className="pb-3">
            <CardTitle className="flex items-center gap-2 text-lg">
              <FileCheck2 className="h-4 w-4 text-[#1E3A5F]" aria-hidden="true" />
              Cobertura de Compuerta 1 (Citas verificables)
            </CardTitle>
          </CardHeader>
          <CardContent className="space-y-4">
            <div className="flex flex-wrap gap-3 text-sm">
              <Badge variant={g1.passed ? "success" : "danger"}>
                {g1.passed ? "Compuerta cumplida" : "Faltan citas"}
              </Badge>
              <span className="text-[#545863]">
                Requeridos: <strong>{requiredKeys.length}</strong>
              </span>
              <span className="text-[#165435]">
                Cubiertos: <strong>{coveredKeys.length}</strong>
              </span>
              <span
                className={
                  missingKeys.length > 0 ? "text-[#7D1F1F]" : "text-[#545863]"
                }
              >
                Pendientes: <strong>{missingKeys.length}</strong>
              </span>
            </div>

            {coveredKeys.length > 0 ? (
              <div className="space-y-1.5">
                <h3 className="text-xs font-semibold tracking-wide text-[#165435] uppercase">
                  Cambios cubiertos
                </h3>
                <ul className="flex flex-wrap gap-1.5">
                  {coveredKeys.map((key) => (
                    <li key={key}>
                      <Badge variant="success" className="font-mono text-[11px]">
                        <CheckCircle2 className="h-3 w-3" aria-hidden="true" />
                        {key}
                      </Badge>
                    </li>
                  ))}
                </ul>
              </div>
            ) : null}

            {missingKeys.length > 0 ? (
              <Alert variant="warning">
                <div className="flex items-start gap-2">
                  <Terminal
                    className="mt-0.5 h-4 w-4 shrink-0"
                    aria-hidden="true"
                  />
                  <div className="space-y-2 w-full">
                    <AlertTitle>
                      Cambios sustantivos sin cita ({missingKeys.length})
                    </AlertTitle>
                    <AlertDescription className="space-y-2">
                      <ul className="flex flex-wrap gap-2">
                        {missingKeys.map((key) => (
                          <li key={key} className="inline-flex items-center gap-1.5">
                            <Badge variant="danger" className="font-mono text-[11px]">
                              {key}
                            </Badge>
                            {canManage ? (
                              <Button
                                type="button"
                                variant="outline"
                                size="sm"
                                className="h-6 px-2 text-[11px]"
                                onClick={() => setTargetKey(key)}
                              >
                                <Link2 className="h-3 w-3" aria-hidden="true" />
                                Vincular evidencia
                              </Button>
                            ) : null}
                          </li>
                        ))}
                      </ul>
                      <p className="text-xs">
                        También puedes vincular evidencia desde la CLI:
                      </p>
                      <pre className="overflow-x-auto rounded-md border border-[#D6B06D] bg-white px-3 py-2 font-mono text-xs text-[#1E2028]">
                        {`lexdag pr citation add ${pr.id} --target "${missingKeys[0]}" --evidence <evidence-id>`}
                      </pre>
                    </AlertDescription>
                  </div>
                </div>
              </Alert>
            ) : null}
          </CardContent>
        </Card>
      ) : null}

      {canManage ? (
        <Card>
          <CardHeader className="pb-3">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <CardTitle className="flex items-center gap-2 text-lg">
                <Link2 className="h-4 w-4 text-[#1E3A5F]" aria-hidden="true" />
                Añadir cita (Compuerta 1)
              </CardTitle>
              <Button
                type="button"
                variant="outline"
                size="sm"
                onClick={() => setShowInlineCreate((v) => !v)}
              >
                <Plus className="h-3.5 w-3.5" aria-hidden="true" />
                {showInlineCreate ? "Ocultar alta rápida" : "Nueva evidencia en línea"}
              </Button>
            </div>
          </CardHeader>
          <CardContent className="space-y-4">
            {showInlineCreate ? (
              <div className="rounded-md border border-[#C8C0B2] bg-[#FAF8F4] p-4">
                <EvidenceCreateForm
                  orgId={orgId}
                  repoId={repoId}
                  defaultCommitHash={pr.head_commit_hash}
                  onCreated={(ev) => {
                    void queryClient.invalidateQueries({
                      queryKey: ["evidence", orgId, repoId],
                    });
                    setEvidenceId(ev.id);
                    setShowInlineCreate(false);
                  }}
                />
              </div>
            ) : null}

            <form
              data-testid="pr-citation-form"
              onSubmit={(e) => void handleAddCitation(e)}
              className="grid gap-3 md:grid-cols-[1fr_1fr_1fr_auto] md:items-end"
            >
              <Field>
                <FieldLabel htmlFor="citation-target-key">
                  Cambio (target_key)
                </FieldLabel>
                <Input
                  id="citation-target-key"
                  data-testid="pr-citation-target-input"
                  list="citation-target-options"
                  placeholder={missingKeys[0] ?? "doc:csa-cloud"}
                  value={targetKey}
                  onChange={(e) => setTargetKey(e.target.value)}
                  className="font-mono text-xs"
                />
                <datalist id="citation-target-options">
                  {Array.from(new Set([...missingKeys, ...requiredKeys])).map(
                    (k) => (
                      <option key={k} value={k} />
                    ),
                  )}
                </datalist>
              </Field>

              <Field>
                <FieldLabel htmlFor="citation-evidence-id">Evidencia</FieldLabel>
                <select
                  id="citation-evidence-id"
                  data-testid="pr-citation-evidence-select"
                  value={evidenceId}
                  onChange={(e) => setEvidenceId(e.target.value)}
                  className="h-9 w-full rounded-md border border-[#8F8677] bg-white px-2.5 text-sm text-[#1E2028] focus-visible:outline-2 focus-visible:outline-[#1E3A5F]"
                >
                  <option value="">Selecciona una evidencia…</option>
                  {evidenceItems.map((ev) => (
                    <option key={ev.id} value={ev.id}>
                      {ev.title} ({evidenceKindLabel(ev.kind)})
                    </option>
                  ))}
                </select>
              </Field>

              <Field>
                <FieldLabel htmlFor="citation-note">Nota (opcional)</FieldLabel>
                <Input
                  id="citation-note"
                  placeholder="Sustento breve (sin PII)"
                  value={note}
                  onChange={(e) => setNote(e.target.value)}
                  maxLength={500}
                />
              </Field>

              <Button data-testid="pr-citation-submit" type="submit" size="sm" disabled={adding}>
                {adding ? "Vinculando…" : "Vincular cita"}
              </Button>
            </form>
            {addError ? <FieldError>{addError}</FieldError> : null}
          </CardContent>
        </Card>
      ) : null}

      <Card>
        <CardHeader className="pb-3">
          <CardTitle className="text-lg">
            Citas registradas ({citations.length})
          </CardTitle>
        </CardHeader>
        <CardContent>
          {citations.length === 0 ? (
            <p className="text-sm text-[#545863]">
              Aún no hay citas registradas en esta propuesta de cambio.
            </p>
          ) : (
            <div className="overflow-x-auto rounded-md border border-[#C8C0B2]">
              <table className="w-full text-left text-sm">
                <thead className="border-b border-[#C8C0B2] bg-[#F3EFE7] text-xs font-semibold text-[#545863]">
                  <tr>
                    <th className="px-3 py-2">Cambio (target_key)</th>
                    <th className="px-3 py-2">Evidencia</th>
                    <th className="px-3 py-2">Tipo</th>
                    <th className="px-3 py-2">SHA-256</th>
                    <th className="px-3 py-2">Nota</th>
                    <th className="px-3 py-2">Descarga</th>
                    {canManage ? <th className="px-3 py-2">Acción</th> : null}
                  </tr>
                </thead>
                <tbody className="divide-y divide-[#EFEAE0]">
                  {citations.map((cit) => {
                    const downloadable =
                      cit.evidence_kind === "attachment" ||
                      cit.evidence_kind === "external_url";
                    const href = evidenceDownloadUrl(orgId, repoId, cit.evidence_id);
                    return (
                      <tr key={cit.id}>
                        <td className="px-3 py-2.5 font-mono text-xs text-[#1E2028]">
                          {cit.target_key}
                        </td>
                        <td className="px-3 py-2.5 font-medium text-[#1E2028]">
                          {cit.evidence_title}
                        </td>
                        <td className="px-3 py-2.5">
                          <Badge variant="neutral">
                            {evidenceKindLabel(cit.evidence_kind)}
                          </Badge>
                        </td>
                        <td className="px-3 py-2.5">
                          <div className="flex items-center gap-1">
                            <code
                              className="font-mono text-xs text-[#545863]"
                              title={cit.evidence_sha256}
                            >
                              {shortHash(cit.evidence_sha256, 12)}
                            </code>
                            <CopyButton
                              value={cit.evidence_sha256}
                              label={`Copiar SHA-256 de ${cit.evidence_title}`}
                            />
                          </div>
                        </td>
                        <td className="max-w-[240px] px-3 py-2.5 text-xs text-[#545863]">
                          {cit.note || "—"}
                        </td>
                        <td className="px-3 py-2.5">
                          {downloadable ? (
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
                            <span className="text-xs text-[#545863]">Interna</span>
                          )}
                        </td>
                        {canManage ? (
                          <td className="px-3 py-2.5">
                            <Button
                              type="button"
                              variant="ghost"
                              size="sm"
                              className="h-7 px-2 text-xs text-[#9B2C2C] hover:text-[#7D1F1F]"
                              onClick={() =>
                                setDeleteTarget({
                                  id: cit.id,
                                  targetKey: cit.target_key,
                                  title: cit.evidence_title,
                                })
                              }
                            >
                              <Trash2 className="h-3.5 w-3.5" aria-hidden="true" />
                              Eliminar cita
                            </Button>
                          </td>
                        ) : null}
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </div>
          )}
        </CardContent>
      </Card>

      <AlertDialog
        open={Boolean(deleteTarget)}
        onOpenChange={(open) => {
          if (!open) {
            setDeleteTarget(null);
            setDeleteError(null);
          }
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Eliminar cita</AlertDialogTitle>
            <AlertDialogDescription>
              ¿Deseas desvincular la evidencia «{deleteTarget?.title}» de{" "}
              <code className="font-mono text-xs">{deleteTarget?.targetKey}</code>?
              Esto puede volver a bloquear la Compuerta 1 hasta registrar una
              cita de reemplazo.
            </AlertDialogDescription>
          </AlertDialogHeader>
          {deleteError ? (
            <Alert variant="danger" role="alert">
              <AlertDescription>{deleteError}</AlertDescription>
            </Alert>
          ) : null}
          <AlertDialogFooter>
            <Button
              type="button"
              variant="outline"
              onClick={() => setDeleteTarget(null)}
              disabled={deleting}
            >
              Cancelar
            </Button>
            <Button
              type="button"
              variant="destructive"
              disabled={deleting}
              onClick={() => void handleConfirmDelete()}
            >
              {deleting ? "Eliminando…" : "Confirmar eliminación"}
            </Button>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  );
}
