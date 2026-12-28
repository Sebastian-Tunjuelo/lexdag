import type { Edge, Node } from "@xyflow/react";
import type { BranchSummary, CommitSummary } from "@/lib/api/client";

export const DAG_MAX_COMMITS_WINDOW = 100;
export const DAG_COLUMN_GAP = 290;
export const DAG_ROW_GAP = 152;
export const DAG_ORIGIN_X = 48;
export const DAG_ORIGIN_Y = 56;

export interface CommitDagNodeData extends Record<string, unknown> {
  commit: CommitSummary;
  branchPointers: { name: string; isProtected: boolean }[];
  isGenesis: boolean;
  isMerge: boolean;
  hasGateAttestation: boolean;
  lane: number;
  rank: number;
  selected: boolean;
}

export type CommitDagFlowNode = Node<CommitDagNodeData, "commitDag">;

export interface DagLayoutResult {
  nodes: CommitDagFlowNode[];
  edges: Edge[];
  truncated: boolean;
}

function compareCommitsStable(a: CommitSummary, b: CommitSummary): number {
  const timeA = a.server_received_at || "";
  const timeB = b.server_received_at || "";
  if (timeA !== timeB) {
    return timeA < timeB ? -1 : 1;
  }
  if (a.commit_hash === b.commit_hash) return 0;
  return a.commit_hash < b.commit_hash ? -1 : 1;
}

/**
 * Calcula de forma pura y determinística el layout horizontal del Merkle DAG:
 * - Eje X (rank): distancia topológica desde raíces visibles (C0 a la izquierda, HEAD a la derecha).
 * - Eje Y (lane): cadena de primeros padres de `main` (o primera rama protegida) en carril 0;
 *   ramas divergentes ordenadas alfabéticamente en carriles >= 1 sin colisiones `(rank, lane)`.
 * - Protegido contra padres fuera de ventana (`limit=100`) y ciclos defensivos.
 */
