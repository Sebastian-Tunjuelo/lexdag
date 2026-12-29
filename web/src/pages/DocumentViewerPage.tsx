import { Suspense, lazy, useEffect, useMemo, useRef, useState, type FormEvent } from "react";
import { Link, useNavigate } from "@tanstack/react-router";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import {
  AlertTriangle,
  BookOpen,
  GitBranch,
  History,
  Link2,
  Pencil,
  Save,
  Shield,
  Trash2,
} from "lucide-react";
import {
  createCommit,
  getBranchDocument,
  getBranchTree,
  getRepo,
  parseMarkdown,
  type ClauseSnapshot,
} from "@/lib/api/client";
import { isApiProblemError } from "@/lib/api/errors";
import { useWorkspace } from "@/lib/workspace-context";
import { canWriteRole, cn, shortHash } from "@/lib/utils";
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
import { Field, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Skeleton } from "@/components/ui/skeleton";
import { BranchWorkspaceLayout } from "@/components/BranchWorkspaceLayout";
import { CopyButton } from "@/components/CopyButton";
import { CreateBranchDialog } from "@/components/CreateBranchDialog";
import { DocumentBlamePanel } from "@/components/DocumentBlamePanel";
import type { MarkdownValidationState } from "@/components/MarkdownSplitEditor";

const MarkdownSplitEditor = lazy(() =>
  import("@/components/MarkdownSplitEditor").then((m) => ({
    default: m.MarkdownSplitEditor,
  })),
);

interface DocumentViewerPageProps {
  orgId: string;
  repoId: string;
  branch: string;
  docKey: string;
  clauseId?: string;
  panel: "reader" | "blame" | "edit";
}

function headingTagClass(level: number): string {
  switch (level) {
    case 1:
      return "text-2xl font-semibold";
    case 2:
      return "text-xl font-semibold";
    case 3:
      return "text-lg font-semibold";
    default:
      return "text-base font-semibold";
  }
}

function renderHeading(clause: ClauseSnapshot) {
  const cls = cn(
    "font-serif tracking-tight text-[#1E2028]",
    headingTagClass(clause.level),
  );
  const text = clause.raw_heading;
  switch (clause.level) {
    case 1:
      return <h2 className={cls}>{text}</h2>;
    case 2:
      return <h3 className={cls}>{text}</h3>;
    case 3:
      return <h4 className={cls}>{text}</h4>;
    case 4:
      return <h5 className={cls}>{text}</h5>;
    default:
      return <h6 className={cls}>{text}</h6>;
  }
}

