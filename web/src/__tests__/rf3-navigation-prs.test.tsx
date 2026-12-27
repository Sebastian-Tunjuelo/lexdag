import { screen, waitFor } from "@testing-library/react";
import { createMemoryHistory } from "@tanstack/react-router";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { App } from "@/App";
import {
  HEAD_HASH,
  ORG_A_ID,
  ORG_B_ID,
  PR_1_ID,
  REPO_1_ID,
  REPO_2_ID,
  jsonResponse,
  makeDiffReport,
  makePRDetail,
  renderWithQuery,
} from "./test-utils";

describe("RF-3: selector org/repo, filtro de PRs, sincronización URL y 404 anti-IDOR", () => {
  beforeEach(() => {
    vi.restoreAllMocks();
  });

  it("RF-3: cambia organización, filtra PRs por estado y navega en rutas tipadas", async () => {
    const requestedStatuses: string[] = [];
    const fetchMock = vi.fn<typeof fetch>(async (input, init) => {
      const req = input instanceof Request ? input : new Request(input, init);
      const url = new URL(req.url, "http://localhost:5173");
      if (url.pathname === "/api/v1/auth/me") {
        return jsonResponse({
          user_id: "u-1",
          display_name: "Ana Aprobadora",
          auth_method: "session",
          memberships: [
            { organization_id: ORG_A_ID, org_slug: "acme", org_name: "Acme Demo", role: "approver" },
            { organization_id: ORG_B_ID, org_slug: "beta", org_name: "Beta Legal", role: "viewer" },
          ],
        });
      }
      if (url.pathname === `/api/v1/orgs/${ORG_A_ID}/repos`) {
        return jsonResponse({
          items: [
            {
              id: REPO_1_ID,
              organization_id: ORG_A_ID,
              slug: "contratos",
              name: "Contratos SaaS",
              default_branch: "main",
              description: "",
              head_commit_hash: HEAD_HASH,
              created_by: "u-1",
              created_at: "2026-12-25T15:00:00Z",
              updated_at: "2026-12-25T15:00:00Z",
            },
          ],
        });
      }
      if (url.pathname === `/api/v1/orgs/${ORG_B_ID}/repos`) {
        return jsonResponse({
          items: [
            {
              id: REPO_2_ID,
              organization_id: ORG_B_ID,
              slug: "ndas",
              name: "NDAs Beta",
              default_branch: "main",
              description: "",
              head_commit_hash: HEAD_HASH,
              created_by: "u-1",
              created_at: "2026-12-25T15:00:00Z",
              updated_at: "2026-12-25T15:00:00Z",
            },
          ],
        });
      }
      if (url.pathname === `/api/v1/orgs/${ORG_A_ID}/repos/${REPO_1_ID}/prs`) {
        const st = url.searchParams.get("status") ?? "open";
        requestedStatuses.push(st);
        if (st === "open") {
          return jsonResponse({
            items: [
              {
                id: PR_1_ID,
                organization_id: ORG_A_ID,
                repo_id: REPO_1_ID,
                pr_number: 7,
                title: "Propuesta SLA 2026",
                description: "",
                source_branch: "propuesta-sla-2026",
                target_branch: "main",
                status: "open",
                base_commit_hash: HEAD_HASH,
                head_commit_hash: HEAD_HASH,
                created_by: "u-2",
                created_at: "2026-12-25T15:00:00Z",
                updated_at: "2026-12-25T16:00:00Z",
              },
            ],
          });
        }
        return jsonResponse({ items: [] });
      }
      if (url.pathname.endsWith(`/prs/${PR_1_ID}`)) {
        return jsonResponse(makePRDetail({ pr_number: 7, title: "Propuesta SLA 2026" }));
      }
      if (url.pathname.endsWith(`/prs/${PR_1_ID}/diff`)) {
        return jsonResponse(makeDiffReport());
      }
      if (url.pathname.endsWith("/documents/sla-cloud")) {
        return jsonResponse({
          doc_key: "sla-cloud",
          title: "SLA Cloud",
          doc_type: "sla",
          commit_hash: HEAD_HASH,
          doc_tree_hash: HEAD_HASH,
          preamble_hash: "",
          raw_markdown: "---\n---",
          terms: {},
          clauses: [],
        });
      }
      return jsonResponse({ items: [] });
    });
    vi.stubGlobal("fetch", fetchMock);

    const history = createMemoryHistory({
      initialEntries: [`/orgs/${ORG_A_ID}/repos/${REPO_1_ID}/prs`],
    });
    const user = userEvent.setup();
    renderWithQuery(<App history={history} />);

    expect(await screen.findByText("Propuesta SLA 2026")).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: /Propuesta SLA 2026/i }));
    await waitFor(() => {
      expect(history.location.pathname).toBe(
        `/orgs/${ORG_A_ID}/repos/${REPO_1_ID}/prs/${PR_1_ID}`,
      );
    });

    await user.click(screen.getByRole("tab", { name: "Fusionadas" }));
    await waitFor(() => {
      expect(requestedStatuses).toContain("merged");
    });
    expect(await screen.findByText(/No hay propuestas en estado/i)).toBeInTheDocument();

    await user.selectOptions(screen.getByLabelText("Organización activa"), ORG_B_ID);
    await waitFor(() => {
      expect(history.location.pathname).toBe(`/orgs/${ORG_B_ID}/repos`);
    });
    expect(screen.getByTestId("active-role-badge")).toHaveTextContent("viewer");
  });

  it("RF-3: maneja 404 RESOURCE_NOT_FOUND con acción para volver al listado válido", async () => {
    const history = createMemoryHistory({
      initialEntries: [`/?org=${ORG_A_ID}&repo=${REPO_1_ID}&pr=${PR_1_ID}`],
    });
    const fetchMock = vi.fn<typeof fetch>(async (input, init) => {
      const req = input instanceof Request ? input : new Request(input, init);
      const url = new URL(req.url, "http://localhost:5173");
      if (url.pathname === "/api/v1/auth/me") {
        return jsonResponse({
          user_id: "u-1",
          display_name: "Ana Aprobadora",
          auth_method: "session",
          memberships: [
            { organization_id: ORG_A_ID, org_slug: "acme", org_name: "Acme Demo", role: "approver" },
          ],
        });
      }
      if (url.pathname.endsWith("/repos")) {
        return jsonResponse({
          items: [
            {
              id: REPO_1_ID,
              organization_id: ORG_A_ID,
              slug: "contratos",
              name: "Contratos SaaS",
              default_branch: "main",
              description: "",
              head_commit_hash: HEAD_HASH,
              created_by: "u-1",
              created_at: "2026-12-25T15:00:00Z",
              updated_at: "2026-12-25T15:00:00Z",
            },
          ],
        });
      }
      if (url.pathname.endsWith("/prs")) {
        return jsonResponse({ items: [] });
      }
      if (url.pathname.endsWith(`/prs/${PR_1_ID}`)) {
        return jsonResponse(
          { status: 404, code: "RESOURCE_NOT_FOUND", detail: "propuesta no encontrada" },
          404,
        );
      }
      return jsonResponse({ items: [] });
    });
    vi.stubGlobal("fetch", fetchMock);

    const user = userEvent.setup();
    renderWithQuery(<App history={history} />);

    expect(await screen.findByText("Propuesta de cambio no encontrada")).toBeInTheDocument();
    expect(history.location.pathname).toBe(
      `/orgs/${ORG_A_ID}/repos/${REPO_1_ID}/prs/${PR_1_ID}`,
    );

    await user.click(screen.getByRole("button", { name: "Volver al listado válido" }));
    await waitFor(() => {
      expect(history.location.pathname).toBe(
        `/orgs/${ORG_A_ID}/repos/${REPO_1_ID}/prs`,
      );
    });
  });
});
