import { useEffect, useRef, useState } from "react";
import { Link, useNavigate } from "@tanstack/react-router";
import { useQuery } from "@tanstack/react-query";
import {
  CheckCircle2,
  GitCommitHorizontal,
  GitMerge,
  Network,
  ShieldAlert,
  ShieldCheck,
  XCircle,
} from "lucide-react";
import {
  getCommit,
  listCommits,
  verifyCommit,
  type CommitVerifyReport,
} from "@/lib/api/client";
import { isApiProblemError } from "@/lib/api/errors";
import {
  cn,
  formatDateTime,
  shortHash,
  signerTypeLabel,
} from "@/lib/utils";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";
import { BranchWorkspaceLayout } from "@/components/BranchWorkspaceLayout";
import { CopyButton } from "@/components/CopyButton";

interface CommitHistoryPageProps {
  orgId: string;
  repoId: string;
  branch: string;
  selectedCommitHash?: string;
}

export function CommitHistoryPage({
  orgId,
  repoId,
  branch,
  selectedCommitHash,
}: CommitHistoryPageProps) {
  const navigate = useNavigate();

  const [verifying, setVerifying] = useState(false);
  const [verifyResult, setVerifyResult] = useState<CommitVerifyReport | null>(
    null,
  );
  const [verifyError, setVerifyError] = useState<string | null>(null);
  const verifyReqIdRef = useRef(0);

  const commitsQuery = useQuery({
    queryKey: ["commits", orgId, repoId, branch],
    queryFn: () => listCommits(orgId, repoId, { branch, limit: 50 }),
  });

  const commits = commitsQuery.data ?? [];
  const activeCommitHash = selectedCommitHash ?? commits[0]?.commit_hash ?? null;

  const detailQuery = useQuery({
    queryKey: ["commit-detail", orgId, repoId, activeCommitHash],
    queryFn: () => getCommit(orgId, repoId, activeCommitHash as string),
    enabled: Boolean(activeCommitHash),
  });

  // Reinicia el resultado de verificación e invalida solicitudes en vuelo al cambiar de confirmación.
  useEffect(() => {
    verifyReqIdRef.current += 1;
    setVerifying(false);
    setVerifyResult(null);
    setVerifyError(null);
  }, [orgId, repoId, activeCommitHash]);

  const handleSelectCommit = (commitHash: string) => {
    void navigate({
      to: "/orgs/$orgId/repos/$repoId/branches/$branch/history",
      params: { orgId, repoId, branch },
      search: { commit: commitHash },
    });
  };

  // Verificación criptográfica histórica exclusivamente bajo demanda explícita.
  const handleVerifyCommit = async () => {
    if (!activeCommitHash) return;
    const reqId = ++verifyReqIdRef.current;
    setVerifying(true);
    setVerifyError(null);
    setVerifyResult(null);
    try {
      const report = await verifyCommit(orgId, repoId, activeCommitHash);
      if (reqId !== verifyReqIdRef.current) return;
      setVerifyResult(report);
    } catch (err) {
      if (reqId !== verifyReqIdRef.current) return;
      setVerifyError(
        isApiProblemError(err)
          ? err.detail
          : "No fue posible verificar criptográficamente la confirmación.",
      );
    } finally {
      if (reqId === verifyReqIdRef.current) {
        setVerifying(false);
      }
    }
  };

  const detail = detailQuery.data;

  return (
    <BranchWorkspaceLayout
      orgId={orgId}
      repoId={repoId}
      branch={branch}
      activeSection="history"
    >
      <div data-testid="commit-history-page" className="mb-4 flex flex-wrap items-start justify-between gap-3">
        <div>
          <h1 className="font-serif text-3xl font-semibold tracking-tight text-[#1E2028]">
            Historial de confirmaciones
          </h1>
          <p className="mt-1 text-sm text-[#545863]">
            Inspecciona el Merkle DAG de la rama{" "}
            <code className="font-mono text-xs text-[#1E2028]">{branch}</code> y
            verifica firmas Ed25519 bajo demanda (anti-backdating D-17).
          </p>
        </div>
        <Button asChild variant="outline" size="sm">
          <Link
            data-testid="open-dag-graph-link"
            to="/orgs/$orgId/repos/$repoId/graph"
            params={{ orgId, repoId }}
            search={{
              branch,
              commit: activeCommitHash ?? undefined,
            }}
          >
            <Network className="h-4 w-4" aria-hidden="true" />
            Ver en Grafo DAG
          </Link>
        </Button>
      </div>

      <div className="grid grid-cols-1 gap-5 xl:grid-cols-[380px_minmax(0,1fr)]">
        {/* Lista cronológica */}
        <section aria-label="Lista de confirmaciones" className="space-y-2.5">
          {commitsQuery.isLoading ? (
            <div className="space-y-2" aria-busy="true">
              <Skeleton className="h-24 w-full" />
              <Skeleton className="h-24 w-full" />
              <Skeleton className="h-24 w-full" />
            </div>
          ) : commitsQuery.isError ? (
            <Alert variant="danger" role="alert">
              <AlertTitle>Error al cargar historial</AlertTitle>
              <AlertDescription>
                {isApiProblemError(commitsQuery.error)
                  ? commitsQuery.error.detail
                  : "No fue posible consultar las confirmaciones de la rama."}
              </AlertDescription>
            </Alert>
          ) : commits.length === 0 ? (
            <Alert variant="neutral">
              <AlertDescription>
                Esta rama aún no tiene confirmaciones registradas.
              </AlertDescription>
            </Alert>
          ) : (
            <ul data-testid="commit-history-list" className="space-y-2">
              {commits.map((commit) => {
                const parents = commit.parent_hashes ?? [];
                const isGenesis = parents.length === 0;
                const isMerge = parents.length >= 2;
                const isSelected = commit.commit_hash === activeCommitHash;

                return (
                  <li key={commit.commit_hash}>
                    <button
                      type="button"
                      onClick={() => handleSelectCommit(commit.commit_hash)}
                      aria-current={isSelected ? "true" : undefined}
                      className={cn(
                        "w-full cursor-pointer rounded-lg border p-3.5 text-left transition-colors focus-visible:outline-2 focus-visible:outline-[#1E3A5F]",
                        isSelected
                          ? "border-[#1E3A5F] bg-[#EDF2F7]/70"
                          : "border-[#C8C0B2] bg-white hover:bg-[#FAF8F4]",
                      )}
                    >
                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <span className="font-mono text-xs font-semibold text-[#1E3A5F]">
                          {shortHash(commit.commit_hash, 12)}
                        </span>
                        <span className="text-[11px] text-[#545863]">
                          {formatDateTime(commit.server_received_at)}
                        </span>
                      </div>

                      <p className="mt-1.5 text-sm font-medium text-[#1E2028]">
                        {commit.message}
                      </p>

                      <div className="mt-2 flex flex-wrap items-center gap-1.5">
                        {isGenesis ? (
                          <Badge variant="neutral">Génesis C0</Badge>
                        ) : null}
                        {isMerge ? (
                          <Badge variant="info">
                            <GitMerge className="h-3 w-3" aria-hidden="true" />
                            Fusión
                          </Badge>
                        ) : null}
                        {commit.gate_attestation_hash ? (
                          <Badge variant="success">
                            <ShieldCheck className="h-3 w-3" aria-hidden="true" />
                            Compuerta atestada
                          </Badge>
                        ) : null}
                        <Badge variant="neutral">
                          {signerTypeLabel(commit.signer_type)} ·{" "}
                          <span className="font-mono">
                            {shortHash(commit.signer_key_id, 8)}
                          </span>
                        </Badge>
                      </div>
                    </button>
                  </li>
                );
              })}
            </ul>
          )}
        </section>

        {/* Detalle del manifiesto y verificación bajo demanda */}
        <section aria-label="Detalle de confirmación" className="min-w-0">
          {!activeCommitHash ? (
            <Alert variant="neutral">
              <AlertDescription>
                Selecciona una confirmación del listado para inspeccionar su
                manifiesto y firma Ed25519.
              </AlertDescription>
            </Alert>
          ) : detailQuery.isLoading ? (
            <Skeleton className="h-72 w-full" />
          ) : detailQuery.isError ? (
            <Alert variant="danger" role="alert">
              <AlertTitle>No se pudo cargar la confirmación</AlertTitle>
              <AlertDescription>
                {isApiProblemError(detailQuery.error)
                  ? detailQuery.error.detail
                  : "Error al consultar el manifiesto de la confirmación."}
              </AlertDescription>
            </Alert>
          ) : !detail ? null : (
            <Card data-testid="commit-detail-card">
              <CardHeader className="border-b border-[#EFEAE0]">
                <div className="flex flex-wrap items-start justify-between gap-3">
                  <div className="min-w-0">
                    <div className="flex items-center gap-2">
                      <GitCommitHorizontal
                        className="h-4 w-4 text-[#1E3A5F]"
                        aria-hidden="true"
                      />
                      <span className="font-mono text-xs text-[#545863]">
                        {detail.version}
                      </span>
                    </div>
                    <CardTitle className="mt-1 text-xl">
                      {detail.message}
                    </CardTitle>
                    <CardDescription className="mt-1 font-mono text-xs break-all">
                      {detail.commit_hash}
                    </CardDescription>
                  </div>

                  <div className="flex flex-wrap items-center gap-2">
                    <CopyButton
                      value={detail.commit_hash}
                      label="Copiar commit_hash completo"
                    />
                    <Button
                      data-testid="verify-commit-button"
                      onClick={() => void handleVerifyCommit()}
                      disabled={verifying}
                    >
                      <ShieldCheck className="h-4 w-4" aria-hidden="true" />
                      {verifying
                        ? "Verificando…"
                        : "Verificar firma e integridad"}
                    </Button>
                  </div>
                </div>
              </CardHeader>

              <CardContent className="space-y-5 pt-5">
                {verifyError ? (
                  <Alert variant="danger" role="alert" aria-live="assertive">
                    <AlertTitle>Error al verificar firma</AlertTitle>
                    <AlertDescription>{verifyError}</AlertDescription>
                  </Alert>
                ) : null}

                {verifyResult ? (
                  <Alert
                    variant={verifyResult.valid ? "success" : "danger"}
                    role="status"
                    aria-live="polite"
                    data-testid="verify-result"
                  >
                    <AlertTitle className="flex items-center gap-2">
                      {verifyResult.valid ? (
                        <>
                          <CheckCircle2 className="h-4 w-4" aria-hidden="true" />
                          Válida
                        </>
                      ) : (
                        <>
                          <XCircle className="h-4 w-4" aria-hidden="true" />
                          Inválida
                        </>
                      )}
                    </AlertTitle>
                    <AlertDescription className="space-y-2 text-xs">
                      <p>
                        Documentos verificados:{" "}
                        <strong className="font-mono">
                          {verifyResult.documents_verified}
                        </strong>{" "}
                        · Firmante:{" "}
                        <strong>{signerTypeLabel(verifyResult.signer_type)}</strong>{" "}
                        (<code className="font-mono">{verifyResult.signer_key_id}</code>) ·
                        Recibida por servidor:{" "}
                        <strong>{formatDateTime(verifyResult.server_received_at)}</strong>
                      </p>
                      {verifyResult.key_revoked ? (
                        <p className="flex items-start gap-1.5 rounded border border-[#D6B06D] bg-[#FBF3E4] p-2 text-[#6E4006]">
                          <ShieldAlert
                            className="mt-0.5 h-3.5 w-3.5 shrink-0"
                            aria-hidden="true"
                          />
                          <span>
                            Esta clave fue revocada posteriormente; la validez se
                            evalúa históricamente contra la fecha de recepción del
                            servidor (anti-backdating D-17).
                          </span>
                        </p>
                      ) : null}
                      {!verifyResult.valid &&
                      (verifyResult.failure_code || verifyResult.failure_detail) ? (
                        <p className="font-mono">
                          {verifyResult.failure_code}:{" "}
                          {verifyResult.failure_detail}
                        </p>
                      ) : null}
                    </AlertDescription>
                  </Alert>
                ) : null}

                <dl className="grid grid-cols-1 gap-3 text-xs sm:grid-cols-2">
                  <div className="rounded-md border border-[#E4DDD0] bg-[#FAF8F4] p-3">
                    <dt className="font-semibold text-[#545863]">repo_tree_hash</dt>
                    <dd className="mt-1 flex items-center justify-between gap-2 font-mono text-[#1E2028]">
                      <span className="truncate">{detail.repo_tree_hash}</span>
                      <CopyButton
                        value={detail.repo_tree_hash}
                        label="Copiar repo_tree_hash"
                        className="h-6 w-6 shrink-0"
                      />
                    </dd>
                  </div>

                  {detail.rules_hash ? (
                    <div className="rounded-md border border-[#E4DDD0] bg-[#FAF8F4] p-3">
                      <dt className="font-semibold text-[#545863]">rules_hash</dt>
                      <dd className="mt-1 flex items-center justify-between gap-2 font-mono text-[#1E2028]">
                        <span className="truncate">{detail.rules_hash}</span>
                        <CopyButton
                          value={detail.rules_hash}
                          label="Copiar rules_hash"
                          className="h-6 w-6 shrink-0"
                        />
                      </dd>
                    </div>
                  ) : null}

                  <div className="rounded-md border border-[#E4DDD0] bg-[#FAF8F4] p-3">
                    <dt className="font-semibold text-[#545863]">
                      Autor (UUID opaco)
                    </dt>
                    <dd className="mt-1 flex items-center justify-between gap-2 font-mono text-[#1E2028]">
                      <span className="truncate">{detail.author_id}</span>
                      <CopyButton
                        value={detail.author_id}
                        label="Copiar author_id"
                        className="h-6 w-6 shrink-0"
                      />
                    </dd>
                  </div>

                  <div className="rounded-md border border-[#E4DDD0] bg-[#FAF8F4] p-3">
                    <dt className="font-semibold text-[#545863]">Firmante</dt>
                    <dd className="mt-1 text-[#1E2028]">
                      {signerTypeLabel(detail.signer_type)} ·{" "}
                      <span className="font-mono">{shortHash(detail.signer_key_id, 12)}</span>
                    </dd>
                  </div>

                  <div className="rounded-md border border-[#E4DDD0] bg-[#FAF8F4] p-3">
                    <dt className="font-semibold text-[#545863]">
                      Fecha autorada (UTC)
                    </dt>
                    <dd className="mt-1 text-[#1E2028]">
                      {formatDateTime(detail.authored_at_rfc3339)}
                    </dd>
                  </div>

                  <div className="rounded-md border border-[#E4DDD0] bg-[#FAF8F4] p-3">
                    <dt className="font-semibold text-[#545863]">
                      Recepción servidor
                    </dt>
                    <dd className="mt-1 text-[#1E2028]">
                      {formatDateTime(detail.server_received_at)}
                    </dd>
                  </div>

                  <div className="rounded-md border border-[#E4DDD0] bg-[#FAF8F4] p-3 sm:col-span-2">
                    <dt className="font-semibold text-[#545863]">
                      signature_hex
                    </dt>
                    <dd className="mt-1 flex items-center justify-between gap-2 font-mono text-[#1E2028]">
                      <span className="truncate">{detail.signature_hex}</span>
                      <CopyButton
                        value={detail.signature_hex}
                        label="Copiar firma Ed25519"
                        className="h-6 w-6 shrink-0"
                      />
                    </dd>
                  </div>

                  {detail.gate_attestation_hash ? (
                    <div className="rounded-md border border-[#8CC0A4] bg-[#EAF4EE] p-3 sm:col-span-2">
                      <dt className="font-semibold text-[#165435]">
                        gate_attestation_hash (fusión con compuertas)
                      </dt>
                      <dd className="mt-1 flex items-center justify-between gap-2 font-mono text-[#165435]">
                        <span className="truncate">
                          {detail.gate_attestation_hash}
                        </span>
                        <CopyButton
                          value={detail.gate_attestation_hash}
                          label="Copiar gate_attestation_hash"
                          className="h-6 w-6 shrink-0"
                        />
                      </dd>
                    </div>
                  ) : null}
                </dl>

                {/* Padres navegables */}
                <div>
                  <h3 className="mb-2 text-xs font-semibold tracking-wider text-[#545863] uppercase">
                    Confirmaciones padre
                  </h3>
                  {(detail.parent_hashes ?? []).length === 0 ? (
                    <p className="text-xs text-[#545863]">
                      Commit génesis (sin padres).
                    </p>
                  ) : (
                    <div className="flex flex-wrap gap-2">
                      {(detail.parent_hashes ?? []).map((ph) => (
                        <button
                          key={ph}
                          type="button"
                          onClick={() => handleSelectCommit(ph)}
                          className="inline-flex cursor-pointer items-center gap-1 rounded-md border border-[#9FB1C8] bg-[#EDF2F7] px-2.5 py-1 font-mono text-xs text-[#1E3A5F] hover:bg-[#DCE6F2] focus-visible:outline-2 focus-visible:outline-[#1E3A5F]"
                        >
                          {shortHash(ph, 12)}
                        </button>
                      ))}
                    </div>
                  )}
                </div>

                {/* Manifiesto de documentos */}
                <div>
                  <h3 className="mb-2 text-xs font-semibold tracking-wider text-[#545863] uppercase">
                    Documentos en este manifiesto ({(detail.documents ?? []).length})
                  </h3>
                  {(detail.documents ?? []).length === 0 ? (
                    <p className="text-xs text-[#545863]">
                      Sin documentos en esta confirmación.
                    </p>
                  ) : (
                    <div className="overflow-x-auto rounded-md border border-[#C8C0B2]">
                      <table className="w-full text-left text-xs">
                        <thead className="border-b border-[#C8C0B2] bg-[#F3EFE7] font-semibold text-[#545863]">
                          <tr>
                            <th className="px-3 py-2">Documento</th>
                            <th className="px-3 py-2">Clave</th>
                            <th className="px-3 py-2">Tipo</th>
                            <th className="px-3 py-2">doc_tree_hash</th>
                          </tr>
                        </thead>
                        <tbody className="divide-y divide-[#EFEAE0]">
                          {(detail.documents ?? []).map((doc) => (
                            <tr key={doc.doc_key}>
                              <td className="px-3 py-2 font-medium text-[#1E2028]">
                                <Link
                                  to="/orgs/$orgId/repos/$repoId/branches/$branch/docs/$docKey"
                                  params={{
                                    orgId,
                                    repoId,
                                    branch,
                                    docKey: doc.doc_key,
                                  }}
                                  search={{}}
                                  className="text-[#1E3A5F] underline-offset-2 hover:underline"
                                >
                                  {doc.title || doc.doc_key}
                                </Link>
                              </td>
                              <td className="px-3 py-2 font-mono text-[#545863]">
                                {doc.doc_key}
                              </td>
                              <td className="px-3 py-2">
                                <Badge variant="neutral">{doc.doc_type}</Badge>
                              </td>
                              <td className="px-3 py-2 font-mono text-[#545863]">
                                {shortHash(doc.doc_tree_hash, 12)}
                              </td>
                            </tr>
                          ))}
                        </tbody>
                      </table>
                    </div>
                  )}
                </div>
              </CardContent>
            </Card>
          )}
        </section>
      </div>
    </BranchWorkspaceLayout>
  );
}
