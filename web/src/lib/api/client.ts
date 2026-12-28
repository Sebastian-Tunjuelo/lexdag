import createClient from "openapi-fetch";
import type { components, paths } from "./schema";
import { toApiProblemError } from "./errors";

export type MembershipSummary = components["schemas"]["MembershipSummary"];
export type LoginOutputBody = components["schemas"]["LoginOutputBody"];
export type MeOutputBody = components["schemas"]["MeOutputBody"];
export type RepoSummary = components["schemas"]["RepoSummary"];
export type PRSummary = components["schemas"]["PRSummary"];
export type PRDetail = components["schemas"]["PRDetail"];
export type PRDiffReport = components["schemas"]["PRDiffReport"];
export type DocDiffDetail = components["schemas"]["DocDiffDetail"];
export type ClauseChangeDetail = components["schemas"]["ClauseChangeDetail"];
export type TermChangeDetail = components["schemas"]["TermChangeDetail"];
export type MergeGatesReport = components["schemas"]["MergeGatesReport"];
export type CitationSummary = components["schemas"]["CitationSummary"];
export type ReviewSummary = components["schemas"]["ReviewSummary"];
export type CheckSummary = components["schemas"]["CheckSummary"];
export type CheckFinding = components["schemas"]["CheckFinding"];
export type RetryChecksResult = components["schemas"]["RetryChecksResult"];
export type SyncResult = components["schemas"]["SyncResult"];
export type MergePRResponse = components["schemas"]["MergePRResponse"];
export type DocumentSnapshot = components["schemas"]["DocumentSnapshot"];
export type ClauseSnapshot = components["schemas"]["ClauseSnapshot"];
export type TermSnapshot = components["schemas"]["TermSnapshot"];
export type DanglingRefResponse = components["schemas"]["DanglingRefResponse"];
export type ParseOutputBody = components["schemas"]["ParseOutputBody"];
export type FormatOutputBody = components["schemas"]["FormatOutputBody"];
export type EvidenceSummary = components["schemas"]["EvidenceSummary"];
export type TreeConflict = components["schemas"]["TreeConflict"];
export type BranchSummary = components["schemas"]["BranchSummary"];
export type TreeManifest = components["schemas"]["TreeManifest"];
export type TreeDocumentMeta = components["schemas"]["TreeDocumentMeta"];
export type RulesSnapshot = components["schemas"]["RulesSnapshot"];
export type RuleSnapshot = components["schemas"]["RuleSnapshot"];
export type DocumentBlameReport = components["schemas"]["DocumentBlameReport"];
export type ClauseBlameEntry = components["schemas"]["ClauseBlameEntry"];
export type CommitSummary = components["schemas"]["CommitSummary"];
export type CommitDetail = components["schemas"]["CommitDetail"];
export type CommitVerifyReport = components["schemas"]["CommitVerifyReport"];
export type SearchOutput = components["schemas"]["SearchOutput"];
export type SearchHit = components["schemas"]["SearchHit"];

export type PRStatusFilter = "open" | "merged" | "closed" | "all";
export type ReviewDecision = "approved" | "changes_requested";
export type SearchMode = "hybrid" | "fts" | "vector";
export type EvidenceKind = "clause_ref" | "attachment" | "external_url";

const MUTATION_METHODS = new Set(["POST", "PATCH", "PUT", "DELETE"]);

let unauthorizedHandler: (() => void) | null = null;

export function setUnauthorizedHandler(handler: (() => void) | null): void {
  unauthorizedHandler = handler;
}

export function notifyUnauthorized(): void {
  unauthorizedHandler?.();
}

function withAuthAndCsrfHeaders(
  input: RequestInfo | URL,
  init?: RequestInit,
): { request: RequestInfo | URL; init: RequestInit } {
  const isRequestObj = input instanceof Request;
  const method = (init?.method ?? (isRequestObj ? input.method : "GET")).toUpperCase();
  const headers = new Headers(isRequestObj ? input.headers : undefined);
  if (init?.headers) {
    new Headers(init.headers).forEach((value, key) => {
      headers.set(key, value);
    });
  }
  if (MUTATION_METHODS.has(method)) {
    headers.set("X-LexDAG-CSRF", "1");
  }
  // Nunca enviar Authorization desde el navegador: sesión exclusivamente por cookie HttpOnly.
  headers.delete("Authorization");

  return {
    request: input,
    init: {
      ...init,
      method,
      headers,
      credentials: "include",
    },
  };
}

