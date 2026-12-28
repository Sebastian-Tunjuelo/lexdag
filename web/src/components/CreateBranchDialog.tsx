import { useState, type FormEvent } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { createBranch } from "@/lib/api/client";
import { isApiProblemError } from "@/lib/api/errors";
import { validateBranchName } from "@/lib/utils";
import {
  AlertDialog,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Field, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";

interface CreateBranchDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  orgId: string;
  repoId: string;
  fromBranch: string;
  navigateToDocKey?: string;
}

export function CreateBranchDialog({
  open,
  onOpenChange,
  orgId,
  repoId,
  fromBranch,
  navigateToDocKey,
}: CreateBranchDialogProps) {
  const queryClient = useQueryClient();
  const navigate = useNavigate();

  const [name, setName] = useState("");
  const [fieldError, setFieldError] = useState<string | null>(null);
  const [serverError, setServerError] = useState<string | null>(null);
  const [submitting, setSubmitting] = useState(false);

  const handleClose = (nextOpen: boolean) => {
    if (!nextOpen) {
      setFieldError(null);
      setServerError(null);
    }
    onOpenChange(nextOpen);
  };

  const handleSubmit = async (e: FormEvent) => {
    e.preventDefault();
    const validationErr = validateBranchName(name);
    if (validationErr) {
      setFieldError(validationErr);
      return;
    }
    setFieldError(null);
    setServerError(null);
    setSubmitting(true);
    try {
      const created = await createBranch(orgId, repoId, {
        name: name.trim(),
        from_branch: fromBranch,
      });
      await queryClient.invalidateQueries({
        queryKey: ["branches", orgId, repoId],
      });
      setName("");
      onOpenChange(false);
      if (navigateToDocKey) {
        void navigate({
          to: "/orgs/$orgId/repos/$repoId/branches/$branch/docs/$docKey",
          params: {
            orgId,
            repoId,
            branch: created.name,
            docKey: navigateToDocKey,
          },
          search: { panel: "edit" },
        });
      } else {
        void navigate({
          to: "/orgs/$orgId/repos/$repoId/branches/$branch/docs",
          params: { orgId, repoId, branch: created.name },
        });
      }
    } catch (err) {
      if (isApiProblemError(err)) {
        setServerError(err.detail);
      } else {
        setServerError("No fue posible crear la rama de trabajo.");
      }
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <AlertDialog open={open} onOpenChange={handleClose}>
      <AlertDialogContent data-testid="create-branch-dialog">
        <AlertDialogHeader>
          <AlertDialogTitle>Crear rama de trabajo</AlertDialogTitle>
          <AlertDialogDescription>
            Parte del estado actual de{" "}
            <code className="font-mono text-xs text-[#1E2028]">
              {fromBranch}
            </code>{" "}
            para editar documentos o reglas sin modificar directamente la rama
            protegida.
          </AlertDialogDescription>
        </AlertDialogHeader>

        <form onSubmit={(e) => void handleSubmit(e)} className="space-y-4">
          {serverError ? (
            <Alert variant="danger" role="alert">
              <AlertDescription>{serverError}</AlertDescription>
            </Alert>
          ) : null}

          <Field>
            <FieldLabel htmlFor="new-branch-name">
              Nombre de la rama (un solo segmento)
            </FieldLabel>
            <Input
              id="new-branch-name"
              data-testid="create-branch-name-input"
              placeholder="ejemplo: ajuste-sla-q1"
              value={name}
              onChange={(e) => {
                setName(e.target.value);
                if (fieldError) setFieldError(null);
              }}
              aria-invalid={Boolean(fieldError)}
              autoFocus
            />
            {fieldError ? <FieldError>{fieldError}</FieldError> : null}
          </Field>

          <AlertDialogFooter>
            <Button
              type="button"
              variant="outline"
              onClick={() => handleClose(false)}
              disabled={submitting}
            >
              Cancelar
            </Button>
            <Button data-testid="create-branch-submit" type="submit" disabled={submitting}>
              {submitting ? "Creando rama…" : "Crear rama"}
            </Button>
          </AlertDialogFooter>
        </form>
      </AlertDialogContent>
    </AlertDialog>
  );
}
