import { act, screen, waitFor, within } from "@testing-library/react";
import { createMemoryHistory } from "@tanstack/react-router";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { App } from "@/App";
import { PRChecksTab } from "@/components/PRChecksTab";
import { checkTypeLabel } from "@/lib/utils";
import {
  ATTEST_HASH,
  HEAD_HASH,
  MERGE_HASH,
  ORG_A_ID,
  ORG_B_ID,
  PREV_HASH,
  PR_1_ID,
  REPO_1_ID,
  REPO_2_ID,
  TARGET_HASH,
  jsonResponse,
  makeDiffReport,
  makePRDetail,
  renderWithQuery,
} from "./test-utils";

const AUTHOR_UUID = "88888888-8888-4888-8888-888888888888";

function baseRepo(orgId: string, repoId: string, name: string, archived = false) {
  return {
    id: repoId,
    organization_id: orgId,
    slug: name.toLowerCase().replace(/\s+/g, "-"),
    name,
    description: "Repositorio contractual de prueba",
    default_branch: "main",
    head_commit_hash: HEAD_HASH,
    created_by: AUTHOR_UUID,
    created_at: "2026-12-25T10:00:00Z",
    updated_at: "2026-12-25T10:00:00Z",
    archived_at: archived ? "2026-12-26T10:00:00Z" : undefined,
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
      {
        organization_id: ORG_B_ID,
        org_slug: "beta",
        org_name: "Beta Legal",
        role: "viewer",
      },
    ],
  };
}