export function buildDagLayout(
  commits: CommitSummary[],
  branches: BranchSummary[],
  selectedCommitHash?: string | null,
): DagLayoutResult {
  const truncated = commits.length >= DAG_MAX_COMMITS_WINDOW;

  // Deduplicar commits por hash y ordenar de forma estable para determinismo absoluto.
  const commitMap = new Map<string, CommitSummary>();
  for (const c of commits) {
    if (!commitMap.has(c.commit_hash)) {
      commitMap.set(c.commit_hash, c);
    }
  }
  const uniqueCommits = Array.from(commitMap.values()).sort(compareCommitsStable);

  if (uniqueCommits.length === 0) {
    return { nodes: [], edges: [], truncated };
  }

  // Agrupar punteros de rama cuyo HEAD coincide con cada commit.
  const pointersByHash = new Map<string, { name: string; isProtected: boolean }[]>();
  const sortedBranches = [...branches].sort((a, b) => a.name.localeCompare(b.name));
  for (const br of sortedBranches) {
    const list = pointersByHash.get(br.head_commit_hash) ?? [];
    list.push({ name: br.name, isProtected: Boolean(br.is_protected) });
    pointersByHash.set(br.head_commit_hash, list);
  }

  // 1) Calcular rango topológico desde raíces con protección ante ciclos.
  const rankMemo = new Map<string, number>();
  const visiting = new Set<string>();

  const computeRank = (hash: string): number => {
    const cached = rankMemo.get(hash);
    if (cached !== undefined) return cached;
    if (visiting.has(hash)) return 0; // Corte defensivo ante ciclo.

    const commit = commitMap.get(hash);
    if (!commit) return 0;

    visiting.add(hash);
    let maxParentRank = -1;
    for (const parentHash of commit.parent_hashes ?? []) {
      if (!commitMap.has(parentHash)) continue; // Padre fuera de ventana.
      const pr = computeRank(parentHash);
      if (pr > maxParentRank) maxParentRank = pr;
    }
    visiting.delete(hash);

    const rank = maxParentRank + 1;
    rankMemo.set(hash, rank);
    return rank;
  };

  for (const c of uniqueCommits) {
    computeRank(c.commit_hash);
  }

  // 2) Asignar carriles: main (o primera rama protegida) en carril 0 por primeros padres.
  const laneByHash = new Map<string, number>();
  const occupied = new Set<string>();
  const cellKey = (rank: number, lane: number) => `${rank}:${lane}`;

  const reserveCell = (hash: string, preferredLane: number): number => {
    const rank = rankMemo.get(hash) ?? 0;
    let lane = preferredLane;
    while (occupied.has(cellKey(rank, lane))) {
      lane += 1;
    }
    occupied.add(cellKey(rank, lane));
    laneByHash.set(hash, lane);
    return lane;
  };

  const mainBranch =
    sortedBranches.find((b) => b.name === "main") ??
    sortedBranches.find((b) => b.is_protected) ??
    null;

  const walkFirstParents = (startHash: string, targetLane: number) => {
    const seenWalk = new Set<string>();
    let current: string | undefined = startHash;
    while (current && commitMap.has(current) && !seenWalk.has(current)) {
      seenWalk.add(current);
      if (laneByHash.has(current)) break;
      reserveCell(current, targetLane);
      const commit = commitMap.get(current);
      const firstParent = commit?.parent_hashes?.[0];
      current = firstParent && commitMap.has(firstParent) ? firstParent : undefined;
    }
  };

  if (mainBranch && commitMap.has(mainBranch.head_commit_hash)) {
    walkFirstParents(mainBranch.head_commit_hash, 0);
  }

  // Resto de ramas ordenadas alfabéticamente reciben carriles >= 1.
  let nextLane = 1;
  for (const br of sortedBranches) {
    if (mainBranch && br.name === mainBranch.name) continue;
    if (!commitMap.has(br.head_commit_hash)) continue;
    if (!laneByHash.has(br.head_commit_hash)) {
      walkFirstParents(br.head_commit_hash, nextLane);
      nextLane += 1;
    }
  }

  // Commits huérfanos / intermedios no alcanzados desde punteros de rama (orden estable).
  for (const c of uniqueCommits) {
    if (laneByHash.has(c.commit_hash)) continue;
    const preferred = mainBranch ? nextLane : 0;
    reserveCell(c.commit_hash, preferred);
    if (!mainBranch) {
      nextLane = Math.max(nextLane, 1);
    }
  }

  // 3) Construir nodos y aristas ordenados determinísticamente.
  const nodes: CommitDagFlowNode[] = uniqueCommits.map((commit) => {
    const rank = rankMemo.get(commit.commit_hash) ?? 0;
    const lane = laneByHash.get(commit.commit_hash) ?? 0;
    const parents = commit.parent_hashes ?? [];
    return {
      id: commit.commit_hash,
      type: "commitDag",
      position: {
        x: DAG_ORIGIN_X + rank * DAG_COLUMN_GAP,
        y: DAG_ORIGIN_Y + lane * DAG_ROW_GAP,
      },
      draggable: false,
      selectable: true,
      selected: Boolean(selectedCommitHash && commit.commit_hash === selectedCommitHash),
      data: {
        commit,
        branchPointers: pointersByHash.get(commit.commit_hash) ?? [],
        isGenesis: parents.length === 0,
        isMerge: parents.length >= 2,
        hasGateAttestation: Boolean(commit.gate_attestation_hash),
        lane,
        rank,
        selected: Boolean(selectedCommitHash && commit.commit_hash === selectedCommitHash),
      },
    };
  });

  const edges: Edge[] = [];
  for (const commit of uniqueCommits) {
    const parents = commit.parent_hashes ?? [];
    parents.forEach((parentHash, idx) => {
      if (!commitMap.has(parentHash)) return; // Omitir arista huérfana fuera de ventana.
      const isSecondParent = idx >= 1;
      edges.push({
        id: `${parentHash}->${commit.commit_hash}:${idx}`,
        source: parentHash,
        target: commit.commit_hash,
        type: "smoothstep",
        animated: false,
        style: isSecondParent
          ? {
              stroke: "#1E3A5F",
              strokeWidth: 2,
              strokeDasharray: "6 4",
            }
          : {
              stroke: "#8F8677",
              strokeWidth: 1.75,
            },
        data: {
          parentIndex: idx,
          isMergeEdge: isSecondParent,
        },
      });
    });
  }

  return { nodes, edges, truncated };
}
