import { useEffect, useRef, useState, type FormEvent } from "react";
import { Link, useNavigate } from "@tanstack/react-router";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import {
  AlertTriangle,
  Eye,
  GitBranch,
  Pencil,
  Save,
  Scale,
  Shield,
  Trash2,
} from "lucide-react";
import {
  createCommit,
  getBranchRules,
  getBranchTree,
} from "@/lib/api/client";
import { isApiProblemError } from "@/lib/api/errors";
import { useWorkspace } from "@/lib/workspace-context";
import { canWriteRole, shortHash } from "@/lib/utils";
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
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Field, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Skeleton } from "@/components/ui/skeleton";
import { BranchWorkspaceLayout } from "@/components/BranchWorkspaceLayout";
import { CodeMirrorEditor } from "@/components/CodeMirrorEditor";
import { CopyButton } from "@/components/CopyButton";
import { CreateBranchDialog } from "@/components/CreateBranchDialog";

const DEFAULT_RULES_TEMPLATE = `version: 1
rules:
  - id: regla-ejemplo
    left:
      doc_key: csa
      term: plazo_aviso
    op: ">="
    right:
      doc_key: sla
      term: plazo_aviso
    message: "El plazo del CSA debe cubrir el plazo definido en el SLA"
`;

interface RulesViewerPageProps {
  orgId: string;
  repoId: string;
  branch: string;
  mode?: "view" | "edit";
}