export function DocumentViewerPage({
  orgId,
  repoId,
  branch,
  docKey,
  clauseId,
  panel,
}: DocumentViewerPageProps) {
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const { session } = useWorkspace();

  const activeRole = (session.memberships ?? []).find(
    (m) => m.organization_id === orgId,
  )?.role;
  const canWrite = canWriteRole(activeRole);

  const repoQuery = useQuery({
    queryKey: ["repo", orgId, repoId],
    queryFn: () => getRepo(orgId, repoId),
  });

  const treeQuery = useQuery({
    queryKey: ["branch-tree", orgId, repoId, branch],
    queryFn: () => getBranchTree(orgId, repoId, branch),
  });

  const docQuery = useQuery({
    queryKey: ["branch-doc", orgId, repoId, branch, docKey],
    queryFn: () => getBranchDocument(orgId, repoId, branch, docKey),
  });

  const doc = docQuery.data;
  const hasPreamble = Boolean(doc && doc.preamble_hash !== "");
  const isProtected = Boolean(treeQuery.data?.is_protected ?? branch === "main");
  const headHash = treeQuery.data?.head_commit_hash ?? doc?.commit_hash ?? "";

  const [draftMarkdown, setDraftMarkdown] = useState("");
  const [commitMessage, setCommitMessage] = useState("");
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
  const [saveError, setSaveError] = useState<string | null>(null);
  const [isCASConflict, setIsCASConflict] = useState(false);
  const [saving, setSaving] = useState(false);
  const [deleteOpen, setDeleteOpen] = useState(false);
  const [deleteMsg, setDeleteMsg] = useState("");
  const [deleteError, setDeleteError] = useState<string | null>(null);
  const [isDeleteCASConflict, setIsDeleteCASConflict] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const [newBranchOpen, setNewBranchOpen] = useState(false);
  const draftLoadedKeyRef = useRef<string | null>(null);
  const docIdentity = `${orgId}:${repoId}:${branch}:${docKey}`;

  // Reinicia errores y borradores transitorios al cambiar de documento, rama o repositorio.
  useEffect(() => {
    draftLoadedKeyRef.current = null;
    setCommitMessage("");
    setMessageError(null);
    setSaveError(null);
    setIsCASConflict(false);
    setDeleteOpen(false);
    setDeleteMsg("");
    setDeleteError(null);
    setIsDeleteCASConflict(false);
  }, [docIdentity]);

  // Carga el borrador una sola vez por documento al entrar a edición (no pisa cambios en refetches).
  useEffect(() => {
    if (panel === "edit" && doc?.raw_markdown && draftLoadedKeyRef.current !== docIdentity) {
      setDraftMarkdown(doc.raw_markdown);
      draftLoadedKeyRef.current = docIdentity;
    }
  }, [panel, doc?.raw_markdown, docIdentity]);

  // Fuente única Go: solo invocamos POST /api/v1/parse cuando existe preámbulo,
  // cacheando de forma inmutable por doc_tree_hash.
  const preambleQuery = useQuery({
    queryKey: ["parse-preamble", orgId, doc?.doc_tree_hash],
    queryFn: () => parseMarkdown(doc!.raw_markdown),
    enabled: Boolean(doc && hasPreamble),
    staleTime: Infinity,
  });

  const clauses = useMemo(() => doc?.clauses ?? [], [doc]);
  const termEntries = useMemo(() => {
    if (!doc?.terms) return [];
    return Object.entries(doc.terms).sort(([a], [b]) => a.localeCompare(b));
  }, [doc]);

  const validTargetIds = useMemo(() => {
    const ids = new Set<string>();
    if (hasPreamble) ids.add("preambulo");
    for (const c of clauses) {
      ids.add(c.id);
    }
    return ids;
  }, [hasPreamble, clauses]);

  const danglingKeys = useMemo(() => {
    const set = new Set<string>();
    for (const ref of preambleQuery.data?.dangling_refs ?? []) {
      set.add(`${ref.from_clause_id}->${ref.target_id}`);
    }
    return set;
  }, [preambleQuery.data]);

  const clauseMissing = Boolean(
    doc && clauseId && panel === "reader" && !validTargetIds.has(clauseId),
  );

  // Desplaza suavemente hacia la cláusula o preámbulo resaltado cuando cambia ?clause=.
  useEffect(() => {
    if (panel !== "reader" || !clauseId || !doc || clauseMissing) return;
    const domId =
      clauseId === "preambulo" ? "clause-preambulo" : `clause-${clauseId}`;
    const el = document.getElementById(domId);
    if (el) {
      if (typeof el.scrollIntoView === "function") {
        el.scrollIntoView({ behavior: "smooth", block: "center" });
      }
      el.focus({ preventScroll: true });
    }
  }, [panel, clauseId, doc, clauseMissing]);

  const handleSelectPanel = (nextPanel: "reader" | "blame" | "edit") => {
    if (nextPanel === "edit" && doc?.raw_markdown) {
      setDraftMarkdown(doc.raw_markdown);
      draftLoadedKeyRef.current = docIdentity;
      setSaveError(null);
      setIsCASConflict(false);
    }
    void navigate({
      to: "/orgs/$orgId/repos/$repoId/branches/$branch/docs/$docKey",
      params: { orgId, repoId, branch, docKey },
      search: {
        clause: nextPanel === "edit" ? undefined : clauseId || undefined,
        panel: nextPanel,
      },
    });
  };

  const invalidateAfterCommit = async () => {
    await Promise.all([
      queryClient.invalidateQueries({ queryKey: ["branches", orgId, repoId] }),
      queryClient.invalidateQueries({ queryKey: ["branch-tree", orgId, repoId, branch] }),
      queryClient.invalidateQueries({ queryKey: ["branch-doc", orgId, repoId, branch] }),
      queryClient.invalidateQueries({ queryKey: ["branch-rules", orgId, repoId, branch] }),
      queryClient.invalidateQueries({ queryKey: ["commits", orgId, repoId] }),
      queryClient.invalidateQueries({ queryKey: ["prs", orgId, repoId] }),
      queryClient.invalidateQueries({ queryKey: ["pr-detail", orgId, repoId] }),
      queryClient.invalidateQueries({ queryKey: ["pr-diff", orgId, repoId] }),
    ]);
  };

  const handleSaveCommit = async (e: FormEvent) => {
    e.preventDefault();
    const msg = commitMessage.trim();
    if (!msg || msg.length > 500) {
      setMessageError("Escribe un mensaje de confirmación de 1 a 500 caracteres (sin PII).");
      return;
    }
    if (!headHash || !validation.valid) return;

    setMessageError(null);
    setSaveError(null);
    setIsCASConflict(false);
    setSaving(true);
    try {
      await createCommit(orgId, repoId, branch, {
        expected_parent_hash: headHash,
        message: msg,
        documents: [{ markdown: draftMarkdown }],
      });
      setCommitMessage("");
      await invalidateAfterCommit();
      void navigate({
        to: "/orgs/$orgId/repos/$repoId/branches/$branch/docs/$docKey",
        params: {
          orgId,
          repoId,
          branch,
          docKey: validation.docKey ?? docKey,
        },
        search: { panel: "reader" },
      });
    } catch (err) {
      if (isApiProblemError(err)) {
        setSaveError(err.detail);
        setIsCASConflict(err.status === 409 && err.code === "NON_FAST_FORWARD");
      } else {
        setSaveError("No fue posible guardar la confirmación en la rama.");
      }
    } finally {
      setSaving(false);
    }
  };

  const handleDeleteDocument = async (e: FormEvent) => {
    e.preventDefault();
    const msg = deleteMsg.trim();
    if (!msg || msg.length > 500) {
      setDeleteError("Escribe un mensaje de confirmación de 1 a 500 caracteres.");
      return;
    }
    if (!headHash) return;

    setDeleteError(null);
    setIsDeleteCASConflict(false);
    setDeleting(true);
    try {
      await createCommit(orgId, repoId, branch, {
        expected_parent_hash: headHash,
        message: msg,
        deleted_doc_keys: [docKey],
      });
      setDeleteOpen(false);
      setDeleteMsg("");
      await invalidateAfterCommit();
      void navigate({
        to: "/orgs/$orgId/repos/$repoId/branches/$branch/docs",
        params: { orgId, repoId, branch },
      });
    } catch (err) {
      if (isApiProblemError(err)) {
        setDeleteError(err.detail);
        setIsDeleteCASConflict(err.status === 409 && err.code === "NON_FAST_FORWARD");
      } else {
        setDeleteError("No fue posible eliminar el documento.");
      }
    } finally {
      setDeleting(false);
    }
  };

  const handleJumpToClause = (targetId: string) => {
    void navigate({
      to: "/orgs/$orgId/repos/$repoId/branches/$branch/docs/$docKey",
      params: { orgId, repoId, branch, docKey },
      search: {
        clause: targetId,
        panel: "reader",
      },
    });
  };

  const handleOpenClauseBlame = (targetId: string) => {
    void navigate({
      to: "/orgs/$orgId/repos/$repoId/branches/$branch/docs/$docKey",
      params: { orgId, repoId, branch, docKey },
      search: {
        clause: targetId,
        panel: "blame",
      },
    });
  };

  const handleClearClauseBlame = () => {
    void navigate({
      to: "/orgs/$orgId/repos/$repoId/branches/$branch/docs/$docKey",
      params: { orgId, repoId, branch, docKey },
      search: { panel: "blame" },
    });
  };

  const renderRefChip = (fromId: string, targetId: string) => {
    const isBroken =
      !validTargetIds.has(targetId) || danglingKeys.has(`${fromId}->${targetId}`);
    if (isBroken) {
      return (
        <span
          key={`${fromId}-${targetId}`}
          className="inline-flex items-center gap-1 rounded-full border border-[#D99B9B] bg-[#FAEDED] px-2.5 py-0.5 text-xs font-medium text-[#7D1F1F]"
        >
          <AlertTriangle className="h-3 w-3" aria-hidden="true" />
          <span className="font-mono">#{targetId}</span>
          <span>Referencia rota</span>
        </span>
      );
    }
    return (
      <button
        key={`${fromId}-${targetId}`}
        type="button"
        onClick={() => handleJumpToClause(targetId)}
        className="inline-flex cursor-pointer items-center gap-1 rounded-full border border-[#9FB1C8] bg-[#EDF2F7] px-2.5 py-0.5 font-mono text-xs font-medium text-[#1E3A5F] transition-colors hover:bg-[#DCE6F2] focus-visible:outline-2 focus-visible:outline-[#1E3A5F]"
      >
        <Link2 className="h-3 w-3" aria-hidden="true" />
        #{targetId}
      </button>
    );
  };

  return (
    <BranchWorkspaceLayout
      orgId={orgId}
      repoId={repoId}
      branch={branch}
      activeSection="docs"
      activeDocKey={docKey}
      activeClauseId={clauseId}
      hasPreamble={hasPreamble}
      clauses={clauses}
    >
      {/* Barra contextual */}
      <div data-testid="document-viewer-page" className="mb-4 flex flex-wrap items-center justify-between gap-3 rounded-lg border border-[#C8C0B2] bg-[#F3EFE7] px-4 py-2.5">
        <nav aria-label="Miga de pan" className="flex flex-wrap items-center gap-1.5 text-xs text-[#545863]">
          <span className="font-medium text-[#1E2028]">
            {repoQuery.data?.name ?? shortHash(repoId, 8)}
          </span>
          <span aria-hidden="true">/</span>
          <span className="font-mono text-[#1E2028]">{branch}</span>
          <span aria-hidden="true">/</span>
          <span className="font-mono font-semibold text-[#1E3A5F]">{docKey}</span>
        </nav>

        <div className="flex flex-wrap items-center gap-2">
          <div
            role="group"
            aria-label="Modo de vista del documento"
            className="inline-flex rounded-md border border-[#8F8677] bg-white p-0.5"
          >
            <button
              type="button"
              data-testid="doc-reader-tab"
              onClick={() => handleSelectPanel("reader")}
              aria-pressed={panel === "reader"}
              className={cn(
                "inline-flex cursor-pointer items-center gap-1.5 rounded px-2.5 py-1 text-xs font-medium transition-colors focus-visible:outline-2 focus-visible:outline-[#1E3A5F]",
                panel === "reader"
                  ? "bg-[#1E3A5F] text-white"
                  : "text-[#545863] hover:text-[#1E2028]",
              )}
            >
              <BookOpen className="h-3.5 w-3.5" aria-hidden="true" />
              Lectura editorial
            </button>
            <button
              type="button"
              data-testid="doc-blame-tab"
              onClick={() => handleSelectPanel("blame")}
              aria-pressed={panel === "blame"}
              className={cn(
                "inline-flex cursor-pointer items-center gap-1.5 rounded px-2.5 py-1 text-xs font-medium transition-colors focus-visible:outline-2 focus-visible:outline-[#1E3A5F]",
                panel === "blame"
                  ? "bg-[#1E3A5F] text-white"
                  : "text-[#545863] hover:text-[#1E2028]",
              )}
            >
              <History className="h-3.5 w-3.5" aria-hidden="true" />
              Atribución
            </button>
            {canWrite && !isProtected ? (
              <button
                type="button"
                data-testid="doc-edit-tab"
                onClick={() => handleSelectPanel("edit")}
                aria-pressed={panel === "edit"}
                className={cn(
                  "inline-flex cursor-pointer items-center gap-1.5 rounded px-2.5 py-1 text-xs font-medium transition-colors focus-visible:outline-2 focus-visible:outline-[#1E3A5F]",
                  panel === "edit"
                    ? "bg-[#1E3A5F] text-white"
                    : "text-[#545863] hover:text-[#1E2028]",
                )}
              >
                <Pencil className="h-3.5 w-3.5" aria-hidden="true" />
                Editar
              </button>
            ) : null}
          </div>

          <Button asChild variant="outline" size="sm">
            <Link
              to="/orgs/$orgId/repos/$repoId/branches/$branch/history"
              params={{ orgId, repoId, branch }}
              search={{}}
            >
              <History className="h-3.5 w-3.5" aria-hidden="true" />
              Historial de rama
            </Link>
          </Button>
        </div>
      </div>

      {canWrite && isProtected ? (
        <div className="mb-4 flex flex-wrap items-center justify-between gap-3 rounded-md border border-[#9FB1C8] bg-[#EDF2F7] px-4 py-2.5 text-xs text-[#1E2028]">
          <span className="inline-flex items-center gap-1.5">
            <Shield className="h-3.5 w-3.5 text-[#1E3A5F]" aria-hidden="true" />
            Rama protegida (<code className="font-mono">{branch}</code>): no se permite editar ni eliminar directamente aquí.
          </span>
          <Button
            type="button"
            data-testid="doc-create-branch-button"
            variant="outline"
            size="sm"
            onClick={() => setNewBranchOpen(true)}
          >
            <GitBranch className="h-3.5 w-3.5" aria-hidden="true" />
            Crear rama de trabajo para editar
          </Button>
        </div>
      ) : null}

      {docQuery.isLoading ? (
        <div
          className="space-y-4 rounded-lg border border-[#C8C0B2] bg-white p-8"
          aria-busy="true"
          aria-label="Cargando documento"
        >
          <Skeleton className="h-9 w-2/3" />
          <Skeleton className="h-24 w-full" />
          <Skeleton className="h-40 w-full" />
        </div>
      ) : docQuery.isError ? (
        <Alert variant="danger" role="alert" aria-live="assertive">
          <AlertTitle>
            {isApiProblemError(docQuery.error) && docQuery.error.status === 404
              ? `El documento "${docKey}" no existe en la rama "${branch}"`
              : "No se pudo cargar el documento"}
          </AlertTitle>
          <AlertDescription className="space-y-3">
            <p>
              {isApiProblemError(docQuery.error)
                ? docQuery.error.detail
                : "Ocurrió un error inesperado al consultar el documento."}
            </p>
            <Button asChild variant="outline" size="sm">
              <Link
                to="/orgs/$orgId/repos/$repoId/branches/$branch/docs"
                params={{ orgId, repoId, branch }}
              >
                Ver árbol documental de {branch}
              </Link>
            </Button>
          </AlertDescription>
        </Alert>
      ) : !doc ? null : panel === "edit" && canWrite && !isProtected ? (
        <form onSubmit={(e) => void handleSaveCommit(e)} className="space-y-4">
          {saveError ? (
            <Alert variant="danger" role="alert" aria-live="assertive">
              <AlertTriangle className="h-4 w-4" aria-hidden="true" />
              <AlertTitle>
                {isCASConflict
                  ? "Conflicto de concurrencia (409 NON_FAST_FORWARD)"
                  : "No se pudo guardar la confirmación"}
              </AlertTitle>
              <AlertDescription className="space-y-2">
                <p>{saveError}</p>
                <p className="text-xs">
                  Tu borrador permanece intacto en el editor para evitar pérdida de trabajo.
                </p>
                {isCASConflict ? (
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    onClick={() => {
                      setSaveError(null);
                      setIsCASConflict(false);
                      void treeQuery.refetch();
                      void docQuery.refetch();
                    }}
                  >
                    Recargar HEAD actual
                  </Button>
                ) : null}
              </AlertDescription>
            </Alert>
          ) : null}

          <Suspense
            fallback={
              <div
                role="status"
                aria-live="polite"
                className="rounded-lg border border-[#C8C0B2] bg-white p-6 space-y-3"
              >
                <p className="text-sm text-[#5A5349]">
                  Cargando editor Markdown…
                </p>
                <Skeleton className="h-64 w-full" />
              </div>
            }
          >
            <MarkdownSplitEditor
              key={docIdentity}
              value={draftMarkdown}
              onChange={setDraftMarkdown}
              ariaLabel={`Editor Markdown de ${docKey}`}
              onValidationChange={setValidation}
            />
          </Suspense>

          <div className="rounded-lg border border-[#C8C0B2] bg-white p-4 space-y-3">
            <Field>
              <FieldLabel htmlFor="edit-doc-commit-msg">
                Mensaje de confirmación (sin datos personales / PII)
              </FieldLabel>
              <Input
                id="edit-doc-commit-msg"
                data-testid="doc-commit-message-input"
                placeholder="Ejemplo: Ajustar plazo de respuesta en sección 2"
                value={commitMessage}
                onChange={(e) => {
                  setCommitMessage(e.target.value);
                  if (messageError) setMessageError(null);
                }}
                maxLength={500}
                aria-invalid={Boolean(messageError)}
              />
              {messageError ? <FieldError>{messageError}</FieldError> : null}
            </Field>

            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="flex flex-wrap items-center gap-3">
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  className="text-[#9B2C2C] hover:text-[#7D1F1F]"
                  onClick={() => setDeleteOpen(true)}
                >
                  <Trash2 className="h-3.5 w-3.5" aria-hidden="true" />
                  Eliminar documento
                </Button>
                <span className="text-xs text-[#545863]">
                  Firma servidor Ed25519 (
                  <code className="font-mono">signer_type: "server"</code>) · HEAD:{" "}
                  <code className="font-mono">{shortHash(headHash, 10)}</code>
                </span>
              </div>
              <Button
                data-testid="doc-commit-submit"
                type="submit"
                disabled={saving || !validation.valid || !headHash}
              >
                <Save className="h-3.5 w-3.5" aria-hidden="true" />
                {saving ? "Guardando…" : "Guardar confirmación"}
              </Button>
            </div>
          </div>
        </form>
      ) : panel === "blame" ? (
        <DocumentBlamePanel
          orgId={orgId}
          repoId={repoId}
          branch={branch}
          docKey={docKey}
          clauseId={clauseId}
          onSelectClauseHistory={handleOpenClauseBlame}
          onClearClauseHistory={handleClearClauseBlame}
        />
      ) : (
        <article data-testid="doc-reader-panel" className="rounded-lg border border-[#C8C0B2] bg-white p-6 sm:p-10 shadow-[0_1px_2px_rgba(30,32,40,0.04)]">
          {/* Cabecera documental */}
          <header className="border-b border-[#C8C0B2] pb-6">
            <div className="flex flex-wrap items-center gap-2">
              <Badge variant="info">{doc.doc_type}</Badge>
              <span className="font-mono text-xs text-[#545863]">
                {doc.doc_key}
              </span>
            </div>

            <h1 className="mt-2 font-serif text-3xl font-semibold tracking-tight text-[#1E2028] sm:text-4xl">
              {doc.title || doc.doc_key}
            </h1>

            <div className="mt-4 flex flex-wrap items-center gap-4 text-xs text-[#545863]">
              <span className="inline-flex items-center gap-1 font-mono">
                doc_tree_hash: {shortHash(doc.doc_tree_hash, 12)}
                <CopyButton
                  value={doc.doc_tree_hash}
                  label="Copiar doc_tree_hash"
                  className="h-6 w-6"
                />
              </span>
              <span className="inline-flex items-center gap-1 font-mono">
                confirmación:{" "}
                <Link
                  to="/orgs/$orgId/repos/$repoId/branches/$branch/history"
                  params={{ orgId, repoId, branch }}
                  search={{ commit: doc.commit_hash }}
                  className="text-[#1E3A5F] underline-offset-2 hover:underline"
                >
                  {shortHash(doc.commit_hash, 12)}
                </Link>
              </span>
            </div>
          </header>

          {clauseMissing ? (
            <Alert variant="warning" className="mt-5" aria-live="polite">
              <AlertTitle>Cláusula no encontrada</AlertTitle>
              <AlertDescription>
                El identificador{" "}
                <code className="font-mono text-xs">#{clauseId}</code> no existe
                en la versión vigente de este documento.
              </AlertDescription>
            </Alert>
          ) : null}

          {/* Portada de términos tipados */}
          {termEntries.length > 0 ? (
            <section
              aria-labelledby="terms-heading"
              className="mt-6 rounded-md border border-[#C8C0B2] bg-[#FAF8F4] p-4"
            >
              <h2
                id="terms-heading"
                className="mb-3 font-serif text-lg font-semibold text-[#1E2028]"
              >
                Términos de portada (terms:)
              </h2>
              <div className="overflow-x-auto">
                <table data-testid="doc-terms-table" className="w-full text-left text-xs">
                  <thead className="border-b border-[#C8C0B2] text-[#545863]">
                    <tr>
                      <th className="py-2 pr-4 font-semibold">Clave</th>
                      <th className="py-2 pr-4 font-semibold">Valor canónico</th>
                      <th className="py-2 pr-4 font-semibold">Unidad</th>
                      <th className="py-2 pr-4 font-semibold">Dimensión</th>
                      <th className="py-2 font-semibold">Moneda</th>
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-[#E4DDD0] font-mono">
                    {termEntries.map(([key, term]) => (
                      <tr key={key}>
                        <td className="py-2 pr-4 font-medium text-[#1E3A5F]">
                          {key}
                        </td>
                        <td className="py-2 pr-4 text-[#1E2028]">
                          {term.canonical_value}
                        </td>
                        <td className="py-2 pr-4 text-[#545863]">
                          {term.canonical_unit}
                        </td>
                        <td className="py-2 pr-4 text-[#545863]">
                          {term.dimension}
                        </td>
                        <td className="py-2 text-[#545863]">
                          {term.currency || "—"}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            </section>
          ) : null}

          {/* Preámbulo (parseado exclusivamente en Go vía POST /api/v1/parse) */}
          {hasPreamble ? (
            <section
              id="clause-preambulo"
              tabIndex={-1}
              aria-label="Preámbulo del documento"
              data-highlighted={clauseId === "preambulo" ? "true" : "false"}
              className={cn(
                "mt-8 rounded-md border p-5 transition-colors",
                clauseId === "preambulo"
                  ? "border-l-4 border-[#C8C0B2] border-l-[#1E3A5F] bg-[#F3EFE7]"
                  : "border-[#E4DDD0] bg-[#FAF8F4]/70",
              )}
            >
              <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
                <div className="flex flex-wrap items-center gap-2">
                  <h2 className="font-serif text-xl font-semibold text-[#1E2028]">
                    Preámbulo
                  </h2>
                  <Badge variant="neutral" className="font-mono">
                    #preambulo
                  </Badge>
                  <span className="inline-flex items-center gap-1 font-mono text-[11px] text-[#545863]">
                    {shortHash(doc.preamble_hash, 10)}
                    <CopyButton
                      value={doc.preamble_hash}
                      label="Copiar hash del preámbulo"
                      className="h-5 w-5"
                    />
                  </span>
                </div>
                <Button
                  variant="ghost"
                  size="sm"
                  onClick={() => handleOpenClauseBlame("preambulo")}
                >
                  <History className="h-3.5 w-3.5" aria-hidden="true" />
                  Atribución
                </Button>
              </div>

              {preambleQuery.isLoading ? (
                <Skeleton className="h-16 w-full" />
              ) : preambleQuery.isError ? (
                <Alert variant="warning">
                  <AlertDescription>
                    {isApiProblemError(preambleQuery.error)
                      ? preambleQuery.error.detail
                      : "No fue posible analizar el preámbulo en el servidor Go."}
                  </AlertDescription>
                </Alert>
              ) : preambleQuery.data ? (
                <>
                  <p className="clause-prose whitespace-pre-wrap text-[15.5px] text-[#1E2028]">
                    {preambleQuery.data.preamble}
                  </p>
                  {preambleQuery.data.preamble_links &&
                  preambleQuery.data.preamble_links.length > 0 ? (
                    <div className="mt-4 flex flex-wrap items-center gap-2">
                      <span className="text-xs font-medium text-[#545863]">
                        Referencias:
                      </span>
                      {preambleQuery.data.preamble_links.map((targetId) =>
                        renderRefChip("preambulo", targetId),
                      )}
                    </div>
                  ) : null}
                  {preambleQuery.data.dangling_refs &&
                  preambleQuery.data.dangling_refs.length > 0 ? (
                    <Alert variant="warning" className="mt-4">
                      <AlertTitle>Referencias colgantes detectadas</AlertTitle>
                      <AlertDescription>
                        <ul className="mt-1 list-disc pl-5 font-mono text-xs">
                          {preambleQuery.data.dangling_refs.map((ref, idx) => (
                            <li key={`${ref.from_clause_id}-${ref.target_id}-${idx}`}>
                              #{ref.from_clause_id} → #{ref.target_id} ({ref.code})
                            </li>
                          ))}
                        </ul>
                      </AlertDescription>
                    </Alert>
                  ) : null}
                </>
              ) : null}
            </section>
          ) : null}

          {/* Cláusulas */}
          <div data-testid="doc-clauses-list" className="mt-8 space-y-6">
            {clauses.length === 0 ? (
              <p className="text-sm text-[#545863]">
                Este documento no contiene cláusulas adicionales.
              </p>
            ) : (
              clauses.map((clause) => {
                const isHighlighted = clauseId === clause.id;
                const links = clause.links ?? [];
                return (
                  <section
                    key={clause.id}
                    id={`clause-${clause.id}`}
                    tabIndex={-1}
                    data-highlighted={isHighlighted ? "true" : "false"}
                    className={cn(
                      "rounded-md border p-5 transition-colors",
                      isHighlighted
                        ? "border-l-4 border-[#C8C0B2] border-l-[#1E3A5F] bg-[#F3EFE7]"
                        : "border-transparent border-b-[#EFEAE0] hover:border-[#E4DDD0] hover:bg-[#FAF8F4]/50",
                    )}
                  >
                    <div className="mb-2 flex flex-wrap items-start justify-between gap-2">
                      <div className="space-y-1">
                        {renderHeading(clause)}
                        <div className="flex flex-wrap items-center gap-2">
                          <Badge variant="neutral" className="font-mono">
                            #{clause.id}
                          </Badge>
                          <span className="inline-flex items-center gap-1 font-mono text-[11px] text-[#545863]">
                            {shortHash(clause.clause_hash, 10)}
                            <CopyButton
                              value={clause.clause_hash}
                              label={`Copiar hash de ${clause.id}`}
                              className="h-5 w-5"
                            />
                          </span>
                        </div>
                      </div>

                      <Button
                        variant="ghost"
                        size="sm"
                        onClick={() => handleOpenClauseBlame(clause.id)}
                      >
                        <History className="h-3.5 w-3.5" aria-hidden="true" />
                        Atribución
                      </Button>
                    </div>

                    {clause.normalized_body ? (
                      <p className="clause-prose mt-3 whitespace-pre-wrap text-[15.5px] text-[#1E2028]">
                        {clause.normalized_body}
                      </p>
                    ) : null}

                    {links.length > 0 ? (
                      <div className="mt-4 flex flex-wrap items-center gap-2">
                        <span className="text-xs font-medium text-[#545863]">
                          Referencias:
                        </span>
                        {links.map((targetId) =>
                          renderRefChip(clause.id, targetId),
                        )}
                      </div>
                    ) : null}
                  </section>
                );
              })
            )}
          </div>
        </article>
      )}

      <AlertDialog open={deleteOpen} onOpenChange={setDeleteOpen}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Eliminar documento «{docKey}»</AlertDialogTitle>
            <AlertDialogDescription>
              Se creará una confirmación en{" "}
              <code className="font-mono text-xs">{branch}</code> eliminando este
              documento de la versión vigente de la rama. El historial previo se
              conserva inmutable en el Merkle DAG.
            </AlertDialogDescription>
          </AlertDialogHeader>
          <form onSubmit={(e) => void handleDeleteDocument(e)} className="space-y-4">
            {deleteError ? (
              <Alert variant="danger" role="alert">
                <AlertDescription className="space-y-2">
                  <p>{deleteError}</p>
                  {isDeleteCASConflict ? (
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      onClick={() => {
                        setDeleteError(null);
                        setIsDeleteCASConflict(false);
                        void treeQuery.refetch();
                        void docQuery.refetch();
                      }}
                    >
                      Recargar HEAD actual
                    </Button>
                  ) : null}
                </AlertDescription>
              </Alert>
            ) : null}
            <Field>
              <FieldLabel htmlFor="delete-doc-msg">
                Mensaje de confirmación (sin PII)
              </FieldLabel>
              <Input
                id="delete-doc-msg"
                placeholder={`Eliminar documento ${docKey}`}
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
        navigateToDocKey={docKey}
      />
    </BranchWorkspaceLayout>
  );
}
