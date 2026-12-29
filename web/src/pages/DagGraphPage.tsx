import "@xyflow/react/dist/style.css";

import { useEffect, useMemo, useRef, useState } from "react";
import { Link, useNavigate } from "@tanstack/react-router";
import { useQuery } from "@tanstack/react-query";
import {
  Background,
  BackgroundVariant,
  Controls,
  MiniMap,
  ReactFlow,
  useReactFlow,
  type NodeMouseHandler,
} from "@xyflow/react";
import {
  CheckCircle2,
  GitCommitHorizontal,
  GitMerge,
  Network,
  Shield,
  ShieldAlert,
  ShieldCheck,
  XCircle,
} from "lucide-react";
import {
  getCommit,
  listBranches,
  listCommits,
  verifyCommit,
  type CommitVerifyReport,
} from "@/lib/api/client";
import { isApiProblemError } from "@/lib/api/errors";
import {
  buildDagLayout,
  DAG_MAX_COMMITS_WINDOW,
  type CommitDagFlowNode,
} from "@/lib/dag-layout";
import { formatDateTime, shortHash, signerTypeLabel } from "@/lib/utils";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";
import { CommitDagNode } from "@/components/CommitDagNode";
import { CopyButton } from "@/components/CopyButton";

const NODE_TYPES = {
  commitDag: CommitDagNode,
};

const DAG_ARIA_LABELS = {
  "controls.ariaLabel": "Controles del grafo",
  "controls.zoomIn.ariaLabel": "Acercar",
  "controls.zoomOut.ariaLabel": "Alejar",
  "controls.fitView.ariaLabel": "Ajustar vista",
  "minimap.ariaLabel": "Minimapa del grafo",
  "node.a11yDescription.default":
    "Pulsa Enter o Espacio para seleccionar una confirmación.",
  "node.a11yDescription.keyboardDisabled":
    "Pulsa Enter o Espacio para seleccionar una confirmación.",
  "edge.a11yDescription.default":
    "Arista de parentesco entre confirmaciones.",
};

function DagViewportController({ triggerKey }: { triggerKey: string }) {
  const { fitView } = useReactFlow();

  useEffect(() => {
    const rafId = window.requestAnimationFrame(() => {
      void fitView({ padding: 0.25, duration: 150 });
    });
    return () => {
      window.cancelAnimationFrame(rafId);
    };
  }, [fitView, triggerKey]);

  return null;
}

interface DagGraphPageProps {
  orgId: string;
  repoId: string;
  branch?: string;
  selectedCommitHash?: string;
}

