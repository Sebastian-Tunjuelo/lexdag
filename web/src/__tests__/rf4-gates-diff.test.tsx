import { screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { PRDetailView } from "@/components/PRDetailView";
import {
  HEAD_HASH,
  ORG_A_ID,
  PR_1_ID,
  REPO_1_ID,
  jsonResponse,
  makeDiffReport,
  makePRDetail,
  renderWithQuery,
} from "./test-utils";

describe("RF-4: panel de 4 Merge Gates fail-closed y diff estructural accesible (fuente única Go)", () => {
  beforeEach(() => {
    vi.restoreAllMocks();
  });

  it("RF-4: muestra compuertas fail-closed, tags ortogonales, <del>/<ins> y llama /parse solo si preamble_changed", async () => {
    const calledPaths: string[] = [];
    const fetchMock = vi.fn<typeof fetch>(async (input, init) => {
      const req = input instanceof Request ? input : new Request(input, init);
      const url = new URL(req.url, "http://localhost:5173");
      calledPaths.push(url.pathname);
      if (url.pathname.endsWith(`/prs/${PR_1_ID}`)) {
        return jsonResponse(makePRDetail());
      }
      if (url.pathname.endsWith(`/prs/${PR_1_ID}/diff`)) {
        return jsonResponse(
          makeDiffReport({
            rules_changed: true,
            modified_docs: [
              {
                doc_key: "sla-cloud",
                metadata_changed: true,
                old_title: "SLA 2025",
                new_title: "SLA 2026",
                preamble_changed: true,
                term_changes: [{ key: "uptime_pct", old: "99.5%", new: "99.9%" }],
                clauses: [
                  {
                    id: "disponibilidad",
                    modified: true,
                    moved: true,
                    level_changed: true,
                    old_pos: 1,
                    new_pos: 2,
                    old_parent: "alcance",
                    new_parent: "compromisos",
                    old_level: 2,
                    new_level: 3,
                  },
                ],
              },
            ],
          }),
        );
      }
      if (url.pathname.includes("/branches/main/documents/sla-cloud")) {
        return jsonResponse({
          doc_key: "sla-cloud",
          title: "SLA 2025",
          doc_type: "sla",
          commit_hash: HEAD_HASH,
          doc_tree_hash: "h-old",
          preamble_hash: "p-old",
          raw_markdown: "old preamble markdown",
          terms: {},
          clauses: [
            {
              id: "disponibilidad",
              level: 2,
              parent_id: "alcance",
              position: 1,
              raw_heading: "## Disponibilidad",
              normalized_heading: "Disponibilidad",
              normalized_body: "Garantía 99.5% mensual.",
              clause_hash: "c1",
              links: [],
            },
          ],
        });
      }
      if (url.pathname.includes("/branches/propuesta-sla-2026/documents/sla-cloud")) {
        return jsonResponse({
          doc_key: "sla-cloud",
          title: "SLA 2026",
          doc_type: "sla",
          commit_hash: HEAD_HASH,
          doc_tree_hash: "h-new",
          preamble_hash: "p-new",
          raw_markdown: "new preamble markdown",
          terms: {},
          clauses: [
            {
              id: "disponibilidad",
              level: 3,
              parent_id: "compromisos",
              position: 2,
              raw_heading: "### Disponibilidad",
              normalized_heading: "Disponibilidad",
              normalized_body: "Garantía 99.9% mensual.",
              clause_hash: "c2",
              links: [],
            },
          ],
        });
      }
      if (url.pathname === "/api/v1/parse") {
        const body = (await req.json()) as { markdown: string };
        return jsonResponse({
          meta: { doc_key: "sla-cloud", title: "SLA", doc_type: "sla" },
          terms: {},
          preamble: body.markdown.includes("old") ? "Preámbulo anterior" : "Preámbulo nuevo",
          preamble_hash: "p",
          preamble_links: [],
          doc_tree_hash: "t",
          clauses: [],
          dangling_refs: [],
        });
      }
      return jsonResponse({});
    });
    vi.stubGlobal("fetch", fetchMock);

    renderWithQuery(
      <PRDetailView
        orgId={ORG_A_ID}
        repoId={REPO_1_ID}
        prId={PR_1_ID}
        activeRole="approver"
        onResetPRSelection={vi.fn()}
      />,
    );

    expect(await screen.findByTestId("gate1")).toHaveAttribute("data-state", "failed");
    expect(screen.getByTestId("gate2")).toHaveAttribute("data-state", "failed");
    expect(screen.getByTestId("gate3")).toHaveAttribute("data-state", "passed");
    expect(screen.getByTestId("gate4")).toHaveAttribute("data-state", "passed");
    expect(screen.getByText(/MISSING_CITATION/i)).toBeInTheDocument();

    expect(await screen.findByText("Modificada")).toBeInTheDocument();
    expect(screen.getByText("Movida")).toBeInTheDocument();
    expect(screen.getByText("Nivel cambiado")).toBeInTheDocument();
    expect(screen.getByText(/\.lexdag\/rules\.yaml/i)).toBeInTheDocument();
    expect(await screen.findByText(/Preámbulo anterior/)).toBeInTheDocument();
    expect(screen.getByText(/Preámbulo nuevo/)).toBeInTheDocument();
    expect(screen.getByText(/Garantía 99\.5% mensual\./).tagName).toBe("DEL");
    expect(screen.getByText(/Garantía 99\.9% mensual\./).tagName).toBe("INS");
    expect(calledPaths.filter((p) => p === "/api/v1/parse").length).toBe(2);
  });

  it("RF-4: no consulta documentos de rama ni /parse cuando PR tiene source_branch_missing", async () => {
    const calledPaths: string[] = [];
    const fetchMock = vi.fn<typeof fetch>(async (input, init) => {
      const req = input instanceof Request ? input : new Request(input, init);
      const url = new URL(req.url, "http://localhost:5173");
      calledPaths.push(url.pathname);
      if (url.pathname.endsWith(`/prs/${PR_1_ID}`)) {
        return jsonResponse(makePRDetail({ source_branch_missing: true }));
      }
      if (url.pathname.endsWith(`/prs/${PR_1_ID}/diff`)) {
        return jsonResponse(
          makeDiffReport({
            has_conflicts: true,
            conflicts: [
              {
                doc_key: "sla-cloud",
                kind: "modify-modify",
                target: "disponibilidad",
                base: "99.5%",
                ours: "99.9%",
                theirs: "99.8%",
              },
            ],
          }),
        );
      }
      return jsonResponse({});
    });
    vi.stubGlobal("fetch", fetchMock);

    renderWithQuery(
      <PRDetailView
        orgId={ORG_A_ID}
        repoId={REPO_1_ID}
        prId={PR_1_ID}
        activeRole="editor"
        onResetPRSelection={vi.fn()}
      />,
    );

    expect(
      await screen.findByText(/Conflictos de fusión 3-way detectados/i),
    ).toBeInTheDocument();
    await waitFor(() => {
      expect(calledPaths.some((p) => p.includes("/documents/"))).toBe(false);
      expect(calledPaths.includes("/api/v1/parse")).toBe(false);
    });
  });
});