export function RulesViewerPage({
  orgId,
  repoId,
  branch,
  mode = "view",
}: RulesViewerPageProps) {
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

  const rulesQuery = useQuery({
    queryKey: ["branch-rules", orgId, repoId, branch],
    queryFn: () => getBranchRules(orgId, repoId, branch),
  });

  const isProtected = Boolean(treeQuery.data?.is_protected ?? branch === "main");
  const headHash = treeQuery.data?.head_commit_hash ?? "";
  const data = rulesQuery.data;
  const rules = data?.rules ?? [];
  const rulesMissing =
    rulesQuery.isError &&
    isApiProblemError(rulesQuery.error) &&
    rulesQuery.error.status === 404;

  const [draftYAML, setDraftYAML] = useState(DEFAULT_RULES_TEMPLATE);
  const [message, setMessage] = useState("");
  const [messageError, setMessageError] = useState<string | null>(null);
  const [submitError, setSubmitError] = useState<string | null>(null);
  const [isCASConflict, setIsCASConflict] = useState(false);
  const [submitting, setSubmitting] = useState(false);
  const [deleteOpen, setDeleteOpen] = useState(false);
  const [deleteMsg, setDeleteMsg] = useState("");
  const [deleteError, setDeleteError] = useState<string | null>(null);
  const [deleting, setDeleting] = useState(false);
  const [newBranchOpen, setNewBranchOpen] = useState(false);
  const draftLoadedKeyRef = useRef<string | null>(null);
  const rulesIdentity = `${orgId}:${repoId}:${branch}`;

  useEffect(() => {
    draftLoadedKeyRef.current = null;
    setMessage("");
    setMessageError(null);
    setSubmitError(null);
    setIsCASConflict(false);
    setDeleteOpen(false);
    setDeleteMsg("");
    setDeleteError(null);
  }, [rulesIdentity]);

  // Inicializa el borrador YAML una sola vez por rama (no pisa ediciones en refetches o CAS).
  useEffect(() => {
    if (draftLoadedKeyRef.current === rulesIdentity) return;
    if (data?.rules_yaml) {
      setDraftYAML(data.rules_yaml);
      draftLoadedKeyRef.current = rulesIdentity;
    } else if (rulesMissing) {
      setDraftYAML(DEFAULT_RULES_TEMPLATE);
      draftLoadedKeyRef.current = rulesIdentity;
    }
  }, [data?.rules_yaml, rulesMissing, rulesIdentity]);

  const setMode = (nextMode: "view" | "edit") => {
    if (nextMode === "edit") {
      setDraftYAML(data?.rules_yaml ?? DEFAULT_RULES_TEMPLATE);
      draftLoadedKeyRef.current = rulesIdentity;
      setSubmitError(null);
      setIsCASConflict(false);
    }
    void navigate({
      to: "/orgs/$orgId/repos/$repoId/branches/$branch/rules",
      params: { orgId, repoId, branch },
      search: nextMode === "edit" ? { mode: "edit" } : {},
    });
  };

  const invalidateAll = async () => {
    await Promise.all([
      queryClient.invalidateQueries({ queryKey: ["branches", orgId, repoId] }),
      queryClient.invalidateQueries({ queryKey: ["branch-tree", orgId, repoId, branch] }),
      queryClient.invalidateQueries({ queryKey: ["branch-rules", orgId, repoId, branch] }),
      queryClient.invalidateQueries({ queryKey: ["commits", orgId, repoId] }),
      queryClient.invalidateQueries({ queryKey: ["prs", orgId, repoId] }),
    ]);
  };

  const handleSaveRules = async (e: FormEvent) => {
    e.preventDefault();
    const msg = message.trim();
    if (!msg || msg.length > 500) {
      setMessageError("Escribe un mensaje de confirmación de 1 a 500 caracteres (sin PII).");
      return;
    }
    if (!headHash) return;

    setMessageError(null);
    setSubmitError(null);
    setIsCASConflict(false);
    setSubmitting(true);
    try {
      await createCommit(orgId, repoId, branch, {
        expected_parent_hash: headHash,
        message: msg,
        rules_yaml: draftYAML,
      });
      setMessage("");
      await invalidateAll();
      setMode("view");
    } catch (err) {
      if (isApiProblemError(err)) {
        setSubmitError(err.detail);
        setIsCASConflict(err.status === 409 && err.code === "NON_FAST_FORWARD");
      } else {
        setSubmitError("No fue posible guardar .lexdag/rules.yaml.");
      }
    } finally {
      setSubmitting(false);
    }
  };

  const handleDeleteRules = async (e: FormEvent) => {
    e.preventDefault();
    const msg = deleteMsg.trim();
    if (!msg || msg.length > 500) {
      setDeleteError("Escribe un mensaje de confirmación de 1 a 500 caracteres.");
      return;
    }
    if (!headHash) return;

    setDeleteError(null);
    setDeleting(true);
    try {
      await createCommit(orgId, repoId, branch, {
        expected_parent_hash: headHash,
        message: msg,
        delete_rules: true,
      });
      setDeleteOpen(false);
      setDeleteMsg("");
      await invalidateAll();
      setMode("view");
    } catch (err) {
      if (isApiProblemError(err)) {
        setDeleteError(err.detail);
      } else {
        setDeleteError("No fue posible eliminar .lexdag/rules.yaml.");
      }
    } finally {
      setDeleting(false);
    }
  };

  const isEditing = mode === "edit" && canWrite && !isProtected;

  return (
    <BranchWorkspaceLayout
      orgId={orgId}
      repoId={repoId}
      branch={branch}
      activeSection="rules"
    >
      <Card data-testid="rules-viewer-page">
        <CardHeader className="border-b border-[#EFEAE0]">
          <div className="flex flex-wrap items-start justify-between gap-3">
            <div>
              <CardTitle className="flex items-center gap-2 text-2xl">
                <Scale className="h-5 w-5 text-[#1E3A5F]" aria-hidden="true" />
                Reglas interdocumento (.lexdag/rules.yaml)
              </CardTitle>
              <CardDescription className="mt-1">
                Invariantes determinísticas entre términos de portada vigentes en{" "}
                <code className="font-mono text-xs text-[#1E2028]">{branch}</code>.
              </CardDescription>
            </div>
            <div className="flex flex-wrap items-center gap-2">
              {data ? (
                <div className="flex items-center gap-1.5 rounded-md border border-[#C8C0B2] bg-[#F3EFE7] px-2.5 py-1 font-mono text-xs text-[#1E2028]">
                  <span>rules_hash: {shortHash(data.rules_hash, 12)}</span>
                  <CopyButton
                    value={data.rules_hash}
                    label="Copiar rules_hash"
                    className="h-6 w-6"
                  />
                </div>
              ) : null}
              {canWrite && !isProtected ? (
                <Button
                  type="button"
                  data-testid="rules-edit-toggle"
                  variant={isEditing ? "outline" : "default"}
                  size="sm"
                  onClick={() => setMode(isEditing ? "view" : "edit")}
                >
                  {isEditing ? (
                    <>
                      <Eye className="h-3.5 w-3.5" aria-hidden="true" />
                      Ver reglas
                    </>
                  ) : (
                    <>
                      <Pencil className="h-3.5 w-3.5" aria-hidden="true" />
                      Editar reglas
                    </>
                  )}
                </Button>
              ) : null}
            </div>
          </div>
        </CardHeader>

        <CardContent className="pt-5 space-y-5">
          {canWrite && isProtected ? (
            <Alert variant="info">
              <Shield className="h-4 w-4" aria-hidden="true" />
              <AlertTitle>Rama protegida ({branch})</AlertTitle>
              <AlertDescription className="space-y-2">
                <p>
                  No se permite editar <code className="font-mono">.lexdag/rules.yaml</code>{" "}
                  directamente en una rama protegida.
                </p>
                <Button size="sm" onClick={() => setNewBranchOpen(true)}>
                  <GitBranch className="h-3.5 w-3.5" aria-hidden="true" />
                  Crear rama de trabajo para editar
                </Button>
              </AlertDescription>
            </Alert>
          ) : null}

          {isEditing ? (
            <form onSubmit={(e) => void handleSaveRules(e)} className="space-y-4">
              {submitError ? (
                <Alert variant="danger" role="alert" aria-live="assertive">
                  <AlertTriangle className="h-4 w-4" aria-hidden="true" />
                  <AlertTitle>
                    {isCASConflict
                      ? "Conflicto de concurrencia (409 NON_FAST_FORWARD)"
                      : "Error al guardar reglas"}
                  </AlertTitle>
                  <AlertDescription className="space-y-2">
                    <p>{submitError}</p>
                    <p className="text-xs">Tu borrador YAML permanece intacto.</p>
                    {isCASConflict ? (
                      <Button
                        type="button"
                        variant="outline"
                        size="sm"
                        onClick={() => {
                          setSubmitError(null);
                          setIsCASConflict(false);
                          void treeQuery.refetch();
                          void rulesQuery.refetch();
                        }}
                      >
                        Recargar HEAD actual
                      </Button>
                    ) : null}
                  </AlertDescription>
                </Alert>
              ) : null}

              <CodeMirrorEditor
                value={draftYAML}
                onChange={setDraftYAML}
                language="yaml"
                ariaLabel="Editor YAML de reglas interdocumento"
                minHeight="320px"
              />

              <Field>
                <FieldLabel htmlFor="rules-commit-msg">
                  Mensaje de confirmación (sin PII)
                </FieldLabel>
                <Input
                  id="rules-commit-msg"
                  placeholder="Ejemplo: Actualizar regla de plazo SLA vs CSA"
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
                <div className="flex items-center gap-2">
                  {data ? (
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      className="text-[#9B2C2C] hover:text-[#7D1F1F]"
                      onClick={() => setDeleteOpen(true)}
                    >
                      <Trash2 className="h-3.5 w-3.5" aria-hidden="true" />
                      Eliminar reglas
                    </Button>
                  ) : null}
                  <span className="text-xs text-[#545863]">
                    Firma servidor Ed25519 (<code className="font-mono">signer_type: "server"</code>).
                  </span>
                </div>
                <Button type="submit" disabled={submitting || !headHash}>
                  <Save className="h-3.5 w-3.5" aria-hidden="true" />
                  {submitting ? "Guardando…" : "Guardar reglas"}
                </Button>
              </div>
            </form>
          ) : rulesQuery.isLoading ? (
            <div className="space-y-3" aria-busy="true" aria-label="Cargando reglas">
              <Skeleton className="h-10 w-full" />
              <Skeleton className="h-24 w-full" />
            </div>
          ) : rulesMissing ? (
            <Alert variant="neutral">
              <AlertTitle>Sin reglas definidas en esta rama</AlertTitle>
              <AlertDescription className="space-y-3">
                <p>
                  La rama{" "}
                  <code className="font-mono text-xs">{branch}</code> no
                  define un archivo{" "}
                  <code className="font-mono text-xs">.lexdag/rules.yaml</code>.
                </p>
                <div className="flex flex-wrap gap-2">
                  {canWrite && !isProtected ? (
                    <Button size="sm" onClick={() => setMode("edit")}>
                      <Pencil className="h-3.5 w-3.5" aria-hidden="true" />
                      Crear .lexdag/rules.yaml
                    </Button>
                  ) : null}
                  <Button asChild variant="outline" size="sm">
                    <Link
                      to="/orgs/$orgId/repos/$repoId/branches/$branch/docs"
                      params={{ orgId, repoId, branch }}
                    >
                      Volver al árbol documental
                    </Link>
                  </Button>
                </div>
              </AlertDescription>
            </Alert>
          ) : rulesQuery.isError ? (
            <Alert variant="danger" role="alert" aria-live="assertive">
              <AlertTitle>Error al cargar reglas</AlertTitle>
              <AlertDescription>
                {isApiProblemError(rulesQuery.error)
                  ? rulesQuery.error.detail
                  : "No fue posible consultar .lexdag/rules.yaml."}
              </AlertDescription>
            </Alert>
          ) : !data ? null : (
            <>
              {rules.length === 0 ? (
                <Alert variant="neutral">
                  <AlertDescription>
                    El archivo de reglas existe pero no declara invariantes activas.
                  </AlertDescription>
                </Alert>
              ) : (
                <div className="overflow-x-auto rounded-md border border-[#C8C0B2]">
                  <table data-testid="rules-table" className="w-full text-left text-xs">
                    <thead className="border-b border-[#C8C0B2] bg-[#F3EFE7] font-semibold text-[#545863]">
                      <tr>
                        <th className="px-3 py-2.5">ID</th>
                        <th className="px-3 py-2.5">Izquierda</th>
                        <th className="px-3 py-2.5">Operador</th>
                        <th className="px-3 py-2.5">Derecha</th>
                        <th className="px-3 py-2.5">Mensaje</th>
                      </tr>
                    </thead>
                    <tbody className="divide-y divide-[#EFEAE0]">
                      {rules.map((rule) => (
                        <tr key={rule.id} className="align-top">
                          <td className="px-3 py-2.5 font-mono font-medium text-[#1E3A5F]">
                            {rule.id}
                          </td>
                          <td className="px-3 py-2.5 font-mono text-[#1E2028]">
                            {rule.left.doc_key} · {rule.left.term}
                          </td>
                          <td className="px-3 py-2.5">
                            <Badge variant="info" className="font-mono">
                              {rule.op}
                            </Badge>
                          </td>
                          <td className="px-3 py-2.5 font-mono text-[#1E2028]">
                            {rule.right.doc_key} · {rule.right.term}
                          </td>
                          <td className="px-3 py-2.5 text-[#1E2028]">
                            {rule.message}
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              )}

              <details className="rounded-md border border-[#C8C0B2] bg-[#FAF8F4]">
                <summary className="cursor-pointer px-4 py-2.5 text-sm font-medium text-[#1E2028] focus-visible:outline-2 focus-visible:outline-[#1E3A5F]">
                  Ver YAML original (solo lectura)
                </summary>
                <pre className="overflow-x-auto border-t border-[#C8C0B2] bg-white p-4 font-mono text-xs leading-relaxed text-[#1E2028]">
                  {data.rules_yaml}
                </pre>
              </details>
            </>
          )}
        </CardContent>
      </Card>

      <AlertDialog open={deleteOpen} onOpenChange={setDeleteOpen}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Eliminar .lexdag/rules.yaml</AlertDialogTitle>
            <AlertDialogDescription>
              Esta acción creará una confirmación en{" "}
              <code className="font-mono text-xs">{branch}</code> eliminando el
              archivo de reglas interdocumento.
            </AlertDialogDescription>
          </AlertDialogHeader>
          <form onSubmit={(e) => void handleDeleteRules(e)} className="space-y-4">
            {deleteError ? (
              <Alert variant="danger" role="alert">
                <AlertDescription>{deleteError}</AlertDescription>
              </Alert>
            ) : null}
            <Field>
              <FieldLabel htmlFor="delete-rules-msg">
                Mensaje de confirmación (sin PII)
              </FieldLabel>
              <Input
                id="delete-rules-msg"
                placeholder="Eliminar reglas interdocumento obsoletas"
                value={deleteMsg}
                onChange={(e) => setDeleteMsg(e.target.value)}
                maxLength={500}
              />
            </Field>
            <AlertDialogFooter>
              <Button
                type="button"
                variant="outline"
                onClick={() => setDeleteOpen(false)}
                disabled={deleting}
              >
                Cancelar
              </Button>
              <Button type="submit" variant="destructive" disabled={deleting}>
                {deleting ? "Eliminando…" : "Confirmar eliminación"}
              </Button>
            </AlertDialogFooter>
          </form>
        </AlertDialogContent>
      </AlertDialog>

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
