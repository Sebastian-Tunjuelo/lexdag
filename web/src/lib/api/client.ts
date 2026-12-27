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
      const req = new Request(prepared.request, prepared.init);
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

export async function parseMarkdown(markdown: string): Promise<ParseOutputBody> {
  const { data, error, response } = await apiClient.POST("/api/v1/parse", {
    body: { markdown },
  });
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
