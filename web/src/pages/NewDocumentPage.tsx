import { useState, type FormEvent } from "react";
import { Link, useNavigate } from "@tanstack/react-router";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import {
  AlertTriangle,
  FilePlus2,
  GitBranch,
  Save,
  Shield,
} from "lucide-react";
import { createCommit, getBranchTree } from "@/lib/api/client";
import { isApiProblemError } from "@/lib/api/errors";
import { useWorkspace } from "@/lib/workspace-context";
import { canWriteRole, shortHash } from "@/lib/utils";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Field, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { BranchWorkspaceLayout } from "@/components/BranchWorkspaceLayout";
import { CreateBranchDialog } from "@/components/CreateBranchDialog";
import {
  MarkdownSplitEditor,
  type MarkdownValidationState,
} from "@/components/MarkdownSplitEditor";

const NEW_DOC_TEMPLATE = `---
doc_key: nuevo-documento
title: Nuevo Contrato de Servicio
doc_type: sla
terms:
  plazo_respuesta:
    value: "24"
    unit: hours
---

Preámbulo del contrato redactado en español sin incluir datos personales (PII).

## 1. Objeto {#objeto}

Describe el alcance del servicio y las obligaciones principales entre las partes.
`;

interface NewDocumentPageProps {
  orgId: string;
  repoId: string;
  branch: string;
}