export function createLexdagClient(customFetch?: typeof fetch) {
  const baseFetch: typeof fetch = customFetch ?? ((req, init) => globalThis.fetch(req, init));

  const wrappedFetch: typeof fetch = async (input, init) => {
    const prepared = withAuthAndCsrfHeaders(input, init);
    if (prepared.request instanceof Request) {
      const reqInit: RequestInit = { ...prepared.init };
      // Evita incompatibilidad entre AbortSignal de jsdom y undici Request en pruebas.
      if (reqInit.signal && typeof window !== "undefined") {
        const sig = reqInit.signal;
        delete reqInit.signal;
        const req = new Request(prepared.request, reqInit);
        return baseFetch(req, { signal: sig });
      }
      const req = new Request(prepared.request, reqInit);
      return baseFetch(req);
    }
    return baseFetch(prepared.request, prepared.init);
  };

  const baseUrl =
    typeof window !== "undefined" &&
    window.location?.origin &&
    window.location.origin !== "null"
      ? window.location.origin
      : "http://localhost:5173";

  return createClient<paths>({
    baseUrl,
    credentials: "include",
    fetch: wrappedFetch,
  });
}

const apiClient = createLexdagClient();

function handleError(
  status: number,
  error: unknown,
  options?: { suppressUnauthorized?: boolean },
): never {
  if (status === 401 && !options?.suppressUnauthorized) {
    notifyUnauthorized();
  }
  throw toApiProblemError(status, error);
}

export function evidenceDownloadUrl(
  orgId: string,
  repoId: string,
  evidenceId: string,
): string {
  return `/api/v1/orgs/${encodeURIComponent(orgId)}/repos/${encodeURIComponent(repoId)}/evidence/${encodeURIComponent(evidenceId)}/download`;
}

export async function fetchMe(options?: {
  suppressUnauthorized?: boolean;
}): Promise<MeOutputBody> {
  const { data, error, response } = await apiClient.GET("/api/v1/auth/me");
  if (error || !data) {
    handleError(response.status, error, options);
  }
  return data;
}

export async function login(
  email: string,
  password: string,
): Promise<LoginOutputBody> {
  const { data, error, response } = await apiClient.POST("/api/v1/auth/login", {
    body: { email, password },
  });
  if (error || !data) {
    handleError(response.status, error, { suppressUnauthorized: true });
  }
  return data;
}

export async function logout(): Promise<void> {
  const { error, response } = await apiClient.POST("/api/v1/auth/logout");
  if (error || !response.ok) {
    if (response.status === 401) {
      return;
    }
    handleError(response.status, error, { suppressUnauthorized: true });
  }
}

export async function listRepos(
  orgId: string,
  includeArchived = false,
): Promise<RepoSummary[]> {
  const { data, error, response } = await apiClient.GET(
    "/api/v1/orgs/{orgId}/repos",
    {
      params: {
        path: { orgId },
        query: includeArchived ? { include_archived: true } : undefined,
      },
    },
  );
  if (error || !data) {
    handleError(response.status, error);
  }
  return data.items ?? [];
}

export async function getRepo(
  orgId: string,
  repoId: string,
): Promise<RepoSummary> {
  const { data, error, response } = await apiClient.GET(
    "/api/v1/orgs/{orgId}/repos/{repoId}",
    {
      params: { path: { orgId, repoId } },
    },
  );
  if (error || !data) {
    handleError(response.status, error);
  }
  return data;
}

export async function listBranches(
  orgId: string,
  repoId: string,
): Promise<BranchSummary[]> {
  const { data, error, response } = await apiClient.GET(
    "/api/v1/orgs/{orgId}/repos/{repoId}/branches",
    {
      params: { path: { orgId, repoId } },
    },
  );
  if (error || !data) {
    handleError(response.status, error);
  }
  return data.items ?? [];
}

