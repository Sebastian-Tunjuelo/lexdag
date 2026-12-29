import { readFileSync, existsSync } from "node:fs";
import path from "node:path";
import { screen, waitFor } from "@testing-library/react";
import { createMemoryHistory } from "@tanstack/react-router";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { App } from "@/App";
import type { BranchSummary, CommitDetail, CommitSummary } from "@/lib/api/client";
import { buildDagLayout, DAG_MAX_COMMITS_WINDOW } from "@/lib/dag-layout";
import { proxyApiRequest } from "../../functions/_lib/proxy";
import {
  ATTEST_HASH,
  HEAD_HASH,
  MERGE_HASH,
  ORG_A_ID,
  PREV_HASH,
  REPO_1_ID,
  TARGET_HASH,
  jsonResponse,
  renderWithQuery,
} from "./test-utils";

const AUTHOR_UUID = "88888888-8888-4888-8888-888888888888";
const C0_HASH = "0000000000000000000000000000000000000000000000000000000000000001";
const C1_HASH = "1111111111111111111111111111111111111111111111111111111111111102";
const C2_HASH = "2222222222222222222222222222222222222222222222222222222222222203";
const C3_HASH = "3333333333333333333333333333333333333333333333333333333333333304";
const C_MERGE_HASH = MERGE_HASH;

function makeCommit(
  hash: string,
  message: string,
  parents: string[],
  time: string,
  overrides: Partial<CommitSummary> = {},
): CommitSummary {
  return {
    version: "v1",
    commit_hash: hash,
    repo_tree_hash: TARGET_HASH,
    message,
    parent_hashes: parents,
    author_id: AUTHOR_UUID,
    signer_type: "server",
    signer_key_id: "aabbccdd11223344",
    signature_hex: "deadbeef".repeat(16),
    authored_at_rfc3339: time,
    server_received_at: time,
    ...overrides,
  };
}

function makeBranch(
  name: string,
  headCommitHash: string,
  isProtected: boolean,
  updatedAt: string,
): BranchSummary {
  return {
    organization_id: ORG_A_ID,
    repo_id: REPO_1_ID,
    name,
    head_commit_hash: headCommitHash,
    is_protected: isProtected,
    created_by: AUTHOR_UUID,
    created_at: updatedAt,
    updated_at: updatedAt,
  };
}

function makeCommitDetail(summary: CommitSummary): CommitDetail {
  return {
    ...summary,
    version: "v1",
    signature_hex: "deadbeef".repeat(16),
    documents: [
      {
        doc_key: "sla-cloud",
        title: "SLA Cloud",
        doc_type: "sla",
        doc_tree_hash: PREV_HASH,
        preamble_hash: "",
      },
    ],
  };
}

function baseMe() {
  return {
    user_id: "u-1",
    display_name: "Ana Aprobadora",
    auth_method: "session",
    memberships: [
      {
        organization_id: ORG_A_ID,
        org_slug: "acme",
        org_name: "Acme Demo",
        role: "approver",
      },
    ],
  };
}