export function NewDocumentPage({
  orgId,
  repoId,
  branch,
}: NewDocumentPageProps) {
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const { session } = useWorkspace();

  const activeRole = (session.memberships ?? []).find(
    (m) => m.organization_id === orgId,
  )?.role;
  const canWrite = canWriteRole(activeRole);

  const treeQuery = useQuery({
    queryKey: ["branch-tree", orgId, repoId, branch],
    queryFn: () => getBranchTree(orgId, repoId, branch),
  });

  const isProtected = Boolean(treeQuery.data?.is_protected ?? branch === "main");
  const headHash = treeQuery.data?.head_commit_hash ?? "";

  const [markdown, setMarkdown] = useState(NEW_DOC_TEMPLATE);
  const [message, setMessage] = useState("");
  const [validation, setValidation] = useState<MarkdownValidationState>({
    valid: false,
    parsing: false,
    errorCode: null,
    errorDetail: null,
    rateLimited: false,
    docTreeHash: null,
    docKey: null,
  });
  const [messageError, setMessageError] = useState<string | null>(null);
  const [submitError, setSubmitError] = useState<string | null>(null);
  const [isCASConflict, setIsCASConflict] = useState(false);
  const [submitting, setSubmitting] = useState(false);
  const [newBranchOpen, setNewBranchOpen] = useState(false);

  const handleSave = async (e: FormEvent) => {
    e.preventDefault();
    const msg = message.trim();
    if (!msg || msg.length > 500) {
      setMessageError("Escribe un mensaje de confirmación de 1 a 500 caracteres (sin PII).");
      return;
    }
    if (!headHash || !validation.valid) return;

    setMessageError(null);
    setSubmitError(null);
    setIsCASConflict(false);
    setSubmitting(true);
    try {
      const committed = await createCommit(orgId, repoId, branch, {
        expected_parent_hash: headHash,
        message: msg,
        documents: [{ markdown }],
      });
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ["branches", orgId, repoId] }),
        queryClient.invalidateQueries({ queryKey: ["branch-tree", orgId, repoId, branch] }),
        queryClient.invalidateQueries({ queryKey: ["branch-doc", orgId, repoId, branch] }),
        queryClient.invalidateQueries({ queryKey: ["commits", orgId, repoId] }),
        queryClient.invalidateQueries({ queryKey: ["prs", orgId, repoId] }),
      ]);
      const targetDocKey =
        validation.docKey ??
        committed.documents?.[0]?.doc_key ??
        "nuevo-documento";
      void navigate({
        to: "/orgs/$orgId/repos/$repoId/branches/$branch/docs/$docKey",
        params: { orgId, repoId, branch, docKey: targetDocKey },
        search: { panel: "reader" },
      });
    } catch (err) {
      if (isApiProblemError(err)) {
        setSubmitError(err.detail);
        setIsCASConflict(err.status === 409 && err.code === "NON_FAST_FORWARD");
      } else {
        setSubmitError("No fue posible crear el documento en la rama.");
      }
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <BranchWorkspaceLayout
      orgId={orgId}
      repoId={repoId}
      branch={branch}
      activeSection="docs"
    >
      <div data-testid="new-document-page" className="space-y-4">
        <header className="flex flex-wrap items-center justify-between gap-3 rounded-lg border border-[#C8C0B2] bg-white px-5 py-4">
          <div>
            <div className="flex flex-wrap items-center gap-2">
              <FilePlus2 className="h-5 w-5 text-[#1E3A5F]" aria-hidden="true" />
              <h1 className="font-serif text-2xl font-semibold text-[#1E2028]">
                Nuevo documento canónico
              </h1>
              <Badge variant="neutral" className="font-mono">
                {branch}
              </Badge>
            </div>
            <p className="mt-1 text-xs text-[#545863]">
              HEAD actual:{" "}
              <code className="font-mono text-[#1E2028]">
                {shortHash(headHash, 12)}
              </code>
              {" · "}Las confirmaciones desde la web se firman con la clave
              Ed25519 del servidor (<code className="font-mono">signer_type: "server"</code>).
            </p>
          </div>
          <Button asChild variant="outline" size="sm">
            <Link
              to="/orgs/$orgId/repos/$repoId/branches/$branch/docs"
              params={{ orgId, repoId, branch }}
            >
              Volver a documentos
            </Link>
          </Button>
        </header>

        {!canWrite ? (
          <Alert variant="warning">
            <AlertTitle>Solo lectura</AlertTitle>
            <AlertDescription>
              Tu rol actual no tiene permisos para crear documentos en este
              repositorio.
            </AlertDescription>
          </Alert>
        ) : isProtected ? (
          <Alert variant="info">
            <Shield className="h-4 w-4" aria-hidden="true" />
            <AlertTitle>Rama protegida ({branch})</AlertTitle>
            <AlertDescription className="space-y-3">
              <p>
                No se permite confirmar documentos directamente en una rama
                protegida. Crea una rama de trabajo para redactar y luego abrir
                una Propuesta de Cambio (PR).
              </p>
              <Button size="sm" onClick={() => setNewBranchOpen(true)}>
                <GitBranch className="h-3.5 w-3.5" aria-hidden="true" />
                Crear rama de trabajo
              </Button>
            </AlertDescription>
          </Alert>
        ) : (
          <form onSubmit={(e) => void handleSave(e)} className="space-y-4">
            {submitError ? (
              <Alert variant="danger" role="alert" aria-live="assertive">
                <AlertTriangle className="h-4 w-4" aria-hidden="true" />
                <AlertTitle>
                  {isCASConflict
                    ? "Conflicto de concurrencia (409 NON_FAST_FORWARD)"
                    : "No se pudo guardar la confirmación"}
                </AlertTitle>
                <AlertDescription className="space-y-2">
                  <p>{submitError}</p>
                  <p className="text-xs">
                    Tu borrador permanece intacto en el editor.
                  </p>
                  {isCASConflict ? (
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      onClick={() => void treeQuery.refetch()}
                    >
                      Recargar HEAD actual
                    </Button>
                  ) : null}
                </AlertDescription>
              </Alert>
            ) : null}

            <MarkdownSplitEditor
              value={markdown}
              onChange={setMarkdown}
              ariaLabel="Editor del nuevo documento canónico"
              onValidationChange={setValidation}
            />

            <div className="rounded-lg border border-[#C8C0B2] bg-white p-4 space-y-3">
              <Field>
                <FieldLabel htmlFor="new-doc-commit-msg">
                  Mensaje de confirmación (sin datos personales / PII)
                </FieldLabel>
                <Input
                  id="new-doc-commit-msg"
                  data-testid="new-doc-commit-message-input"
                  placeholder="Ejemplo: Agregar anexo SLA de disponibilidad"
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
                  Firma transparente: clave Ed25519 del servidor (
                  <code className="font-mono">signer_type: "server"</code>). No
                  incluyas PII en cláusulas ni mensajes.
                </p>
                <Button
                  data-testid="new-doc-submit"
                  type="submit"
                  disabled={submitting || !validation.valid || !headHash}
                >
                  <Save className="h-3.5 w-3.5" aria-hidden="true" />
                  {submitting ? "Guardando confirmación…" : "Guardar confirmación"}
                </Button>
              </div>
            </div>
          </form>
        )}
      </div>

      <CreateBranchDialog
        open={newBranchOpen}
        onOpenChange={setNewBranchOpen}
        orgId={orgId}
        repoId={repoId}
        fromBranch={branch}
      />
    </BranchWorkspaceLayout>
  );
}