export async function getBranchTree(
  orgId: string,
  repoId: string,
  branch: string,
): Promise<TreeManifest> {
  const { data, error, response } = await apiClient.GET(
    "/api/v1/orgs/{orgId}/repos/{repoId}/branches/{branch}/tree",
    {
      params: { path: { orgId, repoId, branch } },
    },
  );
  if (error || !data) {
    handleError(response.status, error);
  }
  return data;
}

export async function getBranchRules(
  orgId: string,
  repoId: string,
  branch: string,
): Promise<RulesSnapshot> {
  const { data, error, response } = await apiClient.GET(
    "/api/v1/orgs/{orgId}/repos/{repoId}/branches/{branch}/rules",
    {
      params: { path: { orgId, repoId, branch } },
    },
  );
  if (error || !data) {
    handleError(response.status, error);
  }
  return data;
}

export async function getDocumentBlame(
  orgId: string,
  repoId: string,
  branch: string,
  docKey: string,
  options?: { clauseId?: string; limit?: number },
): Promise<DocumentBlameReport> {
  const { data, error, response } = await apiClient.GET(
    "/api/v1/orgs/{orgId}/repos/{repoId}/branches/{branch}/documents/{docKey}/blame",
    {
      params: {
        path: { orgId, repoId, branch, docKey },
        query: {
          clause_id: options?.clauseId || undefined,
          limit: options?.limit,
        },
      },
    },
  );
  if (error || !data) {
    handleError(response.status, error);
  }
  return data;
}

export async function listCommits(
  orgId: string,
  repoId: string,
  options?: { branch?: string; limit?: number },
): Promise<CommitSummary[]> {
  const { data, error, response } = await apiClient.GET(
    "/api/v1/orgs/{orgId}/repos/{repoId}/commits",
    {
      params: {
        path: { orgId, repoId },
        query: {
          branch: options?.branch || undefined,
          limit: options?.limit,
        },
      },
    },
  );
  if (error || !data) {
    handleError(response.status, error);
  }
  return data.items ?? [];
}

export async function getCommit(
  orgId: string,
  repoId: string,
  commitHash: string,
): Promise<CommitDetail> {
  const { data, error, response } = await apiClient.GET(
    "/api/v1/orgs/{orgId}/repos/{repoId}/commits/{commitHash}",
    {
      params: { path: { orgId, repoId, commitHash } },
    },
  );
  if (error || !data) {
    handleError(response.status, error);
  }
  return data;
}

export async function verifyCommit(
  orgId: string,
  repoId: string,
  commitHash: string,
): Promise<CommitVerifyReport> {
  const { data, error, response } = await apiClient.GET(
    "/api/v1/orgs/{orgId}/repos/{repoId}/commits/{commitHash}/verify",
    {
      params: { path: { orgId, repoId, commitHash } },
    },
  );
  if (error || !data) {
    handleError(response.status, error);
  }
  return data;
}

export async function searchClauses(
  orgId: string,
  repoId: string,
  input: { query: string; branch?: string; mode?: SearchMode; limit?: number },
): Promise<SearchOutput> {
  const { data, error, response } = await apiClient.POST(
    "/api/v1/orgs/{orgId}/repos/{repoId}/search",
    {
      params: { path: { orgId, repoId } },
      body: {
        query: input.query,
        branch: input.branch,
        mode: input.mode,
        limit: input.limit,
      },
    },
  );
  if (error || !data) {
    handleError(response.status, error);
  }
  return data;
}

export async function listPRs(
  orgId: string,
  repoId: string,
  status: PRStatusFilter = "open",
  limit = 50,
): Promise<PRSummary[]> {
  const { data, error, response } = await apiClient.GET(
    "/api/v1/orgs/{orgId}/repos/{repoId}/prs",
    {
      params: {
        path: { orgId, repoId },
        query: { status, limit },
      },
    },
  );
  if (error || !data) {
    handleError(response.status, error);
  }
  return data.items ?? [];
}

export async function getPR(
  orgId: string,
  repoId: string,
  prId: string,
): Promise<PRDetail> {
  const { data, error, response } = await apiClient.GET(
    "/api/v1/orgs/{orgId}/repos/{repoId}/prs/{prId}",
    {
      params: { path: { orgId, repoId, prId } },
    },
  );
  if (error || !data) {
    handleError(response.status, error);
  }
  return data;
}