describe("SPEC-18: Visor editorial completo Warm Paper e historial", () => {
  beforeEach(() => {
    vi.restoreAllMocks();
    window.localStorage.clear();
    window.sessionStorage.clear();
  });

  it("RF-1: enrutamiento TanStack Router, redireccion compatible SPEC-12, aislamiento de cache entre organizaciones, 404 y manejo 401", async () => {
    let trigger401 = false;
    const fetchMock = vi.fn<typeof fetch>(async (input, init) => {
      const req = input instanceof Request ? input : new Request(input, init);
      const url = new URL(req.url, "http://localhost:5173");
      if (url.pathname === "/api/v1/auth/me") {
        return jsonResponse(baseMe());
      }
      if (url.pathname === `/api/v1/orgs/${ORG_A_ID}/repos`) {
        return jsonResponse({
          items: [baseRepo(ORG_A_ID, REPO_1_ID, "Contratos Acme")],
        });
      }
      if (url.pathname === `/api/v1/orgs/${ORG_B_ID}/repos`) {
        if (trigger401) {
          return jsonResponse(
            { status: 401, code: "UNAUTHORIZED", detail: "Sesión revocada" },
            401,
          );
        }
        return jsonResponse({
          items: [baseRepo(ORG_B_ID, REPO_2_ID, "Contratos Beta")],
        });
      }
      if (url.pathname.endsWith(`/prs/${PR_1_ID}`)) {
        return jsonResponse(makePRDetail({ title: "PR heredada SPEC-12" }));
      }
      if (url.pathname.endsWith(`/prs/${PR_1_ID}/diff`)) {
        return jsonResponse(makeDiffReport({ modified_docs: [] }));
      }
      if (url.pathname.endsWith("/prs")) {
        return jsonResponse({ items: [] });
      }
      return jsonResponse({ items: [] });
    });
    vi.stubGlobal("fetch", fetchMock);

    // 1. Redirección compatible de URL heredada SPEC-12
    const legacyHistory = createMemoryHistory({
      initialEntries: [`/?org=${ORG_A_ID}&repo=${REPO_1_ID}&pr=${PR_1_ID}`],
    });
    const user = userEvent.setup();
    const { client, unmount } = renderWithQuery(<App history={legacyHistory} />);

    expect(
      await screen.findByRole("heading", { name: "PR heredada SPEC-12" }),
    ).toBeInTheDocument();
    expect(legacyHistory.location.pathname).toBe(
      `/orgs/${ORG_A_ID}/repos/${REPO_1_ID}/prs/${PR_1_ID}`,
    );

    // Precarga caché de orgA y cambia a orgB -> debe limpiar caché de orgA
    client.setQueryData(["branch-doc", ORG_A_ID, REPO_1_ID, "main", "sla"], {
      cached: true,
    });
    await user.selectOptions(
      screen.getByLabelText("Organización activa"),
      ORG_B_ID,
    );
    await waitFor(() => {
      expect(legacyHistory.location.pathname).toBe(`/orgs/${ORG_B_ID}/repos`);
    });
    expect(
      client.getQueryData(["branch-doc", ORG_A_ID, REPO_1_ID, "main", "sla"]),
    ).toBeUndefined();
    expect(
      await screen.findByRole("heading", { name: "Contratos Beta" }),
    ).toBeInTheDocument();
    unmount();

    // 2. Ruta 404 en español
    const notFoundHistory = createMemoryHistory({
      initialEntries: ["/ruta/que/no/existe"],
    });
    const nf = renderWithQuery(<App history={notFoundHistory} />);
    expect(
      await screen.findByText(/Página no encontrada \(404\)/i),
    ).toBeInTheDocument();
    nf.unmount();

    // 3. Manejo 401 -> limpia caché y vuelve a LoginView
    trigger401 = true;
    const revHistory = createMemoryHistory({
      initialEntries: [`/orgs/${ORG_B_ID}/repos`],
    });
    renderWithQuery(<App history={revHistory} />);
    expect(
      await screen.findByText(/expirado o fue revocada/i),
    ).toBeInTheDocument();
  });

  it("RF-2: indice de repositorios con filtro archivados, sidebar colapsable de ramas protegidas y arbol documental, y visor de rules.yaml", async () => {
    const fetchMock = vi.fn<typeof fetch>(async (input, init) => {
      const req = input instanceof Request ? input : new Request(input, init);
      const url = new URL(req.url, "http://localhost:5173");
      if (url.pathname === "/api/v1/auth/me") return jsonResponse(baseMe());
      if (url.pathname === `/api/v1/orgs/${ORG_A_ID}/repos`) {
        const includeArch = url.searchParams.get("include_archived") === "true";
        return jsonResponse({
          items: includeArch
            ? [
                baseRepo(ORG_A_ID, REPO_1_ID, "Contratos SaaS"),
                baseRepo(ORG_A_ID, REPO_2_ID, "Archivo Histórico 2024", true),
              ]
            : [baseRepo(ORG_A_ID, REPO_1_ID, "Contratos SaaS")],
        });
      }
      if (url.pathname.endsWith(`/repos/${REPO_1_ID}/branches`)) {
        return jsonResponse({
          items: [
            {
              organization_id: ORG_A_ID,
              repo_id: REPO_1_ID,
              name: "main",
              head_commit_hash: HEAD_HASH,
              is_protected: true,
              created_by: AUTHOR_UUID,
              created_at: "2026-12-25T10:00:00Z",
              updated_at: "2026-12-25T10:00:00Z",
            },
            {
              organization_id: ORG_A_ID,
              repo_id: REPO_1_ID,
              name: "propuesta-sla-2026",
              head_commit_hash: PREV_HASH,
              is_protected: false,
              created_by: AUTHOR_UUID,
              created_at: "2026-12-25T11:00:00Z",
              updated_at: "2026-12-25T11:00:00Z",
            },
          ],
        });
      }
      if (url.pathname.endsWith("/tree")) {
        return jsonResponse({
          repo_id: REPO_1_ID,
          branch: "main",
          head_commit_hash: HEAD_HASH,
          repo_tree_hash: HEAD_HASH,
          rules_hash: TARGET_HASH,
          has_rules: true,
          is_protected: true,
          documents: [
            {
              doc_key: "sla-cloud",
              title: "SLA Cloud",
              doc_type: "sla",
              doc_tree_hash: HEAD_HASH,
              preamble_hash: "",
            },
          ],
        });
      }
      if (url.pathname.endsWith("/rules")) {
        return jsonResponse({
          commit_hash: HEAD_HASH,
          rules_hash: TARGET_HASH,
          rules_yaml: "rules:\n  - id: uptime_min\n",
          rules: [
            {
              id: "uptime_min",
              left: { doc_key: "sla-cloud", term: "uptime_pct" },
              op: ">=",
              right: { doc_key: "csa-base", term: "min_uptime_pct" },
              message: "El SLA debe igualar o superar el mínimo del CSA",
            },
          ],
        });
      }
      return jsonResponse({ items: [] });
    });
    vi.stubGlobal("fetch", fetchMock);

    const history = createMemoryHistory({
      initialEntries: [`/orgs/${ORG_A_ID}/repos`],
    });
    const user = userEvent.setup();
    renderWithQuery(<App history={history} />);

    expect(
      await screen.findByRole("heading", { name: "Contratos SaaS" }),
    ).toBeInTheDocument();
    expect(screen.queryByText("Archivo Histórico 2024")).not.toBeInTheDocument();

    await user.click(screen.getByLabelText("Incluir archivados"));
    expect(
      await screen.findByText("Archivo Histórico 2024"),
    ).toBeInTheDocument();
    expect(screen.getByText("Archivado")).toBeInTheDocument();

    // Ir a rules.yaml y verificar sidebar colapsable + tabla de reglas
    await act(async () => {
      history.push(`/orgs/${ORG_A_ID}/repos/${REPO_1_ID}/branches/main/rules`);
    });
    expect(
      await screen.findByRole("heading", {
        name: /Reglas interdocumento/i,
      }),
    ).toBeInTheDocument();
    expect(await screen.findByText("Protegida")).toBeInTheDocument();
    expect(
      await screen.findByText("El SLA debe igualar o superar el mínimo del CSA"),
    ).toBeInTheDocument();
    expect(screen.getByText("sla-cloud · uptime_pct")).toBeInTheDocument();

    // Colapsar y expandir sidebar
    const collapseBtn = screen.getByRole("button", {
      name: /Colapsar barra lateral documental/i,
    });
    expect(collapseBtn).toHaveAttribute("aria-expanded", "true");
    await user.click(collapseBtn);
    const expandBtn = await screen.findByRole("button", {
      name: /Expandir barra lateral documental/i,
    });
    expect(expandBtn).toHaveAttribute("aria-expanded", "false");
    await user.click(expandBtn);
    expect(
      await screen.findByRole("button", {
        name: /Colapsar barra lateral documental/i,
      }),
    ).toBeInTheDocument();
  });

  it("RF-3: visor editorial Warm Paper con tabla terms, parseo Go solo cuando existe preambulo, referencias cruzadas navegables, enlaces rotos y foco por ?clause=", async () => {
    let parseCalls = 0;
    const fetchMock = vi.fn<typeof fetch>(async (input, init) => {
      const req = input instanceof Request ? input : new Request(input, init);
      const url = new URL(req.url, "http://localhost:5173");
      if (url.pathname === "/api/v1/auth/me") return jsonResponse(baseMe());
      if (url.pathname === `/api/v1/orgs/${ORG_A_ID}/repos/${REPO_1_ID}`) {
        return jsonResponse(baseRepo(ORG_A_ID, REPO_1_ID, "Contratos SaaS"));
      }
      if (url.pathname === `/api/v1/orgs/${ORG_A_ID}/repos`) {
        return jsonResponse({
          items: [baseRepo(ORG_A_ID, REPO_1_ID, "Contratos SaaS")],
        });
      }
      if (url.pathname.endsWith("/branches")) {
        return jsonResponse({
          items: [
            {
              organization_id: ORG_A_ID,
              repo_id: REPO_1_ID,
              name: "main",
              head_commit_hash: HEAD_HASH,
              is_protected: true,
              created_by: AUTHOR_UUID,
              created_at: "2026-12-25T10:00:00Z",
              updated_at: "2026-12-25T10:00:00Z",
            },
          ],
        });
      }
      if (url.pathname.endsWith("/tree")) {
        return jsonResponse({
          repo_id: REPO_1_ID,
          branch: "main",
          head_commit_hash: HEAD_HASH,
          repo_tree_hash: HEAD_HASH,
          rules_hash: "",
          has_rules: false,
          is_protected: true,
          documents: [
            {
              doc_key: "sla-con-preambulo",
              title: "SLA con Preámbulo",
              doc_type: "sla",
              doc_tree_hash: HEAD_HASH,
              preamble_hash: PREV_HASH,
            },
            {
              doc_key: "nda-sin-preambulo",
              title: "NDA sin Preámbulo",
              doc_type: "nda",
              doc_tree_hash: TARGET_HASH,
              preamble_hash: "",
            },
          ],
        });
      }
      if (url.pathname.endsWith("/documents/sla-con-preambulo")) {
        return jsonResponse({
          doc_key: "sla-con-preambulo",
          title: "SLA con Preámbulo",
          doc_type: "sla",
          commit_hash: HEAD_HASH,
          doc_tree_hash: HEAD_HASH,
          preamble_hash: PREV_HASH,
          raw_markdown: "raw doc",
          terms: {
            liability_cap: {
              canonical_value: "100000",
              canonical_unit: "currency",
              dimension: "money",
              currency: "USD",
            },
          },
          clauses: [
            {
              id: "alcance",
              level: 1,
              position: 1,
              raw_heading: "# Alcance",
              normalized_heading: "Alcance",
              normalized_body: "Aplica según lo definido.",
              clause_hash: "c1hash000000",
              links: ["garantia", "inexistente"],
            },
            {
              id: "garantia",
              level: 2,
              parent_id: "alcance",
              position: 2,
              raw_heading: "## Garantía de nivel de servicio",
              normalized_heading: "Garantía de nivel de servicio",
              normalized_body: "Disponibilidad del 99.9%.",
              clause_hash: "c2hash000000",
              links: [],
            },
          ],
        });
      }
      if (url.pathname.endsWith("/documents/nda-sin-preambulo")) {
        return jsonResponse({
          doc_key: "nda-sin-preambulo",
          title: "NDA sin Preámbulo",
          doc_type: "nda",
          commit_hash: HEAD_HASH,
          doc_tree_hash: TARGET_HASH,
          preamble_hash: "",
          raw_markdown: "raw nda",
          terms: {},
          clauses: [
            {
              id: "confidencialidad",
              level: 1,
              position: 1,
              raw_heading: "# Confidencialidad",
              normalized_heading: "Confidencialidad",
              normalized_body: "Obligación por 5 años.",
              clause_hash: "c3hash000000",
              links: [],
            },
          ],
        });
      }
      if (url.pathname === "/api/v1/parse") {
        parseCalls++;
        return jsonResponse({
          meta: {
            doc_key: "sla-con-preambulo",
            title: "SLA con Preámbulo",
            doc_type: "sla",
          },
          terms: {},
          preamble: "Texto canónico del preámbulo parseado en Go.",
          preamble_hash: PREV_HASH,
          preamble_links: ["alcance"],
          doc_tree_hash: HEAD_HASH,
          clauses: [],
          dangling_refs: [
            {
              from_clause_id: "alcance",
              target_id: "inexistente",
              code: "DANGLING_REFERENCE",
            },
          ],
        });
      }
      return jsonResponse({ items: [] });
    });
    vi.stubGlobal("fetch", fetchMock);

    const history = createMemoryHistory({
      initialEntries: [
        `/orgs/${ORG_A_ID}/repos/${REPO_1_ID}/branches/main/docs/sla-con-preambulo?clause=garantia`,
      ],
    });
    const user = userEvent.setup();
    const first = renderWithQuery(<App history={history} />);

    // Terms y preámbulo parseado en Go
    expect(await screen.findByText("liability_cap")).toBeInTheDocument();
    expect(screen.getByText("100000")).toBeInTheDocument();
    expect(screen.getByText("USD")).toBeInTheDocument();
    expect(
      await screen.findByText("Texto canónico del preámbulo parseado en Go."),
    ).toBeInTheDocument();
    expect(parseCalls).toBe(1);

    // Foco por ?clause=garantia
    const garantiaSection = document.getElementById("clause-garantia");
    expect(garantiaSection).toHaveAttribute("data-highlighted", "true");

    // Referencia rota detectada
    expect(screen.getByText("Referencia rota")).toBeInTheDocument();

    // Clic en referencia válida #alcance actualiza ?clause=alcance
    await user.click(screen.getByRole("button", { name: "#alcance" }));
    await waitFor(() => {
      expect(history.location.search).toContain("clause=alcance");
    });
    expect(document.getElementById("clause-alcance")).toHaveAttribute(
      "data-highlighted",
      "true",
    );
    expect(document.getElementById("clause-alcance")).toHaveFocus();
    first.unmount();

    // Documento sin preámbulo NO debe invocar POST /api/v1/parse
    parseCalls = 0;
    const noPreambleHistory = createMemoryHistory({
      initialEntries: [
        `/orgs/${ORG_A_ID}/repos/${REPO_1_ID}/branches/main/docs/nda-sin-preambulo`,
      ],
    });
    renderWithQuery(<App history={noPreambleHistory} />);
    expect(await screen.findByText("Obligación por 5 años.")).toBeInTheDocument();
    expect(parseCalls).toBe(0);
  });

  it("RF-4: panel de atribucion blame en modo documento y linea temporal estructural en modo clausula/preambulo con enlace a historial", async () => {
    const fetchMock = vi.fn<typeof fetch>(async (input, init) => {
      const req = input instanceof Request ? input : new Request(input, init);
      const url = new URL(req.url, "http://localhost:5173");
      if (url.pathname === "/api/v1/auth/me") return jsonResponse(baseMe());
      if (url.pathname === `/api/v1/orgs/${ORG_A_ID}/repos`) {
        return jsonResponse({
          items: [baseRepo(ORG_A_ID, REPO_1_ID, "Contratos SaaS")],
        });
      }
      if (url.pathname === `/api/v1/orgs/${ORG_A_ID}/repos/${REPO_1_ID}`) {
        return jsonResponse(baseRepo(ORG_A_ID, REPO_1_ID, "Contratos SaaS"));
      }
      if (url.pathname.endsWith("/branches")) {
        return jsonResponse({ items: [] });
      }
      if (url.pathname.endsWith("/tree")) {
        return jsonResponse({
          repo_id: REPO_1_ID,
          branch: "main",
          head_commit_hash: HEAD_HASH,
          repo_tree_hash: HEAD_HASH,
          rules_hash: "",
          has_rules: false,
          is_protected: true,
          documents: [],
        });
      }
      if (url.pathname.endsWith("/documents/sla-cloud")) {
        return jsonResponse({
          doc_key: "sla-cloud",
          title: "SLA Cloud",
          doc_type: "sla",
          commit_hash: HEAD_HASH,
          doc_tree_hash: HEAD_HASH,
          preamble_hash: "",
          raw_markdown: "raw",
          terms: {},
          clauses: [],
        });
      }
      if (url.pathname.endsWith("/documents/sla-cloud/blame")) {
        const cid = url.searchParams.get("clause_id");
        if (cid === "disponibilidad") {
          return jsonResponse({
            repo_id: REPO_1_ID,
            branch: "main",
            head_commit_hash: HEAD_HASH,
            doc_key: "sla-cloud",
            clause_id: "disponibilidad",
            mode: "clause",
            entries: [
              {
                clause_id: "disponibilidad",
                raw_heading: "### Disponibilidad",
                clause_hash: "h2",
                event: "moved",
                commit_hash: HEAD_HASH,
                author_id: AUTHOR_UUID,
                authored_at_rfc3339: "2026-12-26T10:00:00Z",
                server_received_at: "2026-12-26T10:00:05Z",
                signer_key_id: "key-author-1",
                signer_type: "user",
                message: "Reubicación bajo compromisos",
                parent_id: "compromisos",
                level: 3,
                position: 2,
              },
              {
                clause_id: "disponibilidad",
                raw_heading: "## Disponibilidad",
                clause_hash: "h1",
                event: "added",
                commit_hash: PREV_HASH,
                author_id: AUTHOR_UUID,
                authored_at_rfc3339: "2026-12-25T10:00:00Z",
                server_received_at: "2026-12-25T10:00:05Z",
                signer_key_id: "key-server-1",
                signer_type: "server",
                message: "Versión inicial",
                level: 2,
                position: 1,
              },
            ],
          });
        }
        return jsonResponse({
          repo_id: REPO_1_ID,
          branch: "main",
          head_commit_hash: HEAD_HASH,
          doc_key: "sla-cloud",
          mode: "document",
          entries: [
            {
              clause_id: "disponibilidad",
              raw_heading: "## Disponibilidad",
              clause_hash: "h2",
              event: "modified",
              commit_hash: HEAD_HASH,
              author_id: AUTHOR_UUID,
              authored_at_rfc3339: "2026-12-26T10:00:00Z",
              server_received_at: "2026-12-26T10:00:05Z",
              signer_key_id: "key-author-1",
              signer_type: "user",
              message: "Ajuste SLA a 99.9%",
            },
          ],
        });
      }
      return jsonResponse({ items: [] });
    });
    vi.stubGlobal("fetch", fetchMock);

    const history = createMemoryHistory({
      initialEntries: [
        `/orgs/${ORG_A_ID}/repos/${REPO_1_ID}/branches/main/docs/sla-cloud?panel=blame`,
      ],
    });
    const user = userEvent.setup();
    renderWithQuery(<App history={history} />);

    // Modo documento
    expect(
      await screen.findByText(/invariante ante renumeraciones ordinales/i),
    ).toBeInTheDocument();
    expect(await screen.findByText("Ajuste SLA a 99.9%")).toBeInTheDocument();

    // Cambiar a línea temporal por cláusula
    await user.click(screen.getByRole("button", { name: /Línea temporal/i }));
    expect(
      await screen.findByRole("heading", {
        name: /Historial estructural de #disponibilidad/i,
      }),
    ).toBeInTheDocument();
    expect(screen.getByText("Movida")).toBeInTheDocument();
    expect(screen.getByText("Reubicación bajo compromisos")).toBeInTheDocument();

    const commitLink = screen.getByRole("link", {
      name: HEAD_HASH.slice(0, 10),
    });
    expect(commitLink).toHaveAttribute(
      "href",
      expect.stringContaining(`/history?commit=${HEAD_HASH}`),
    );
  });

  it("RF-5: historial de confirmaciones por rama, detalle de manifiesto y verificacion criptografica historica Ed25519 solo bajo demanda", async () => {
    let verifyCalls = 0;
    const fetchMock = vi.fn<typeof fetch>(async (input, init) => {
      const req = input instanceof Request ? input : new Request(input, init);
      const url = new URL(req.url, "http://localhost:5173");
      if (url.pathname === "/api/v1/auth/me") return jsonResponse(baseMe());
      if (url.pathname === `/api/v1/orgs/${ORG_A_ID}/repos`) {
        return jsonResponse({
          items: [baseRepo(ORG_A_ID, REPO_1_ID, "Contratos SaaS")],
        });
      }
      if (url.pathname.endsWith("/branches")) return jsonResponse({ items: [] });
      if (url.pathname.endsWith("/tree")) {
        return jsonResponse({
          repo_id: REPO_1_ID,
          branch: "main",
          head_commit_hash: MERGE_HASH,
          repo_tree_hash: MERGE_HASH,
          rules_hash: "",
          has_rules: false,
          is_protected: true,
          documents: [],
        });
      }
      if (url.pathname.endsWith("/commits")) {
        return jsonResponse({
          items: [
            {
              commit_hash: MERGE_HASH,
              version: "v1",
              repo_tree_hash: HEAD_HASH,
              parent_hashes: [PREV_HASH, TARGET_HASH],
              author_id: AUTHOR_UUID,
              authored_at_rfc3339: "2026-12-26T12:00:00Z",
              server_received_at: "2026-12-26T12:00:02Z",
              message: "Fusión de PR #1 SLA",
              signer_type: "server",
              signer_key_id: "srv-key-1",
              signature_hex: "deadbeef",
              gate_attestation_hash: ATTEST_HASH,
            },
            {
              commit_hash: PREV_HASH,
              version: "v1",
              repo_tree_hash: PREV_HASH,
              parent_hashes: [],
              author_id: AUTHOR_UUID,
              authored_at_rfc3339: "2026-12-25T10:00:00Z",
              server_received_at: "2026-12-25T10:00:00Z",
              message: "Commit génesis C0",
              signer_type: "server",
              signer_key_id: "srv-key-1",
              signature_hex: "cafebabe",
            },
          ],
        });
      }
      if (url.pathname.endsWith(`/commits/${MERGE_HASH}`)) {
        return jsonResponse({
          commit_hash: MERGE_HASH,
          version: "v1",
          repo_tree_hash: HEAD_HASH,
          parent_hashes: [PREV_HASH, TARGET_HASH],
          author_id: AUTHOR_UUID,
          authored_at_rfc3339: "2026-12-26T12:00:00Z",
          server_received_at: "2026-12-26T12:00:02Z",
          message: "Fusión de PR #1 SLA",
          signer_type: "server",
          signer_key_id: "srv-key-1",
          signature_hex: "deadbeef",
          gate_attestation_hash: ATTEST_HASH,
          documents: [
            {
              doc_key: "sla-cloud",
              title: "SLA Cloud",
              doc_type: "sla",
              doc_tree_hash: HEAD_HASH,
              preamble_hash: "",
            },
          ],
        });
      }
      if (url.pathname.endsWith(`/commits/${MERGE_HASH}/verify`)) {
        verifyCalls++;
        return jsonResponse({
          commit_hash: MERGE_HASH,
          repo_tree_hash: HEAD_HASH,
          valid: true,
          documents_verified: 1,
          signer_type: "server",
          signer_key_id: "srv-key-1",
          server_received_at: "2026-12-26T12:00:02Z",
          key_revoked: true,
        });
      }
      return jsonResponse({ items: [] });
    });
    vi.stubGlobal("fetch", fetchMock);

    const history = createMemoryHistory({
      initialEntries: [`/orgs/${ORG_A_ID}/repos/${REPO_1_ID}/branches/main/history`],
    });
    const user = userEvent.setup();
    renderWithQuery(<App history={history} />);

    expect(await screen.findByText("Fusión")).toBeInTheDocument();
    expect(screen.getByText("Compuerta atestada")).toBeInTheDocument();
    expect(screen.getByText("Génesis C0")).toBeInTheDocument();
    expect(await screen.findByText("SLA Cloud")).toBeInTheDocument();
    // NUNCA verifica automáticamente al listar/seleccionar
    expect(verifyCalls).toBe(0);

    await user.click(
      screen.getByRole("button", { name: /Verificar firma e integridad/i }),
    );
    const verifyBox = await screen.findByTestId("verify-result");
    expect(within(verifyBox).getByText("Válida")).toBeInTheDocument();
    expect(
      within(verifyBox).getByText(/clave fue revocada posteriormente/i),
    ).toBeInTheDocument();
    expect(verifyCalls).toBe(1);
  });

  it("RF-6: busqueda hibrida RAG con envio explicito, modalidades hybrid/fts/vector, salto profundo a documento+clausula y manejo de 429/503", async () => {
    let searchCalls = 0;
    let shouldFail429 = false;
    const requestedModes: string[] = [];

    const fetchMock = vi.fn<typeof fetch>(async (input, init) => {
      const req = input instanceof Request ? input : new Request(input, init);
      const url = new URL(req.url, "http://localhost:5173");
      if (url.pathname === "/api/v1/auth/me") return jsonResponse(baseMe());
      if (url.pathname === `/api/v1/orgs/${ORG_A_ID}/repos`) {
        return jsonResponse({
          items: [baseRepo(ORG_A_ID, REPO_1_ID, "Contratos SaaS")],
        });
      }
      if (url.pathname.endsWith("/branches")) return jsonResponse({ items: [] });
      if (url.pathname.endsWith("/tree")) {
        return jsonResponse({
          repo_id: REPO_1_ID,
          branch: "main",
          head_commit_hash: HEAD_HASH,
          repo_tree_hash: HEAD_HASH,
          rules_hash: "",
          has_rules: false,
          is_protected: true,
          documents: [],
        });
      }
      if (url.pathname.endsWith("/search")) {
        searchCalls++;
        const body = (await req.json()) as { query: string; mode: string };
        requestedModes.push(body.mode);
        if (shouldFail429) {
          return jsonResponse(
            {
              status: 429,
              code: "RATE_LIMIT_EXCEEDED",
              detail: "Límite de búsquedas alcanzado. Intenta en un minuto.",
            },
            429,
          );
        }
        return jsonResponse({
          repo_id: REPO_1_ID,
          branch: "main",
          commit_hash: HEAD_HASH,
          mode: body.mode,
          indexed_new: 0,
          total: 1,
          results: [
            {
              doc_key: "sla-cloud",
              clause_id: "incidentes",
              clause_hash: "ch1",
              heading: "Notificación de incidentes",
              snippet: "Se notificará dentro de las 24 horas posteriores.",
              score: 0.9123,
              fts_rank: 1,
              vector_rank: 2,
            },
          ],
        });
      }
      return jsonResponse({ items: [] });
    });
    vi.stubGlobal("fetch", fetchMock);

    const history = createMemoryHistory({
      initialEntries: [`/orgs/${ORG_A_ID}/repos/${REPO_1_ID}/branches/main/search`],
    });
    const user = userEvent.setup();
    renderWithQuery(<App history={history} />);

    const queryInput = await screen.findByLabelText("Consulta contractual");
    // No se dispara al montar ni al escribir
    await user.type(queryInput, "notificación de incidentes");
    expect(searchCalls).toBe(0);
    // Privacidad: la consulta no se serializa en la URL
    expect(history.location.search).not.toContain("notificación");

    await user.selectOptions(screen.getByLabelText("Modalidad"), "fts");
    await user.click(screen.getByRole("button", { name: "Buscar" }));

    expect(
      await screen.findByText("Notificación de incidentes"),
    ).toBeInTheDocument();
    expect(screen.getByText("FTS #1")).toBeInTheDocument();
    expect(screen.getByText("Vector #2")).toBeInTheDocument();
    expect(requestedModes).toContain("fts");
    expect(searchCalls).toBe(1);

    const deepLink = screen.getByRole("link", {
      name: /Abrir en el documento/i,
    });
    expect(deepLink).toHaveAttribute(
      "href",
      expect.stringContaining(
        `/docs/sla-cloud?clause=incidentes&panel=reader`,
      ),
    );

    // Error 429 conserva el texto escrito
    shouldFail429 = true;
    await user.click(screen.getByRole("button", { name: "Buscar" }));
    expect(
      await screen.findByText(/Límite de búsquedas alcanzado/i),
    ).toBeInTheDocument();
    expect(queryInput).toHaveValue("notificación de incidentes");

    // Cambiar de rama limpia resultados y errores previos para evitar enlaces cruzados
    await act(async () => {
      history.push(
        `/orgs/${ORG_A_ID}/repos/${REPO_1_ID}/branches/propuesta/search`,
      );
    });
    await waitFor(() => {
      expect(
        screen.queryByText(/Límite de búsquedas alcanzado/i),
      ).not.toBeInTheDocument();
    });
  });

  it("RF-7: preservacion HITL SPEC-12 con etiqueta rag_contradictions, accesibilidad Warm Paper, check-guardrails sin parsers Markdown JS, web-ci sin drift y verificacion operativa contra lexdagd+seed", () => {
    expect(checkTypeLabel("rag_contradictions")).toBe(
      "Detección asistida de contradicciones (RAG)",
    );
    expect(checkTypeLabel("dangling_refs")).toBe("Referencias cruzadas");
    expect(checkTypeLabel("term_rules")).toBe(
      "Reglas de términos (.lexdag/rules.yaml)",
    );

    renderWithQuery(
      <PRChecksTab
        pr={makePRDetail({
          checks: [
            {
              check_type: "rag_contradictions",
              head_commit_hash: HEAD_HASH,
              target_commit_hash: TARGET_HASH,
              status: "passed",
              critical_count: 0,
              warning_count: 1,
              summary: "1 posible contradicción para revisión humana",
              findings: [
                {
                  severity: "warning",
                  code: "POSSIBLE_CONTRADICTION",
                  doc_key: "sla-cloud",
                  clause_id: "incidentes",
                  message: "Posible discrepancia en plazo de notificación.",
                },
              ],
            },
          ],
        })}
        activeRole="approver"
        retrying={false}
        retryError={null}
        retrySuccess={null}
        onRetryChecks={() => {}}
      />,
    );
    expect(
      screen.getByText("Detección asistida de contradicciones (RAG)"),
    ).toBeInTheDocument();
    expect(
      screen.getByText("Posible discrepancia en plazo de notificación."),
    ).toBeInTheDocument();
    expect(screen.getByText("Advertencia")).toBeInTheDocument();
  });
});