describe("SPEC-20: Grafo Merkle DAG, Cloudflare Pages Functions y manifiestos", () => {
  beforeEach(() => {
    vi.restoreAllMocks();
    window.localStorage.clear();
    window.sessionStorage.clear();
  });

  it("RF-1: buildDagLayout deterministico asigna carriles, orden topologico, aristas de primer y segundo padre, tolerancia a padres fuera de ventana y ciclos", () => {
    const commits: CommitSummary[] = [
      makeCommit(C0_HASH, "Commit génesis", [], "2026-12-20T10:00:00Z"),
      makeCommit(C1_HASH, "Base SLA en main", [C0_HASH], "2026-12-20T11:00:00Z"),
      makeCommit(C2_HASH, "Propuesta SLA 2026", [C1_HASH], "2026-12-20T12:00:00Z", {
        signer_type: "author",
      }),
      makeCommit(C3_HASH, "Ajuste legal en rama main", [C1_HASH], "2026-12-20T13:00:00Z"),
      makeCommit(
        C_MERGE_HASH,
        "Fusionar PR #1: SLA 2026",
        [C3_HASH, C2_HASH],
        "2026-12-20T14:00:00Z",
        { gate_attestation_hash: ATTEST_HASH },
      ),
    ];

    const branches: BranchSummary[] = [
      makeBranch("main", C_MERGE_HASH, true, "2026-12-20T14:00:00Z"),
      makeBranch("propuesta-sla-2026", C2_HASH, false, "2026-12-20T12:00:00Z"),
    ];

    const layoutA = buildDagLayout(commits, branches, C_MERGE_HASH);
    const layoutB = buildDagLayout([...commits].reverse(), [...branches].reverse(), C_MERGE_HASH);

    // Determinismo exacto ante distinto orden de entrada.
    expect(layoutA.nodes.map((n) => ({ id: n.id, pos: n.position }))).toEqual(
      layoutB.nodes.map((n) => ({ id: n.id, pos: n.position })),
    );
    expect(layoutA.truncated).toBe(false);

    const byId = new Map(layoutA.nodes.map((n) => [n.id, n]));
    const nC0 = byId.get(C0_HASH)!;
    const nC1 = byId.get(C1_HASH)!;
    const nC2 = byId.get(C2_HASH)!;
    const nC3 = byId.get(C3_HASH)!;
    const nMerge = byId.get(C_MERGE_HASH)!;

    // Orden topológico horizontal (C0 izquierda -> merge derecha).
    expect(nC0.position.x).toBeLessThan(nC1.position.x);
    expect(nC1.position.x).toBeLessThan(nC2.position.x);
    expect(nC3.position.x).toBeLessThan(nMerge.position.x);

    // Cadena de primeros padres de main en carril 0; rama divergente en carril >= 1.
    expect(nC0.data.lane).toBe(0);
    expect(nC1.data.lane).toBe(0);
    expect(nC3.data.lane).toBe(0);
    expect(nMerge.data.lane).toBe(0);
    expect(nC2.data.lane).toBeGreaterThanOrEqual(1);

    // Metadatos e insignias.
    expect(nC0.data.isGenesis).toBe(true);
    expect(nMerge.data.isMerge).toBe(true);
    expect(nMerge.data.hasGateAttestation).toBe(true);
    expect(nMerge.data.branchPointers).toEqual([{ name: "main", isProtected: true }]);
    expect(nC2.data.branchPointers).toEqual([
      { name: "propuesta-sla-2026", isProtected: false },
    ]);

    // Aristas: primer padre continuo vs segundo padre discontinuo.
    const mergeSecondEdge = layoutA.edges.find(
      (e) => e.source === C2_HASH && e.target === C_MERGE_HASH,
    );
    const mergeFirstEdge = layoutA.edges.find(
      (e) => e.source === C3_HASH && e.target === C_MERGE_HASH,
    );
    expect(mergeSecondEdge?.style?.strokeDasharray).toBe("6 4");
    expect(mergeFirstEdge?.style?.strokeDasharray).toBeUndefined();

    // Tolerancia a padre fuera de ventana y bandera truncated (>= 100).
    const orphanCommits = Array.from({ length: DAG_MAX_COMMITS_WINDOW }, (_, i) =>
      makeCommit(
        i.toString(16).padStart(64, "0"),
        `Commit ${i}`,
        [i === 0 ? "f".repeat(64) : (i - 1).toString(16).padStart(64, "0")],
        `2026-12-20T10:${String(i % 60).padStart(2, "0")}:00Z`,
      ),
    );
    const truncatedLayout = buildDagLayout(orphanCommits, []);
    expect(truncatedLayout.truncated).toBe(true);
    expect(
      truncatedLayout.edges.some((e) => e.source === "f".repeat(64)),
    ).toBe(false);

    // Tolerancia defensiva ante ciclo sintético.
    const cyclicA = "a".repeat(63) + "1";
    const cyclicB = "b".repeat(63) + "2";
    const cyclicLayout = buildDagLayout(
      [
        makeCommit(cyclicA, "A", [cyclicB], "2026-12-20T10:00:00Z"),
        makeCommit(cyclicB, "B", [cyclicA], "2026-12-20T10:01:00Z"),
      ],
      [],
    );
    expect(cyclicLayout.nodes).toHaveLength(2);
  });

  it("RF-2: DagGraphPage navega desde TopBar y CommitHistoryPage, filtra por rama, sincroniza commit seleccionado por teclado y ejecuta verifyCommit exclusivamente bajo demanda sin polling", async () => {
    const c0 = makeCommit(C0_HASH, "Commit génesis", [], "2026-12-20T10:00:00Z");
    const c1 = makeCommit(C1_HASH, "Base SLA", [C0_HASH], "2026-12-20T11:00:00Z");
    const c2 = makeCommit(C2_HASH, "Propuesta SLA 2026", [C1_HASH], "2026-12-20T12:00:00Z", {
      gate_attestation_hash: ATTEST_HASH,
    });
    const branches: BranchSummary[] = [
      makeBranch("main", C1_HASH, true, "2026-12-20T11:00:00Z"),
      makeBranch("propuesta-sla-2026", C2_HASH, false, "2026-12-20T12:00:00Z"),
    ];
    const allCommits = [c2, c1, c0];
    const details = new Map<string, CommitDetail>([
      [C0_HASH, makeCommitDetail(c0)],
      [C1_HASH, makeCommitDetail(c1)],
      [C2_HASH, makeCommitDetail(c2)],
    ]);

    let verifyCalls = 0;
    const commitQueries: string[] = [];

    const fetchMock = vi.fn<typeof fetch>(async (input, init) => {
      const req = input instanceof Request ? input : new Request(input, init);
      const url = new URL(req.url, "http://localhost:5173");

      if (url.pathname === "/api/v1/auth/me") return jsonResponse(baseMe());
      if (url.pathname === `/api/v1/orgs/${ORG_A_ID}/repos`) {
        return jsonResponse({
          items: [
            {
              id: REPO_1_ID,
              organization_id: ORG_A_ID,
              slug: "contratos-acme",
              name: "Contratos Acme",
              default_branch: "main",
              head_commit_hash: HEAD_HASH,
              created_by: AUTHOR_UUID,
              created_at: "2026-12-20T10:00:00Z",
              updated_at: "2026-12-20T10:00:00Z",
            },
          ],
        });
      }
      if (url.pathname === `/api/v1/orgs/${ORG_A_ID}/repos/${REPO_1_ID}/branches`) {
        return jsonResponse({ items: branches });
      }
      if (url.pathname === `/api/v1/orgs/${ORG_A_ID}/repos/${REPO_1_ID}/branches/main/tree`) {
        return jsonResponse({
          branch: "main",
          is_protected: true,
          head_commit_hash: C1_HASH,
          documents: [],
          has_rules: false,
        });
      }
      if (url.pathname === `/api/v1/orgs/${ORG_A_ID}/repos/${REPO_1_ID}/commits`) {
        const br = url.searchParams.get("branch");
        commitQueries.push(br ?? "all");
        return jsonResponse({
          items: br === "main" ? [c1, c0] : allCommits,
        });
      }
      const verifyMatch = url.pathname.match(
        new RegExp(`^/api/v1/orgs/${ORG_A_ID}/repos/${REPO_1_ID}/commits/([^/]+)/verify$`),
      );
      if (verifyMatch?.[1]) {
        verifyCalls += 1;
        const hash = verifyMatch[1];
        return jsonResponse({
          commit_hash: hash,
          valid: true,
          documents_verified: 1,
          signer_type: "server",
          signer_key_id: "aabbccdd11223344",
          server_received_at: "2026-12-20T12:00:00Z",
          key_revoked: false,
        });
      }
      const detailMatch = url.pathname.match(
        new RegExp(`^/api/v1/orgs/${ORG_A_ID}/repos/${REPO_1_ID}/commits/([^/]+)$`),
      );
      if (detailMatch?.[1]) {
        const found = details.get(detailMatch[1]);
        if (found) return jsonResponse(found);
      }
      return jsonResponse({ status: 404, code: "RESOURCE_NOT_FOUND", detail: url.pathname }, 404);
    });
    vi.stubGlobal("fetch", fetchMock);

    const history = createMemoryHistory({
      initialEntries: [`/orgs/${ORG_A_ID}/repos/${REPO_1_ID}/branches/main/history`],
    });
    renderWithQuery(<App history={history} />);

    // Acceso desde CommitHistoryPage -> Grafo DAG.
    const openGraphLink = await screen.findByTestId("open-dag-graph-link");
    expect(openGraphLink).toHaveTextContent("Ver en Grafo DAG");

    // Acceso desde TopBar -> Grafo DAG.
    const user = userEvent.setup();
    await user.click(screen.getByTestId("nav-graph"));

    expect(await screen.findByTestId("dag-graph-page")).toBeInTheDocument();
    expect(await screen.findByTestId("dag-graph-canvas")).toBeInTheDocument();
    expect(await screen.findByTestId("dag-commit-detail")).toBeInTheDocument();

    // 0 llamadas automáticas a /verify al montar.
    expect(verifyCalls).toBe(0);

    // Filtrado por rama actualiza la consulta hacia /commits?branch=main.
    await user.selectOptions(screen.getByTestId("dag-branch-filter"), "main");
    await waitFor(() => {
      expect(commitQueries).toContain("main");
    });

    // Selección por índice accesible (teclado) actualiza el nodo activo.
    await user.selectOptions(screen.getByTestId("dag-commit-selector"), C0_HASH);
    await waitFor(() => {
      expect(history.location.href).toContain(C0_HASH);
    });
    expect(verifyCalls).toBe(0);

    // Verificación Ed25519 exclusivamente bajo clic explícito.
    await user.click(await screen.findByTestId("verify-commit-button"));
    const verifyBox = await screen.findByTestId("verify-result");
    expect(verifyBox).toHaveTextContent("Válida");
    expect(verifyCalls).toBe(1);
  });

  it("RF-3: proxyApiRequest falla cerrado 503 sin entorno valido, bloquea /mcp y traversal con 404, reemplaza X-LexDAG-Proxy-Secret, reenvia CF-Connecting-IP/Origin/CSRF/multipart y preserva multiples Set-Cookie first-party y descargas attachment", async () => {
    // 1) Fail-closed 503 sin env válido.
    const mockFetchNever = vi.fn<typeof fetch>();
    const resMissing = await proxyApiRequest(
      new Request("https://lexdag.pages.dev/api/v1/auth/me"),
      {},
      mockFetchNever,
    );
    expect(resMissing.status).toBe(503);
    expect(resMissing.headers.get("Cache-Control")).toBe("no-store");
    expect(mockFetchNever).not.toHaveBeenCalled();

    const resBadOrigin = await proxyApiRequest(
      new Request("https://lexdag.pages.dev/api/v1/auth/me"),
      { LEXDAG_API_ORIGIN: "http://insecure.example.com", LEXDAG_PROXY_SHARED_SECRET: "sec" },
      mockFetchNever,
    );
    expect(resBadOrigin.status).toBe(503);

    const env = {
      LEXDAG_API_ORIGIN: "https://lexdag-api.onrender.com",
      LEXDAG_PROXY_SHARED_SECRET: "server-shared-secret-value",
    };

    // 2) Allowlist estricta: bloquea /mcp, /openapi.json, /docs y traversal.
    for (const blocked of [
      "https://lexdag.pages.dev/mcp",
      "https://lexdag.pages.dev/openapi.json",
      "https://lexdag.pages.dev/docs",
      "https://lexdag.pages.dev/api/v1/%2e%2e/mcp",
    ]) {
      const blockedRes = await proxyApiRequest(new Request(blocked), env, mockFetchNever);
      expect(blockedRes.status).toBe(404);
    }
    expect(mockFetchNever).not.toHaveBeenCalled();

    // 3) Anti-spoofing + headers + multipart + múltiples Set-Cookie sin Domain + attachment.
    let capturedUrl = "";
    let capturedInit: RequestInit | undefined;
    const mockFetchOk = vi.fn<typeof fetch>(async (url, init) => {
      capturedUrl = typeof url === "string" ? url : url.toString();
      capturedInit = init;

      const headers = new Headers({
        "Content-Type": "application/octet-stream",
        "Content-Disposition": 'attachment; filename="evidencia.txt"',
      });
      headers.append("Set-Cookie", "lexdag_session=abc; Path=/; HttpOnly; Secure; SameSite=Lax; Domain=onrender.com");
      headers.append("Set-Cookie", "lexdag_pref=1; Path=/; Secure; Domain=.onrender.com");

      return new Response("contenido-evidencia", { status: 200, headers });
    });

    const boundary = "----LexDAGMultipartBoundary";
    const multipartBody = [
      `--${boundary}`,
      'Content-Disposition: form-data; name="title"',
      "",
      "Evidencia E2E",
      `--${boundary}--`,
      "",
    ].join("\r\n");
    const req = new Request("https://lexdag.pages.dev/api/v1/orgs/1/repos/2/evidence?kind=attachment", {
      method: "POST",
      headers: {
        Origin: "https://lexdag.pages.dev",
        "X-LexDAG-CSRF": "1",
        "CF-Connecting-IP": "203.0.113.42",
        "X-Forwarded-For": "198.51.100.9",
        "X-LexDAG-Proxy-Secret": "spoofed-secret",
        Cookie: "lexdag_session=existing",
        "Content-Type": `multipart/form-data; boundary=${boundary}`,
      },
      body: multipartBody,
    });

    const res = await proxyApiRequest(req, env, mockFetchOk);
    expect(res.status).toBe(200);
    expect(capturedUrl).toBe(
      "https://lexdag-api.onrender.com/api/v1/orgs/1/repos/2/evidence?kind=attachment",
    );
    expect(capturedInit?.redirect).toBe("manual");

    const forwarded = new Headers(capturedInit?.headers);
    expect(forwarded.get("X-LexDAG-Proxy-Secret")).toBe("server-shared-secret-value");
    expect(forwarded.get("CF-Connecting-IP")).toBe("203.0.113.42");
    expect(forwarded.get("X-Forwarded-For")).toBeNull();
    expect(forwarded.get("Origin")).toBe("https://lexdag.pages.dev");
    expect(forwarded.get("X-LexDAG-CSRF")).toBe("1");
    expect(forwarded.get("Cookie")).toBe("lexdag_session=existing");
    expect(forwarded.get("Content-Type")).toContain("multipart/form-data");

    expect(res.headers.get("Content-Disposition")).toBe('attachment; filename="evidencia.txt"');
    const cookies = res.headers.getSetCookie?.() ?? [];
    expect(cookies.length).toBe(2);
    for (const c of cookies) {
      expect(c.toLowerCase()).not.toContain("domain=");
    }

    // 4) Error de red del upstream -> 502 RFC 9457 sin detalles internos.
    const mockFetchFail = vi.fn<typeof fetch>(async () => {
      throw new Error("ECONNREFUSED secret internal host");
    });
    const res502 = await proxyApiRequest(
      new Request("https://lexdag.pages.dev/healthz"),
      env,
      mockFetchFail,
    );
    expect(res502.status).toBe(502);
    expect(res502.headers.get("X-Content-Type-Options")).toBe("nosniff");
    const body502 = await res502.text();
    expect(body502).toContain("SERVICE_UNAVAILABLE");
    expect(body502).not.toContain("ECONNREFUSED");

    // 4b) Timeout del upstream -> 504 GATEWAY_TIMEOUT RFC 9457 con nosniff.
    const mockFetchTimeout = vi.fn<typeof fetch>(async (_url, init) => {
      return new Promise<Response>((_resolve, reject) => {
        const signal = init?.signal;
        if (signal?.aborted) {
          reject(signal.reason ?? new Error("aborted"));
          return;
        }
        signal?.addEventListener(
          "abort",
          () => reject(signal.reason ?? new Error("aborted")),
          { once: true },
        );
      });
    });
    const res504 = await proxyApiRequest(
      new Request("https://lexdag.pages.dev/healthz"),
      env,
      mockFetchTimeout,
      20,
    );
    expect(res504.status).toBe(504);
    expect(res504.headers.get("Content-Type")).toBe("application/problem+json");
    expect(res504.headers.get("X-Content-Type-Options")).toBe("nosniff");
    const body504 = await res504.text();
    expect(body504).toContain("GATEWAY_TIMEOUT");

    // 4c) Verifica nosniff en respuestas 503 y 404 emitidas por el proxy.
    expect(resMissing.headers.get("X-Content-Type-Options")).toBe("nosniff");
    const resBlocked404 = await proxyApiRequest(
      new Request("https://lexdag.pages.dev/mcp"),
      env,
      mockFetchNever,
    );
    expect(resBlocked404.status).toBe(404);
    expect(resBlocked404.headers.get("X-Content-Type-Options")).toBe("nosniff");

    // 5) Respuesta 204 sin cuerpo y limpieza de cabeceras hop-by-hop declaradas en Connection.
    const mockFetch204 = vi.fn<typeof fetch>(async () => {
      return new Response(null, {
        status: 204,
        headers: {
          Connection: "X-Custom-Hop",
          "X-Custom-Hop": "remove-me",
          "X-Keep": "ok",
        },
      });
    });
    const res204 = await proxyApiRequest(
      new Request("https://lexdag.pages.dev/api/v1/auth/logout", { method: "POST" }),
      env,
      mockFetch204,
    );
    expect(res204.status).toBe(204);
    expect(res204.headers.get("X-Custom-Hop")).toBeNull();
    expect(res204.headers.get("X-Keep")).toBe("ok");
  });

  it("RF-4: manifiestos Cloudflare Pages (_routes.json, _headers, wrangler.toml sin secretos, sin 404.html raiz) y guia docs/DESPLIEGUE.md completa", () => {
    const webRoot = path.resolve(__dirname, "..", "..");
    const repoRoot = path.resolve(webRoot, "..");

    const routesPath = path.join(webRoot, "public", "_routes.json");
    const headersPath = path.join(webRoot, "public", "_headers");
    const wranglerPath = path.join(webRoot, "wrangler.toml");
    const notFoundPath = path.join(webRoot, "public", "404.html");
    const deployDocPath = path.join(repoRoot, "docs", "DESPLIEGUE.md");

    expect(existsSync(notFoundPath)).toBe(false);

    const routes = JSON.parse(readFileSync(routesPath, "utf8")) as {
      version: number;
      include: string[];
      exclude: string[];
    };
    expect(routes.version).toBe(1);
    expect(routes.include).toEqual(["/api/*", "/healthz"]);
    expect(routes.exclude).toEqual([]);

    const headers = readFileSync(headersPath, "utf8");
    expect(headers).toContain("X-Content-Type-Options: nosniff");
    expect(headers).toContain("X-Frame-Options: DENY");
    expect(headers).toContain("Referrer-Policy: no-referrer");
    expect(headers).toContain("Content-Security-Policy:");
    expect(headers).toContain("default-src 'self'");
    expect(headers).toContain("frame-ancestors 'none'");
    expect(headers).toContain("Strict-Transport-Security: max-age=31536000; includeSubDomains");
    expect(headers).toContain("max-age=31536000, immutable");
    expect(headers).toContain("Cache-Control: no-cache");

    const wrangler = readFileSync(wranglerPath, "utf8");
    expect(wrangler).toContain('pages_build_output_dir = "dist"');
    expect(wrangler).not.toContain("LEXDAG_PROXY_SHARED_SECRET");

    const deployDoc = readFileSync(deployDocPath, "utf8");
    expect(deployDoc).toContain("Cloudflare Pages");
    expect(deployDoc).toContain("LEXDAG_API_ORIGIN");
    expect(deployDoc).toContain("LEXDAG_PROXY_SHARED_SECRET");
    expect(deployDoc).toContain("LEXDAG_ALLOWED_ORIGINS");
  });

  it("AUD-11: cambiar de organizacion purga evidence, commits (DAG) y dag-commits de la organizacion previa", async () => {
    const ORG_B_ID = "22222222-2222-4222-8222-222222222222";
    const fetchMock = vi.fn<typeof fetch>(async (input, init) => {
      const req = input instanceof Request ? input : new Request(input, init);
      const url = new URL(req.url, "http://localhost:5173");
      if (url.pathname === "/api/v1/auth/me") {
        return jsonResponse({
          user_id: "u-1",
          display_name: "Ana Multi",
          auth_method: "session",
          memberships: [
            {
              organization_id: ORG_A_ID,
              org_slug: "acme",
              org_name: "Acme Demo",
              role: "approver",
            },
            {
              organization_id: ORG_B_ID,
              org_slug: "beta",
              org_name: "Beta Legal",
              role: "viewer",
            },
          ],
        });
      }
      if (url.pathname.endsWith("/repos")) {
        return jsonResponse({ items: [] });
      }
      return jsonResponse({ status: 404, code: "RESOURCE_NOT_FOUND", detail: url.pathname }, 404);
    });
    vi.stubGlobal("fetch", fetchMock);

    const history = createMemoryHistory({
      initialEntries: [`/orgs/${ORG_A_ID}/repos`],
    });
    const { client: queryClient } = renderWithQuery(<App history={history} />);

    // Precargar caché de la organización A incluyendo claves de evidencias y DAG.
    const orgASelect = await screen.findByTestId("org-selector");
    queryClient.setQueryData(["evidence", ORG_A_ID, REPO_1_ID, "all"], [{ id: "ev-a" }]);
    queryClient.setQueryData(["commits", ORG_A_ID, REPO_1_ID, "dag", "all"], [{ commit_hash: C0_HASH }]);
    queryClient.setQueryData(["dag-commits", ORG_A_ID, REPO_1_ID, "all"], [{ commit_hash: C0_HASH }]);

    const user = userEvent.setup();
    await user.selectOptions(orgASelect, ORG_B_ID);

    await waitFor(() => {
      expect(history.location.pathname).toBe(`/orgs/${ORG_B_ID}/repos`);
    });
    expect(queryClient.getQueryData(["evidence", ORG_A_ID, REPO_1_ID, "all"])).toBeUndefined();
    expect(queryClient.getQueryData(["commits", ORG_A_ID, REPO_1_ID, "dag", "all"])).toBeUndefined();
    expect(queryClient.getQueryData(["dag-commits", ORG_A_ID, REPO_1_ID, "all"])).toBeUndefined();
  });
});