export async function getPRDiff(
  orgId: string,
  repoId: string,
  prId: string,
): Promise<PRDiffReport> {
  const { data, error, response } = await apiClient.GET(
    "/api/v1/orgs/{orgId}/repos/{repoId}/prs/{prId}/diff",
    {
      params: { path: { orgId, repoId, prId } },
    },
  );
  if (error || !data) {
    handleError(response.status, error);
  }
  return data;
}

export async function getBranchDocument(
  orgId: string,
  repoId: string,
  branch: string,
  docKey: string,
): Promise<DocumentSnapshot> {
  const { data, error, response } = await apiClient.GET(
    "/api/v1/orgs/{orgId}/repos/{repoId}/branches/{branch}/documents/{docKey}",
    {
      params: { path: { orgId, repoId, branch, docKey } },
    },
  );
  if (error || !data) {
    handleError(response.status, error);
  }
  return data;
}

function resolveApiOrigin(): string {
  return typeof window !== "undefined" &&
    window.location?.origin &&
    window.location.origin !== "null"
    ? window.location.origin
    : "http://localhost:5173";
}

export async function parseMarkdown(
  markdown: string,
  options?: { signal?: AbortSignal },
): Promise<ParseOutputBody> {
  // Usa fetch directo con URL absoluta (en vez de Request intermedio de openapi-fetch)
  // para preservar cancelación nativa con AbortController y evitar incompatibilidades de Realm en jsdom.
  const headers = new Headers();
  headers.set("Content-Type", "application/json");
  headers.set("X-LexDAG-CSRF", "1");
  headers.delete("Authorization");

  const response = await globalThis.fetch(`${resolveApiOrigin()}/api/v1/parse`, {
    method: "POST",
    credentials: "include",
    headers,
    body: JSON.stringify({ markdown }),
    signal: options?.signal,
  });

  if (!response.ok) {
    let payload: unknown = null;
    try {
      payload = await response.json();
    } catch {
      payload = null;
    }
    handleError(response.status, payload);
  }

  return (await response.json()) as ParseOutputBody;
}

export async function formatMarkdown(
  markdown: string,
): Promise<FormatOutputBody> {
  const { data, error, response } = await apiClient.POST("/api/v1/format", {
    body: { markdown },
  });
  if (error || !data) {
    handleError(response.status, error);
  }
  return data;
}

export async function createRepo(
  orgId: string,
  input: { slug: string; name: string; description?: string },
): Promise<RepoSummary> {
  const { data, error, response } = await apiClient.POST(
    "/api/v1/orgs/{orgId}/repos",
    {
      params: { path: { orgId } },
      body: {
        slug: input.slug.trim(),
        name: input.name.trim(),
        description: input.description?.trim()
          ? input.description.trim()
          : undefined,
      },
    },
  );
  if (error || !data) {
    handleError(response.status, error);
  }
  return data;
}

export async function createBranch(
  orgId: string,
  repoId: string,
  input: { name: string; from_branch?: string; from_commit_hash?: string },
): Promise<BranchSummary> {
  const { data, error, response } = await apiClient.POST(
    "/api/v1/orgs/{orgId}/repos/{repoId}/branches",
    {
      params: { path: { orgId, repoId } },
      body: {
        name: input.name.trim(),
        from_branch: input.from_branch,
        from_commit_hash: input.from_commit_hash,
      },
    },
  );
  if (error || !data) {
    handleError(response.status, error);
  }
  return data;
}

export async function createCommit(
  orgId: string,
  repoId: string,
  branch: string,
  input: {
    expected_parent_hash: string;
    message: string;
    documents?: { markdown: string }[];
    deleted_doc_keys?: string[];
    rules_yaml?: string;
    delete_rules?: boolean;
  },
): Promise<CommitDetail> {
  const { data, error, response } = await apiClient.POST(
    "/api/v1/orgs/{orgId}/repos/{repoId}/branches/{branch}/commits",
    {
      params: { path: { orgId, repoId, branch } },
      body: {
        expected_parent_hash: input.expected_parent_hash,
        message: input.message.trim(),
        documents: input.documents,
        deleted_doc_keys: input.deleted_doc_keys,
        rules_yaml: input.rules_yaml,
        delete_rules: input.delete_rules,
      },
    },
  );
  if (error || !data) {
    handleError(response.status, error);
  }
  return data;
}

