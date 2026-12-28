import { useState, type FormEvent } from "react";
import { Link, useNavigate } from "@tanstack/react-router";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import {
  Archive,
  FileText,
  FolderGit2,
  GitBranch,
  GitPullRequest,
  History,
  Plus,
} from "lucide-react";
import { createRepo, listRepos } from "@/lib/api/client";
import { isApiProblemError } from "@/lib/api/errors";
import { useWorkspace } from "@/lib/workspace-context";
import { canWriteRole, shortHash, validateRepoSlug } from "@/lib/utils";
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
import { Textarea } from "@/components/ui/textarea";
import { CopyButton } from "@/components/CopyButton";

interface ReposIndexPageProps {
  orgId: string;
  includeArchived: boolean;
}

export function ReposIndexPage({
  orgId,
  includeArchived,
}: ReposIndexPageProps) {
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const { session } = useWorkspace();

  const activeRole = (session.memberships ?? []).find(
    (m) => m.organization_id === orgId,
  )?.role;
  const canWrite = canWriteRole(activeRole);

  const [createOpen, setCreateOpen] = useState(false);
  const [slug, setSlug] = useState("");
  const [name, setName] = useState("");
  const [description, setDescription] = useState("");
  const [slugError, setSlugError] = useState<string | null>(null);
  const [nameError, setNameError] = useState<string | null>(null);
  const [createError, setCreateError] = useState<string | null>(null);
  const [creating, setCreating] = useState(false);

  const reposQuery = useQuery({
    queryKey: ["repos", orgId, includeArchived],
    queryFn: () => listRepos(orgId, includeArchived),
  });

  const repos = reposQuery.data ?? [];

  const handleToggleArchived = (checked: boolean) => {
    void navigate({
      to: "/orgs/$orgId/repos",
      params: { orgId },
      search: checked ? { archived: true } : {},
    });
  };

  const handleCreateRepo = async (e: FormEvent) => {
    e.preventDefault();
    const sErr = validateRepoSlug(slug);
    const nErr = name.trim().length === 0 ? "Ingresa un nombre legible para el repositorio." : null;
    setSlugError(sErr);
    setNameError(nErr);
    if (sErr || nErr) return;

    setCreateError(null);
    setCreating(true);
    try {
      const created = await createRepo(orgId, {
        slug: slug.trim(),
        name: name.trim(),
        description,
      });
      await queryClient.invalidateQueries({ queryKey: ["repos", orgId] });
      setSlug("");
      setName("");
      setDescription("");
      setCreateOpen(false);
      void navigate({
        to: "/orgs/$orgId/repos/$repoId/branches/$branch/docs",
        params: {
          orgId,
          repoId: created.id,
          branch: created.default_branch || "main",
        },
      });
    } catch (err) {
      if (isApiProblemError(err)) {
        setCreateError(err.detail);
      } else {
        setCreateError("No fue posible crear el repositorio contractual.");
      }
    } finally {
      setCreating(false);
    }
  };

  return (
    <main data-testid="repos-index-page" className="mx-auto max-w-[1440px] px-4 py-6 sm:px-6">
      <div className="mb-6 flex flex-wrap items-end justify-between gap-4 border-b border-[#C8C0B2] pb-4">
        <div>
          <h1 className="font-serif text-3xl font-semibold tracking-tight text-[#1E2028]">
            Repositorios contractuales
          </h1>
          <p className="mt-1 text-sm text-[#545863]">
            Explora tus documentos canónicos, propuestas de cambio, reglas
            interdocumento e historial verificable Ed25519.
          </p>
        </div>

        <div className="flex flex-wrap items-center gap-3">
          <label className="inline-flex cursor-pointer items-center gap-2 rounded-md border border-[#8F8677] bg-white px-3 py-1.5 text-sm text-[#1E2028]">
            <input
              type="checkbox"
              checked={includeArchived}
              onChange={(e) => handleToggleArchived(e.target.checked)}
              className="h-4 w-4 accent-[#1E3A5F]"
            />
            <span>Incluir archivados</span>
          </label>
          {canWrite ? (
            <Button data-testid="create-repo-toggle" size="sm" onClick={() => setCreateOpen(true)}>
              <Plus className="h-3.5 w-3.5" aria-hidden="true" />
              Nuevo repositorio
            </Button>
          ) : null}
        </div>
      </div>

      <AlertDialog
        open={createOpen}
        onOpenChange={(nextOpen) => {
          if (!nextOpen) {
            setSlugError(null);
            setNameError(null);
            setCreateError(null);
          }
          setCreateOpen(nextOpen);
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Nuevo repositorio contractual</AlertDialogTitle>
            <AlertDialogDescription>
              Crea un repositorio con rama principal protegida{" "}
              <code className="font-mono text-xs">main</code> y confirmación
              génesis firmada por el servidor.
            </AlertDialogDescription>
          </AlertDialogHeader>
          <form data-testid="create-repo-form" onSubmit={(e) => void handleCreateRepo(e)} className="space-y-4">
            {createError ? (
              <Alert variant="danger" role="alert">
                <AlertDescription>{createError}</AlertDescription>
              </Alert>
            ) : null}
            <Field>
              <FieldLabel htmlFor="new-repo-slug">Slug</FieldLabel>
              <Input
                id="new-repo-slug"
                placeholder="contratos-saas-2026"
                value={slug}
                onChange={(e) => {
                  setSlug(e.target.value);
                  if (slugError) setSlugError(null);
                }}
                aria-invalid={Boolean(slugError)}
              />
              {slugError ? <FieldError>{slugError}</FieldError> : null}
            </Field>
            <Field>
              <FieldLabel htmlFor="new-repo-name">Nombre</FieldLabel>
              <Input
                id="new-repo-name"
                placeholder="Contratos SaaS 2026"
                value={name}
                onChange={(e) => {
                  setName(e.target.value);
                  if (nameError) setNameError(null);
                }}
                aria-invalid={Boolean(nameError)}
              />
              {nameError ? <FieldError>{nameError}</FieldError> : null}
            </Field>
            <Field>
              <FieldLabel htmlFor="new-repo-description">
                Descripción (opcional, sin PII)
              </FieldLabel>
              <Textarea
                id="new-repo-description"
                value={description}
                onChange={(e) => setDescription(e.target.value)}
                rows={2}
              />
            </Field>
            <AlertDialogFooter>
              <Button
                type="button"
                variant="outline"
                onClick={() => setCreateOpen(false)}
                disabled={creating}
              >
                Cancelar
              </Button>
              <Button type="submit" disabled={creating}>
                {creating ? "Creando…" : "Crear repositorio"}
              </Button>
            </AlertDialogFooter>
          </form>
        </AlertDialogContent>
      </AlertDialog>

      {reposQuery.isLoading ? (
        <div
          className="grid grid-cols-1 gap-4 md:grid-cols-2 lg:grid-cols-3"
          aria-busy="true"
          aria-label="Cargando repositorios"
        >
          <Skeleton className="h-44 w-full" />
          <Skeleton className="h-44 w-full" />
          <Skeleton className="h-44 w-full" />
        </div>
      ) : reposQuery.isError ? (
        <Alert variant="danger" role="alert" aria-live="assertive">
          <AlertTitle>Error al cargar repositorios</AlertTitle>
          <AlertDescription className="space-y-2">
            <p>
              {isApiProblemError(reposQuery.error)
                ? reposQuery.error.detail
                : "No fue posible consultar los repositorios de la organización."}
            </p>
            <Button
              variant="outline"
              size="sm"
              onClick={() => void reposQuery.refetch()}
            >
              Reintentar
            </Button>
          </AlertDescription>
        </Alert>
      ) : repos.length === 0 ? (
        <Alert variant="neutral">
          <AlertTitle>Sin repositorios contractuales</AlertTitle>
          <AlertDescription>
            {includeArchived
              ? "Esta organización aún no registra repositorios (activos ni archivados)."
              : "No hay repositorios activos en esta organización. Crea uno desde la CLI (lexdag repo create) o siembra el dataset demostrativo con just seed."}
          </AlertDescription>
        </Alert>
      ) : (
        <div data-testid="repos-list" className="grid grid-cols-1 gap-4 md:grid-cols-2 lg:grid-cols-3">
          {repos.map((repo) => {
            const branch = repo.default_branch || "main";
            return (
              <Card key={repo.id} className="flex flex-col justify-between">
                <CardHeader>
                  <div className="flex items-start justify-between gap-2">
                    <div className="flex items-center gap-2 min-w-0">
                      <FolderGit2
                        className="h-4 w-4 shrink-0 text-[#1E3A5F]"
                        aria-hidden="true"
                      />
                      <CardTitle className="truncate text-lg">
                        {repo.name}
                      </CardTitle>
                    </div>
                    {repo.archived_at ? (
                      <Badge variant="warning">
                        <Archive className="h-3 w-3" aria-hidden="true" />
                        Archivado
                      </Badge>
                    ) : null}
                  </div>
                  <p className="font-mono text-xs text-[#545863]">{repo.slug}</p>
                  {repo.description ? (
                    <CardDescription>{repo.description}</CardDescription>
                  ) : null}
                </CardHeader>

                <CardContent className="space-y-4">
                  <div className="flex flex-wrap items-center gap-3 text-xs text-[#545863]">
                    <span className="inline-flex items-center gap-1 rounded border border-[#C8C0B2] bg-[#F3EFE7] px-2 py-0.5 font-mono text-[#1E2028]">
                      <GitBranch className="h-3 w-3" aria-hidden="true" />
                      {branch}
                    </span>
                    <span className="inline-flex items-center gap-1 font-mono">
                      HEAD: {shortHash(repo.head_commit_hash, 10)}
                      {repo.head_commit_hash ? (
                        <CopyButton
                          value={repo.head_commit_hash}
                          label={`Copiar hash HEAD de ${repo.name}`}
                          className="h-6 w-6"
                        />
                      ) : null}
                    </span>
                  </div>

                  <div className="flex flex-wrap items-center gap-2 border-t border-[#EFEAE0] pt-3">
                    <Button asChild size="sm">
                      <Link
                        to="/orgs/$orgId/repos/$repoId/branches/$branch/docs"
                        params={{ orgId, repoId: repo.id, branch }}
                      >
                        <FileText className="h-3.5 w-3.5" aria-hidden="true" />
                        Documentos
                      </Link>
                    </Button>
                    <Button asChild variant="outline" size="sm">
                      <Link
                        to="/orgs/$orgId/repos/$repoId/prs"
                        params={{ orgId, repoId: repo.id }}
                        search={{}}
                      >
                        <GitPullRequest
                          className="h-3.5 w-3.5"
                          aria-hidden="true"
                        />
                        Propuestas (PRs)
                      </Link>
                    </Button>
                    <Button asChild variant="ghost" size="sm">
                      <Link
                        to="/orgs/$orgId/repos/$repoId/branches/$branch/history"
                        params={{ orgId, repoId: repo.id, branch }}
                        search={{}}
                      >
                        <History className="h-3.5 w-3.5" aria-hidden="true" />
                        Historial
                      </Link>
                    </Button>
                  </div>
                </CardContent>
              </Card>
            );
          })}
        </div>
      )}
    </main>
  );
}
