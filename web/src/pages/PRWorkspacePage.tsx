import { useEffect, useState, type FormEvent } from "react";
import { useNavigate } from "@tanstack/react-router";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Plus } from "lucide-react";
import {
  createPR,
  listBranches,
  listPRs,
  type PRStatusFilter,
} from "@/lib/api/client";
import { isApiProblemError } from "@/lib/api/errors";
import { useWorkspace } from "@/lib/workspace-context";
import { canWriteRole } from "@/lib/utils";
import { Alert, AlertDescription } from "@/components/ui/alert";
import {
  AlertDialog,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { Button } from "@/components/ui/button";
import { Field, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";
import { PRDetailView } from "@/components/PRDetailView";
import { PRListPanel } from "@/components/PRListPanel";

interface PRWorkspacePageProps {
  orgId: string;
  repoId: string;
  prId?: string;
  statusFilter: PRStatusFilter;
  newFromBranch?: string;
  resolvedNotice?: boolean;
}

export function PRWorkspacePage({
  orgId,
  repoId,
  prId,
  statusFilter,
  newFromBranch,
  resolvedNotice = false,
}: PRWorkspacePageProps) {
  const { session } = useWorkspace();
  const navigate = useNavigate();
  const queryClient = useQueryClient();

  const activeRole = (session.memberships ?? []).find(
    (m) => m.organization_id === orgId,
  )?.role;
  const canWrite = canWriteRole(activeRole);

  const prsQuery = useQuery({
    queryKey: ["prs", orgId, repoId, statusFilter],
    queryFn: () => listPRs(orgId, repoId, statusFilter),
  });

  const branchesQuery = useQuery({
    queryKey: ["branches", orgId, repoId],
    queryFn: () => listBranches(orgId, repoId),
    enabled: canWrite,
  });

  const workingBranches = (branchesQuery.data ?? []).filter(
    (b) => !b.is_protected,
  );
  const prs = prsQuery.data ?? [];

  const [createOpen, setCreateOpen] = useState(Boolean(newFromBranch));
  const [sourceBranch, setSourceBranch] = useState(newFromBranch ?? "");
  const [title, setTitle] = useState("");
  const [description, setDescription] = useState("");
  const [fieldError, setFieldError] = useState<string | null>(null);
  const [createError, setCreateError] = useState<string | null>(null);
  const [creating, setCreating] = useState(false);

  useEffect(() => {
    setSourceBranch(newFromBranch ?? "");
    setTitle("");
    setDescription("");
    setFieldError(null);
    setCreateError(null);
    setCreateOpen(Boolean(newFromBranch));
  }, [orgId, repoId, newFromBranch]);

  useEffect(() => {
    if (!sourceBranch && workingBranches.length > 0 && workingBranches[0]) {
      setSourceBranch(workingBranches[0].name);
    }
  }, [sourceBranch, workingBranches]);

  const handleStatusFilterChange = (nextStatus: PRStatusFilter) => {
    if (prId) {
      void navigate({
        to: "/orgs/$orgId/repos/$repoId/prs/$prId",
        params: { orgId, repoId, prId },
        search: { status: nextStatus },
      });
    } else {
      void navigate({
        to: "/orgs/$orgId/repos/$repoId/prs",
        params: { orgId, repoId },
        search: { status: nextStatus },
      });
    }
  };

  const handleSelectPR = (nextPRId: string) => {
    void navigate({
      to: "/orgs/$orgId/repos/$repoId/prs/$prId",
      params: { orgId, repoId, prId: nextPRId },
      search: { status: statusFilter },
    });
  };

  const handleResetPRSelection = () => {
    void navigate({
      to: "/orgs/$orgId/repos/$repoId/prs",
      params: { orgId, repoId },
      search: { status: statusFilter },
      replace: true,
    });
  };

  const handleCreatePR = async (e: FormEvent) => {
    e.preventDefault();
    const t = title.trim();
    const d = description.trim();
    if (!sourceBranch) {
      setFieldError("Selecciona una rama de trabajo con cambios respecto a main.");
      return;
    }
    if (!t || t.length > 200) {
      setFieldError("El título debe tener entre 1 y 200 caracteres.");
      return;
    }
    if (d.length > 4000) {
      setFieldError("La descripción no puede superar 4000 caracteres.");
      return;
    }
    setFieldError(null);
    setCreateError(null);
    setCreating(true);
    try {
      const created = await createPR(orgId, repoId, {
        source_branch: sourceBranch,
        title: t,
        description: d,
      });
      await queryClient.invalidateQueries({ queryKey: ["prs", orgId, repoId] });
      setTitle("");
      setDescription("");
      setCreateOpen(false);
      void navigate({
        to: "/orgs/$orgId/repos/$repoId/prs/$prId",
        params: { orgId, repoId, prId: created.id },
        search: { status: "open" },
      });
    } catch (err) {
      if (isApiProblemError(err)) {
        setCreateError(err.detail);
      } else {
        setCreateError("No fue posible abrir la propuesta de cambio.");
      }
    } finally {
      setCreating(false);
    }
  };

  return (
    <main data-testid="pr-workspace-page" className="mx-auto max-w-[1440px] px-4 py-5 sm:px-6 space-y-4">
      {canWrite ? (
        <div className="flex justify-end">
          <Button data-testid="new-pr-toggle" size="sm" onClick={() => setCreateOpen(true)}>
            <Plus className="h-3.5 w-3.5" aria-hidden="true" />
            Nueva propuesta (PR)
          </Button>
        </div>
      ) : null}

      <div className="grid grid-cols-1 gap-5 lg:grid-cols-[320px_minmax(0,1fr)]">
        <PRListPanel
          statusFilter={statusFilter}
          onStatusFilterChange={handleStatusFilterChange}
          prs={prs}
          loading={prsQuery.isLoading}
          errorMessage={
            prsQuery.isError
              ? isApiProblemError(prsQuery.error)
                ? prsQuery.error.detail
                : "No fue posible consultar las propuestas de cambio."
              : null
          }
          errorStatus={
            prsQuery.isError && isApiProblemError(prsQuery.error)
              ? prsQuery.error.status
              : undefined
          }
          selectedPRId={prId ?? null}
          onSelectPR={handleSelectPR}
          onResetSelection={handleResetPRSelection}
        />

        <div className="min-w-0">
          {prId ? (
            <PRDetailView
              orgId={orgId}
              repoId={repoId}
              prId={prId}
              activeRole={activeRole}
              resolvedNotice={resolvedNotice}
              onOpenConflicts={() => {
                void navigate({
                  to: "/orgs/$orgId/repos/$repoId/prs/$prId/conflicts",
                  params: { orgId, repoId, prId },
                });
              }}
              onResetPRSelection={handleResetPRSelection}
            />
          ) : (
            <div className="flex min-h-[260px] flex-col items-center justify-center rounded-lg border border-dashed border-[#C8C0B2] bg-white/60 p-8 text-center">
              <p className="font-serif text-lg text-[#1E2028]">
                Selecciona una propuesta de cambio para revisar sus compuertas
              </p>
              <p className="mt-1 text-sm text-[#545863]">
                Elige una propuesta del panel izquierdo para inspeccionar el diff
                estructural, las citas verificables, las verificaciones y emitir
                decisiones humanas (HITL).
              </p>
            </div>
          )}
        </div>
      </div>

      <AlertDialog
        open={createOpen}
        onOpenChange={(nextOpen) => {
          if (!nextOpen) {
            setFieldError(null);
            setCreateError(null);
          }
          setCreateOpen(nextOpen);
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Nueva propuesta de cambio (PR)</AlertDialogTitle>
            <AlertDialogDescription>
              Propón los cambios de una rama de trabajo hacia{" "}
              <code className="font-mono text-xs">main</code> para evaluación de
              las 4 Compuertas de Fusión.
            </AlertDialogDescription>
          </AlertDialogHeader>
          <form data-testid="new-pr-form" onSubmit={(e) => void handleCreatePR(e)} className="space-y-4">
            {createError ? (
              <Alert variant="danger" role="alert">
                <AlertDescription>{createError}</AlertDescription>
              </Alert>
            ) : null}

            <Field>
              <FieldLabel htmlFor="new-pr-branch">Rama origen</FieldLabel>
              <select
                id="new-pr-branch"
                value={sourceBranch}
                onChange={(e) => setSourceBranch(e.target.value)}
                className="h-9 w-full rounded-md border border-[#8F8677] bg-white px-2.5 font-mono text-xs text-[#1E2028] focus-visible:outline-2 focus-visible:outline-[#1E3A5F]"
              >
                {workingBranches.length === 0 ? (
                  <option value="">Sin ramas de trabajo disponibles</option>
                ) : (
                  workingBranches.map((b) => (
                    <option key={b.name} value={b.name}>
                      {b.name}
                    </option>
                  ))
                )}
              </select>
            </Field>

            <Field>
              <FieldLabel htmlFor="new-pr-title">Título</FieldLabel>
              <Input
                id="new-pr-title"
                placeholder="Ejemplo: Actualizar SLA de disponibilidad a 99.9%"
                value={title}
                onChange={(e) => setTitle(e.target.value)}
                maxLength={200}
              />
            </Field>

            <Field>
              <FieldLabel htmlFor="new-pr-desc">
                Descripción (opcional, sin datos personales / PII)
              </FieldLabel>
              <Textarea
                id="new-pr-desc"
                placeholder="Contexto de la modificación contractual"
                value={description}
                onChange={(e) => setDescription(e.target.value)}
                maxLength={4000}
                rows={3}
              />
            </Field>

            {fieldError ? <FieldError>{fieldError}</FieldError> : null}

            <AlertDialogFooter>
              <Button
                type="button"
                variant="outline"
                onClick={() => setCreateOpen(false)}
                disabled={creating}
              >
                Cancelar
              </Button>
              <Button
                data-testid="new-pr-submit"
                type="submit"
                disabled={creating || workingBranches.length === 0}
              >
                {creating ? "Creando PR…" : "Abrir propuesta"}
              </Button>
            </AlertDialogFooter>
          </form>
        </AlertDialogContent>
      </AlertDialog>
    </main>
  );
}