export async function createPR(
  orgId: string,
  repoId: string,
  input: { source_branch: string; title: string; description?: string },
): Promise<PRDetail> {
  const { data, error, response } = await apiClient.POST(
    "/api/v1/orgs/{orgId}/repos/{repoId}/prs",
    {
      params: { path: { orgId, repoId } },
      body: {
        source_branch: input.source_branch,
        title: input.title.trim(),
        description: input.description?.trim()
          ? input.description.trim()
          : undefined,
      },
    },
  );
  if (error || !data) {
    handleError(response.status, error);
  }
  return data;
}

export async function updatePR(
  orgId: string,
  repoId: string,
  prId: string,
  input: { title?: string; description?: string; status?: "closed" },
): Promise<PRSummary> {
  const { data, error, response } = await apiClient.PATCH(
    "/api/v1/orgs/{orgId}/repos/{repoId}/prs/{prId}",
    {
      params: { path: { orgId, repoId, prId } },
      body: input,
    },
  );
  if (error || !data) {
    handleError(response.status, error);
  }
  return data;
}

export async function listEvidence(
  orgId: string,
  repoId: string,
  kind?: EvidenceKind,
  limit = 100,
): Promise<EvidenceSummary[]> {
  const { data, error, response } = await apiClient.GET(
    "/api/v1/orgs/{orgId}/repos/{repoId}/evidence",
    {
      params: {
        path: { orgId, repoId },
        query: {
          kind: kind || undefined,
          limit,
        },
      },
    },
  );
  if (error || !data) {
    handleError(response.status, error);
  }
  return data.items ?? [];
}

export async function createClauseRefEvidence(
  orgId: string,
  repoId: string,
  input: {
    title: string;
    description?: string;
    ref_commit_hash: string;
    ref_doc_key: string;
    ref_clause_id: string;
  },
): Promise<EvidenceSummary> {
  const { data, error, response } = await apiClient.POST(
    "/api/v1/orgs/{orgId}/repos/{repoId}/evidence/clause-refs",
    {
      params: { path: { orgId, repoId } },
      body: {
        title: input.title.trim(),
        description: input.description?.trim()
          ? input.description.trim()
          : undefined,
        ref_commit_hash: input.ref_commit_hash.trim(),
        ref_doc_key: input.ref_doc_key.trim(),
        ref_clause_id: input.ref_clause_id.trim(),
      },
    },
  );
  if (error || !data) {
    handleError(response.status, error);
  }
  return data;
}

/**
 * Carga multipart/form-data para evidencias attachment / external_url.
 * Nunca fija Content-Type manualmente para que el navegador construya el boundary.
 */
export async function uploadEvidenceFile(
  orgId: string,
  repoId: string,
  input: {
    kind: "attachment" | "external_url";
    file: File;
    title: string;
    description?: string;
    source_url?: string;
  },
  customFetch?: typeof fetch,
): Promise<EvidenceSummary> {
  const form = new FormData();
  form.append("kind", input.kind);
  form.append("title", input.title.trim());
  if (input.description?.trim()) {
    form.append("description", input.description.trim());
  }
  if (input.kind === "external_url" && input.source_url?.trim()) {
    form.append("source_url", input.source_url.trim());
  }
  form.append("file", input.file);

  const url = `/api/v1/orgs/${encodeURIComponent(orgId)}/repos/${encodeURIComponent(repoId)}/evidence/files`;
  const headers = new Headers();
  headers.set("X-LexDAG-CSRF", "1");
  headers.delete("Authorization");

  const doFetch = customFetch ?? globalThis.fetch;
  const response = await doFetch(url, {
    method: "POST",
    credentials: "include",
    headers,
    body: form,
  });

  if (!response.ok) {
    let payload: unknown = null;
    try {
      payload = await response.json();
    } catch {
      payload = null;
    }
    handleError(response.status, payload);
  }

  return (await response.json()) as EvidenceSummary;
}