export function DagGraphPage({
  orgId,
  repoId,
  branch,
  selectedCommitHash,
}: DagGraphPageProps) {
  const navigate = useNavigate();

  const [verifying, setVerifying] = useState(false);
  const [verifyResult, setVerifyResult] = useState<CommitVerifyReport | null>(null);
  const [verifyError, setVerifyError] = useState<string | null>(null);
  const verifyReqIdRef = useRef(0);

  const branchesQuery = useQuery({
    queryKey: ["branches", orgId, repoId],
    queryFn: () => listBranches(orgId, repoId),
  });

  const commitsQuery = useQuery({
    queryKey: ["commits", orgId, repoId, "dag", branch ?? "all"],
    queryFn: () =>
      listCommits(orgId, repoId, {
        branch: branch || undefined,
        limit: DAG_MAX_COMMITS_WINDOW,
      }),
  });

  const branches = branchesQuery.data ?? [];
  const commits = commitsQuery.data ?? [];

  const activeCommitHash = selectedCommitHash ?? commits[0]?.commit_hash ?? null;

  const layout = useMemo(
    () => buildDagLayout(commits, branches, activeCommitHash),
    [commits, branches, activeCommitHash],
  );

  const detailQuery = useQuery({
    queryKey: ["commit-detail", orgId, repoId, activeCommitHash],
    queryFn: () => getCommit(orgId, repoId, activeCommitHash as string),
    enabled: Boolean(activeCommitHash),
  });

  // Invalida cualquier verificación en vuelo y limpia resultados al cambiar de nodo.
  useEffect(() => {
    verifyReqIdRef.current += 1;
    setVerifying(false);
    setVerifyResult(null);
    setVerifyError(null);
  }, [orgId, repoId, activeCommitHash]);

  const handleBranchFilterChange = (nextBranch: string) => {
    void navigate({
      to: "/orgs/$orgId/repos/$repoId/graph",
      params: { orgId, repoId },
      search: {
        branch: nextBranch || undefined,
      },
    });
  };

  const handleSelectCommit = (commitHash: string) => {
    if (!commitHash) return;
    void navigate({
      to: "/orgs/$orgId/repos/$repoId/graph",
      params: { orgId, repoId },
      search: {
        branch: branch || undefined,
        commit: commitHash,
      },
    });
  };

  const handleNodeClick: NodeMouseHandler<CommitDagFlowNode> = (_event, node) => {
    handleSelectCommit(node.data.commit.commit_hash);
  };

  // Verificación criptográfica histórica exclusivamente bajo demanda explícita (0 llamadas al montar).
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
  const targetDocBranch =
    branch ||
    branches.find((b) => b.name === "main")?.name ||
    branches[0]?.name ||
    "main";

  return (
    <main
      data-testid="dag-graph-page"
      className="mx-auto max-w-[1440px] space-y-5 px-4 py-6 sm:px-6"
    >
      <header className="flex flex-wrap items-end justify-between gap-4 border-b border-[#C8C0B2] pb-4">
        <div className="space-y-1.5">
          <div className="flex items-center gap-2">
            <Network className="h-5 w-5 text-[#1E3A5F]" aria-hidden="true" />
            <h1 className="font-serif text-3xl font-semibold tracking-tight text-[#1E2028]">
              Grafo Merkle DAG
            </h1>
          </div>
          <p className="text-sm text-[#545863]">
            Topología multi-rama del repositorio, confirmaciones de fusión e
            inspección criptográfica Ed25519 bajo demanda (D-17).
          </p>
          <div className="flex flex-wrap items-center gap-3 pt-1 text-xs text-[#545863]">
            <span className="inline-flex items-center gap-1">
              <Shield className="h-3.5 w-3.5 text-[#1E3A5F]" aria-hidden="true" />
              Rama protegida
            </span>
            <span className="inline-flex items-center gap-1">
              <GitMerge className="h-3.5 w-3.5 text-[#1E3A5F]" aria-hidden="true" />
              Fusión 2 padres (arista discontinua)
            </span>
            <span className="inline-flex items-center gap-1">
              <ShieldCheck className="h-3.5 w-3.5 text-[#1D6B44]" aria-hidden="true" />
              Compuerta atestada
            </span>
          </div>
        </div>

        <div className="flex flex-wrap items-end gap-3">
          <div>
            <label
              htmlFor="dag-branch-filter"
              className="mb-1 block text-xs font-medium text-[#545863]"
            >
              Filtrar por rama
            </label>
            <select
              id="dag-branch-filter"
              data-testid="dag-branch-filter"
              value={branch ?? ""}
              onChange={(e) => handleBranchFilterChange(e.target.value)}
              disabled={branchesQuery.isLoading}
              className="h-9 min-w-0 max-w-[260px] truncate whitespace-nowrap rounded-md border border-[#8F8677] bg-white px-2.5 py-0 font-mono text-xs leading-normal text-[#1E2028] focus-visible:outline-2 focus-visible:outline-[#1E3A5F]"
            >
              <option value="">Todas las ramas</option>
              {branches.map((b) => (
                <option key={b.name} value={b.name}>
                  {b.name}
                  {b.is_protected ? " (Protegida)" : ""}
                </option>
              ))}
            </select>
          </div>

          <div>
            <label
              htmlFor="dag-commit-selector"
              className="mb-1 block text-xs font-medium text-[#545863]"
            >
              Índice accesible
            </label>
            <select
              id="dag-commit-selector"
              data-testid="dag-commit-selector"
              aria-label="Seleccionar confirmación en el grafo"
              value={activeCommitHash ?? ""}
              onChange={(e) => handleSelectCommit(e.target.value)}
              disabled={commits.length === 0}
              className="h-9 min-w-0 max-w-[260px] truncate whitespace-nowrap rounded-md border border-[#8F8677] bg-white px-2.5 py-0 font-mono text-xs leading-normal text-[#1E2028] focus-visible:outline-2 focus-visible:outline-[#1E3A5F]"
            >
              {commits.length === 0 ? (
                <option value="">Sin confirmaciones</option>
              ) : (
                commits.map((c) => (
                  <option key={c.commit_hash} value={c.commit_hash}>
                    {shortHash(c.commit_hash, 10)} — {c.message.slice(0, 38)}
                  </option>
                ))
              )}
            </select>
          </div>

          <Badge variant="neutral" data-testid="dag-commit-count">
            {commits.length} confirmación(es)
          </Badge>
        </div>
      </header>

      {layout.truncated ? (
        <Alert variant="info" data-testid="dag-truncated-notice">
          <AlertDescription>
            Mostrando las {DAG_MAX_COMMITS_WINDOW} confirmaciones más recientes.
            Filtra por rama para inspeccionar una línea histórica específica.
          </AlertDescription>
        </Alert>
      ) : null}

      <div className="grid grid-cols-1 gap-5 xl:grid-cols-[minmax(0,1fr)_400px]">
        {/* Lienzo interactivo @xyflow/react */}
        <section
          aria-label="Lienzo interactivo del grafo Merkle DAG"
          data-testid="dag-graph-canvas"
          className="min-h-[520px] overflow-hidden rounded-lg border border-[#C8C0B2] bg-[#FAF8F4] shadow-[0_1px_2px_rgba(30,32,40,0.04)]"
        >
          {commitsQuery.isLoading || branchesQuery.isLoading ? (
            <div
              className="flex h-[520px] flex-col justify-center gap-3 p-6"
              aria-busy="true"
              aria-label="Cargando grafo Merkle DAG"
            >
              <Skeleton className="h-24 w-64" />
              <Skeleton className="ml-24 h-24 w-64" />
              <Skeleton className="ml-48 h-24 w-64" />
            </div>
          ) : commitsQuery.isError ? (
            <div className="p-6">
              <Alert variant="danger" role="alert">
                <AlertTitle>No se pudo cargar el grafo DAG</AlertTitle>
                <AlertDescription>
                  {isApiProblemError(commitsQuery.error)
                    ? commitsQuery.error.detail
                    : "Error al consultar las confirmaciones del repositorio."}
                </AlertDescription>
              </Alert>
            </div>
          ) : commits.length === 0 ? (
            <div className="p-6">
              <Alert variant="neutral">
                <AlertDescription>
                  No hay confirmaciones registradas para el filtro seleccionado.
                </AlertDescription>
              </Alert>
            </div>
          ) : (
            <div className="h-[520px] w-full">
              <ReactFlow
                nodes={layout.nodes}
                edges={layout.edges}
                nodeTypes={NODE_TYPES}
                nodesDraggable={false}
                nodesConnectable={false}
                elementsSelectable
                onNodeClick={handleNodeClick}
                ariaLabelConfig={DAG_ARIA_LABELS}
                fitView
                fitViewOptions={{ padding: 0.25 }}
                minZoom={0.25}
                maxZoom={1.75}
                proOptions={{ hideAttribution: true }}
              >
                <DagViewportController
                  triggerKey={`${orgId}:${repoId}:${branch ?? "all"}:${layout.nodes.length}`}
                />
                <Background
                  variant={BackgroundVariant.Dots}
                  gap={18}
                  size={1.2}
                  color="#D5CEC2"
                />
                <Controls showInteractive={false} />
                <MiniMap
                  className="!bottom-3 !right-3"
                  style={{ width: 156, height: 96 }}
                  nodeColor={(node) =>
                    node.data?.hasGateAttestation
                      ? "#1D6B44"
                      : node.data?.isMerge
                        ? "#1E3A5F"
                        : "#C8C0B2"
                  }
                  maskColor="rgba(250, 248, 244, 0.72)"
                />
              </ReactFlow>
            </div>
          )}
        </section>

        {/* Panel lateral de detalle y verificación Ed25519 */}
        <section aria-label="Detalle del nodo seleccionado" data-testid="dag-commit-detail" className="min-w-0">
          {!activeCommitHash ? (
            <Alert variant="neutral">
              <AlertDescription>
                Selecciona un nodo en el grafo o en el índice accesible para
                inspeccionar su manifiesto y verificar su firma Ed25519.
              </AlertDescription>
            </Alert>
          ) : detailQuery.isLoading ? (
            <Skeleton className="h-[420px] w-full" aria-busy="true" />
          ) : detailQuery.isError ? (
            <Alert variant="danger" role="alert">
              <AlertTitle>No se pudo cargar la confirmación</AlertTitle>
              <AlertDescription>
                {isApiProblemError(detailQuery.error)
                  ? detailQuery.error.detail
                  : "Error al consultar el manifiesto del nodo."}
              </AlertDescription>
            </Alert>
          ) : !detail ? null : (
            <Card>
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
                      {(detail.parent_hashes ?? []).length === 0 ? (
                        <Badge variant="neutral">Génesis C0</Badge>
                      ) : (detail.parent_hashes ?? []).length >= 2 ? (
                        <Badge variant="info">
                          <GitMerge className="h-3 w-3" aria-hidden="true" />
                          Fusión
                        </Badge>
                      ) : null}
                    </div>
                    <CardTitle className="mt-1 text-lg">{detail.message}</CardTitle>
                    <CardDescription className="mt-1 flex items-center gap-1.5 font-mono text-xs break-all">
                      <span>{detail.commit_hash}</span>
                      <CopyButton
                        value={detail.commit_hash}
                        label="Copiar commit_hash completo"
                        className="h-6 w-6 shrink-0"
                      />
                    </CardDescription>
                  </div>
                </div>

                <div className="pt-2">
                  <Button
                    data-testid="verify-commit-button"
                    className="w-full"
                    onClick={() => void handleVerifyCommit()}
                    disabled={verifying}
                  >
                    <ShieldCheck className="h-4 w-4" aria-hidden="true" />
                    {verifying ? "Verificando…" : "Verificar firma e integridad"}
                  </Button>
                </div>
              </CardHeader>

              <CardContent className="space-y-4 pt-4">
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
                        (<code className="font-mono">{shortHash(verifyResult.signer_key_id, 12)}</code>)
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
                          {verifyResult.failure_code}: {verifyResult.failure_detail}
                        </p>
                      ) : null}
                    </AlertDescription>
                  </Alert>
                ) : null}

                <dl className="space-y-2 text-xs">
                  <div className="rounded-md border border-[#E4DDD0] bg-[#FAF8F4] p-2.5">
                    <dt className="font-semibold text-[#545863]">repo_tree_hash</dt>
                    <dd className="mt-0.5 flex items-center justify-between gap-2 font-mono text-[#1E2028]">
                      <span className="truncate">{detail.repo_tree_hash}</span>
                      <CopyButton
                        value={detail.repo_tree_hash}
                        label="Copiar repo_tree_hash"
                        className="h-6 w-6 shrink-0"
                      />
                    </dd>
                  </div>

                  {detail.rules_hash ? (
                    <div className="rounded-md border border-[#E4DDD0] bg-[#FAF8F4] p-2.5">
                      <dt className="font-semibold text-[#545863]">rules_hash</dt>
                      <dd className="mt-0.5 flex items-center justify-between gap-2 font-mono text-[#1E2028]">
                        <span className="truncate">{detail.rules_hash}</span>
                        <CopyButton
                          value={detail.rules_hash}
                          label="Copiar rules_hash"
                          className="h-6 w-6 shrink-0"
                        />
                      </dd>
                    </div>
                  ) : null}

                  <div className="rounded-md border border-[#E4DDD0] bg-[#FAF8F4] p-2.5">
                    <dt className="font-semibold text-[#545863]">
                      Autor (UUID opaco)
                    </dt>
                    <dd className="mt-0.5 flex items-center justify-between gap-2 font-mono text-[#1E2028]">
                      <span className="truncate">{detail.author_id}</span>
                      <CopyButton
                        value={detail.author_id}
                        label="Copiar author_id"
                        className="h-6 w-6 shrink-0"
                      />
                    </dd>
                  </div>

                  <div className="grid grid-cols-2 gap-2">
                    <div className="rounded-md border border-[#E4DDD0] bg-[#FAF8F4] p-2.5">
                      <dt className="font-semibold text-[#545863]">Firmante</dt>
                      <dd className="mt-0.5 text-[#1E2028]">
                        {signerTypeLabel(detail.signer_type)} ·{" "}
                        <span className="font-mono">
                          {shortHash(detail.signer_key_id, 8)}
                        </span>
                      </dd>
                    </div>
                    <div className="rounded-md border border-[#E4DDD0] bg-[#FAF8F4] p-2.5">
                      <dt className="font-semibold text-[#545863]">Servidor</dt>
                      <dd className="mt-0.5 text-[#1E2028]">
                        {formatDateTime(detail.server_received_at)}
                      </dd>
                    </div>
                  </div>

                  <div className="rounded-md border border-[#E4DDD0] bg-[#FAF8F4] p-2.5">
                    <dt className="font-semibold text-[#545863]">signature_hex</dt>
                    <dd className="mt-0.5 flex items-center justify-between gap-2 font-mono text-[#1E2028]">
                      <span className="truncate">{detail.signature_hex}</span>
                      <CopyButton
                        value={detail.signature_hex}
                        label="Copiar signature_hex"
                        className="h-6 w-6 shrink-0"
                      />
                    </dd>
                  </div>

                  {detail.gate_attestation_hash ? (
                    <div className="rounded-md border border-[#8CC0A4] bg-[#EAF4EE] p-2.5">
                      <dt className="font-semibold text-[#165435]">
                        gate_attestation_hash (Compuerta atestada)
                      </dt>
                      <dd className="mt-0.5 flex items-center justify-between gap-2 font-mono text-[#165435]">
                        <span className="truncate">{detail.gate_attestation_hash}</span>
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
                  <h3 className="mb-1.5 text-xs font-semibold tracking-wider text-[#545863] uppercase">
                    Confirmaciones padre
                  </h3>
                  {(detail.parent_hashes ?? []).length === 0 ? (
                    <p className="text-xs text-[#545863]">
                      Commit génesis (sin padres).
                    </p>
                  ) : (
                    <div className="flex flex-wrap gap-1.5">
                      {(detail.parent_hashes ?? []).map((ph) => (
                        <button
                          key={ph}
                          type="button"
                          onClick={() => handleSelectCommit(ph)}
                          className="cursor-pointer rounded-md border border-[#9FB1C8] bg-[#EDF2F7] px-2 py-1 font-mono text-xs text-[#1E3A5F] hover:bg-[#DCE6F2] focus-visible:outline-2 focus-visible:outline-[#1E3A5F]"
                        >
                          {shortHash(ph, 12)}
                        </button>
                      ))}
                    </div>
                  )}
                </div>

                {/* Documentos del manifiesto */}
                <div>
                  <h3 className="mb-1.5 text-xs font-semibold tracking-wider text-[#545863] uppercase">
                    Documentos ({(detail.documents ?? []).length})
                  </h3>
                  {(detail.documents ?? []).length === 0 ? (
                    <p className="text-xs text-[#545863]">
                      Sin documentos en este manifiesto.
                    </p>
                  ) : (
                    <div className="overflow-x-auto rounded-md border border-[#C8C0B2]">
                      <table className="w-full text-left text-xs">
                        <thead className="border-b border-[#C8C0B2] bg-[#F3EFE7] font-semibold text-[#545863]">
                          <tr>
                            <th className="px-2.5 py-1.5">Documento</th>
                            <th className="px-2.5 py-1.5">Hash</th>
                          </tr>
                        </thead>
                        <tbody className="divide-y divide-[#EFEAE0]">
                          {(detail.documents ?? []).map((doc) => (
                            <tr key={doc.doc_key}>
                              <td className="px-2.5 py-1.5">
                                <Link
                                  to="/orgs/$orgId/repos/$repoId/branches/$branch/docs/$docKey"
                                  params={{
                                    orgId,
                                    repoId,
                                    branch: targetDocBranch,
                                    docKey: doc.doc_key,
                                  }}
                                  search={{}}
                                  className="font-medium text-[#1E3A5F] underline-offset-2 hover:underline"
                                >
                                  {doc.title || doc.doc_key}
                                </Link>
                              </td>
                              <td className="px-2.5 py-1.5 font-mono text-[#545863]">
                                {shortHash(doc.doc_tree_hash, 10)}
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
    </main>
  );
}