export async function addPRCitation(
  orgId: string,
  repoId: string,
  prId: string,
  input: { target_key: string; evidence_id: string; note?: string },
): Promise<CitationSummary> {
  const { data, error, response } = await apiClient.POST(
    "/api/v1/orgs/{orgId}/repos/{repoId}/prs/{prId}/citations",
    {
      params: { path: { orgId, repoId, prId } },
      body: {
        target_key: input.target_key,
        evidence_id: input.evidence_id,
        note: input.note?.trim() ? input.note.trim() : undefined,
      },
    },
  );
  if (error || !data) {
    handleError(response.status, error);
  }
  return data;
}

export async function deletePRCitation(
  orgId: string,
  repoId: string,
  prId: string,
  citationId: string,
): Promise<void> {
  const { error, response } = await apiClient.DELETE(
    "/api/v1/orgs/{orgId}/repos/{repoId}/prs/{prId}/citations/{citationId}",
    {
      params: { path: { orgId, repoId, prId, citationId } },
    },
  );
  if (error || !response.ok) {
    handleError(response.status, error);
  }
}

export async function resolvePRSyncConflicts(
  orgId: string,
  repoId: string,
  prId: string,
  input: {
    expected_source_head: string;
    expected_target_head: string;
    message: string;
    documents?: { markdown: string }[];
    deleted_doc_keys?: string[];
    rules_yaml?: string;
    delete_rules?: boolean;
  },
): Promise<SyncResult> {
  const { data, error, response } = await apiClient.POST(
    "/api/v1/orgs/{orgId}/repos/{repoId}/prs/{prId}/sync/resolve",
    {
      params: { path: { orgId, repoId, prId } },
      body: {
        expected_source_head: input.expected_source_head,
        expected_target_head: input.expected_target_head,
        message: input.message.trim(),
        documents: input.documents,
        deleted_doc_keys: input.deleted_doc_keys,
        rules_yaml: input.rules_yaml,
        delete_rules: input.delete_rules,
      },
    },
  );
  if (error || !data) {
    handleError(response.status, error);
  }
  return data;
}

export async function retryPRChecks(
  orgId: string,
  repoId: string,
  prId: string,
): Promise<RetryChecksResult> {
  const { data, error, response } = await apiClient.POST(
    "/api/v1/orgs/{orgId}/repos/{repoId}/prs/{prId}/checks/retry",
    {
      params: { path: { orgId, repoId, prId } },
    },
  );
  if (error || !data) {
    handleError(response.status, error);
  }
  return data;
}

export async function syncPR(
  orgId: string,
  repoId: string,
  prId: string,
): Promise<SyncResult> {
  const { data, error, response } = await apiClient.POST(
    "/api/v1/orgs/{orgId}/repos/{repoId}/prs/{prId}/sync",
    {
      params: { path: { orgId, repoId, prId } },
    },
  );
  if (error || !data) {
    handleError(response.status, error);
  }
  return data;
}

export async function createPRReview(
  orgId: string,
  repoId: string,
  prId: string,
  input: { commit_hash: string; decision: ReviewDecision; comment?: string },
): Promise<ReviewSummary> {
  const { data, error, response } = await apiClient.POST(
    "/api/v1/orgs/{orgId}/repos/{repoId}/prs/{prId}/reviews",
    {
      params: { path: { orgId, repoId, prId } },
      body: {
        commit_hash: input.commit_hash,
        decision: input.decision,
        comment: input.comment?.trim() ? input.comment.trim() : undefined,
      },
    },
  );
  if (error || !data) {
    handleError(response.status, error);
  }
  return data;
}

export async function mergePR(
  orgId: string,
  repoId: string,
  prId: string,
  message?: string,
): Promise<MergePRResponse> {
  const { data, error, response } = await apiClient.POST(
    "/api/v1/orgs/{orgId}/repos/{repoId}/prs/{prId}/merge",
    {
      params: { path: { orgId, repoId, prId } },
      body: {
        message: message?.trim() ? message.trim() : undefined,
      },
    },
  );
  if (error || !data) {
    handleError(response.status, error);
  }
  return data;
}
