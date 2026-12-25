import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { PRDetailView } from "@/components/PRDetailView";
import {
  ATTEST_HASH,
  HEAD_HASH,
  MERGE_HASH,
  ORG_A_ID,
  PREV_HASH,
  PR_1_ID,
  REPO_1_ID,
  jsonResponse,
  makeDiffReport,
  makePRDetail,
  renderWithQuery,
} from "./test-utils";

describe("RF-6: gobernanza HITL según rol vivo, revisión sobre head y fusión CAS con diálogo", () => {
  beforeEach(() => {
    vi.restoreAllMocks();
  });

  it("RF-6: viewer/editor no ven botones activos de aprobar ni fusionar", async () => {
    const fetchMock = vi.fn<typeof fetch>(async (input, init) => {
      const req = input instanceof Request ? input : new Request(input, init);
      const url = new URL(req.url, "http://localhost:5173");
      if (url.pathname.endsWith(`/prs/${PR_1_ID}`)) {
        return jsonResponse(makePRDetail());
      }
      if (url.pathname.endsWith(`/prs/${PR_1_ID}/diff`)) {
        return jsonResponse(makeDiffReport({ modified_docs: [] }));
      }
      return jsonResponse({});
    });
    vi.stubGlobal("fetch", fetchMock);

    const user = userEvent.setup();
    renderWithQuery(
      <PRDetailView
        orgId={ORG_A_ID}
        repoId={REPO_1_ID}
        prId={PR_1_ID}
        activeRole="editor"
        onResetPRSelection={vi.fn()}
      />,
    );

    await user.click(await screen.findByRole("tab", { name: /Revisión y fusión \(HITL\)/i }));
    expect(await screen.findByText(/Acciones HITL restringidas/i)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Aprobar revisión/i })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Fusionar en main/i })).not.toBeInTheDocument();
  });

  it("RF-6: approver aprueba head vigente, confirma fusión en AlertDialog y ve hashes de atestación", async () => {
    let reviewBody: Record<string, unknown> | null = null;
    let mergedState = false;
    const fetchMock = vi.fn<typeof fetch>(async (input, init) => {
      const req = input instanceof Request ? input : new Request(input, init);
      const url = new URL(req.url, "http://localhost:5173");
      if (url.pathname.endsWith(`/prs/${PR_1_ID}`) && req.method === "GET") {
        return jsonResponse(
          makePRDetail({
            status: mergedState ? "merged" : "open",
            merge_commit_hash: mergedState ? MERGE_HASH : undefined,
            gate_attestation_hash: mergedState ? ATTEST_HASH : undefined,
            reviews: [
              {
                id: "rev-old",
                pr_id: PR_1_ID,
                commit_hash: PREV_HASH,
                reviewer_id: "u-9",
                reviewer_live_role: "approver",
                decision: "approved",
                comment: "Revisión de commit previo",
                created_at: "2026-12-24T10:00:00Z",
              },
            ],
            gates: {
              pr_id: PR_1_ID,
              pr_status: mergedState ? "merged" : "open",
              head_commit_hash: HEAD_HASH,
              target_commit_hash: HEAD_HASH,
              ready_to_merge: !mergedState,
              gate1_citations: { passed: true, required_target_keys: [], covered_target_keys: [], missing_target_keys: [] },
              gate2_approvals: { passed: true, valid_approvers: ["u-1"], changes_requested_by: [], ineligible_reviewers_seen: [], revoked_role_approvers: [] },
              gate3_merge_conflicts: { passed: true, conflict_count: 0 },
              gate4_checks: { passed: true, required_checks: ["dangling_refs"], passed_checks: ["dangling_refs"], unresolved_checks: [], failed_checks: [], total_critical_hits: 0 },
              failed_gates: [],
            },
          }),
        );
      }
      if (url.pathname.endsWith(`/prs/${PR_1_ID}/diff`)) {
        return jsonResponse(makeDiffReport({ modified_docs: [] }));
      }
      if (url.pathname.endsWith(`/prs/${PR_1_ID}/reviews`) && req.method === "POST") {
        reviewBody = (await req.json()) as Record<string, unknown>;
        return jsonResponse(
          {
            id: "rev-new",
            pr_id: PR_1_ID,
            commit_hash: HEAD_HASH,
            reviewer_id: "u-1",
            reviewer_live_role: "approver",
            decision: "approved",
            comment: "Aprobado tras revisar evidencias",
            created_at: "2026-12-25T17:00:00Z",
          },
          201,
        );
      }
      if (url.pathname.endsWith(`/prs/${PR_1_ID}/merge`) && req.method === "POST") {
        mergedState = true;
        return jsonResponse({
          pr_id: PR_1_ID,
          pr_number: 1,
          merged: true,
          idempotent_replay: false,
          merge_commit_hash: MERGE_HASH,
          gate_attestation_hash: ATTEST_HASH,
          target_branch: "main",
          source_branch: "propuesta-sla-2026",
          merged_at: "2026-12-25T17:05:00Z",
        });
      }
      return jsonResponse({});
    });
    vi.stubGlobal("fetch", fetchMock);

    const user = userEvent.setup();
    renderWithQuery(
      <PRDetailView
        orgId={ORG_A_ID}
        repoId={REPO_1_ID}
        prId={PR_1_ID}
        activeRole="approver"
        onResetPRSelection={vi.fn()}
      />,
    );

    await user.click(await screen.findByRole("tab", { name: /Revisión y fusión \(HITL\)/i }));
    expect(await screen.findByText("Histórica — commit anterior")).toBeInTheDocument();

    await user.type(
      screen.getByLabelText(/Comentario de revisión/i),
      "Aprobado tras revisar evidencias",
    );
    await user.click(screen.getByRole("button", { name: /Aprobar revisión/i }));

    await waitFor(() => {
      expect(reviewBody).toEqual({
        commit_hash: HEAD_HASH,
        decision: "approved",
        comment: "Aprobado tras revisar evidencias",
      });
    });
    expect(await screen.findByText(/Aprobación humana registrada/i)).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: /Fusionar en main/i }));
    expect(await screen.findByRole("alertdialog")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: /Confirmar fusión/i }));

    expect(await screen.findByText(MERGE_HASH)).toBeInTheDocument();
    expect(screen.getByText(ATTEST_HASH)).toBeInTheDocument();
  });

  it("RF-6: muestra failed_gates[] si POST /merge devuelve 422 MERGE_GATE_BLOCKED", async () => {
    const fetchMock = vi.fn<typeof fetch>(async (input, init) => {
      const req = input instanceof Request ? input : new Request(input, init);
      const url = new URL(req.url, "http://localhost:5173");
      if (url.pathname.endsWith(`/prs/${PR_1_ID}`) && req.method === "GET") {
        return jsonResponse(
          makePRDetail({
            gates: {
              pr_id: PR_1_ID,
              pr_status: "open",
              head_commit_hash: HEAD_HASH,
              target_commit_hash: HEAD_HASH,
              ready_to_merge: true,
              gate1_citations: { passed: true, required_target_keys: [], covered_target_keys: [], missing_target_keys: [] },
              gate2_approvals: { passed: true, valid_approvers: ["u-1"], changes_requested_by: [], ineligible_reviewers_seen: [], revoked_role_approvers: [] },
              gate3_merge_conflicts: { passed: true, conflict_count: 0 },
              gate4_checks: { passed: true, required_checks: ["dangling_refs"], passed_checks: ["dangling_refs"], unresolved_checks: [], failed_checks: [], total_critical_hits: 0 },
              failed_gates: [],
            },
          }),
        );
      }
      if (url.pathname.endsWith(`/prs/${PR_1_ID}/diff`)) {
        return jsonResponse(makeDiffReport({ modified_docs: [] }));
      }
      if (url.pathname.endsWith(`/prs/${PR_1_ID}/merge`) && req.method === "POST") {
        return jsonResponse(
          {
            status: 422,
            code: "MERGE_GATE_BLOCKED",
            detail: "La fusión fue bloqueada por compuertas pendientes.",
            failed_gates: [
              {
                gate: "citations",
                code: "MISSING_CITATION",
                detail: "faltan citas verificables",
              },
            ],
          },
          422,
        );
      }
      return jsonResponse({});
    });
    vi.stubGlobal("fetch", fetchMock);

    const user = userEvent.setup();
    renderWithQuery(
      <PRDetailView
        orgId={ORG_A_ID}
        repoId={REPO_1_ID}
        prId={PR_1_ID}
        activeRole="owner"
        onResetPRSelection={vi.fn()}
      />,
    );

    await user.click(await screen.findByRole("tab", { name: /Revisión y fusión \(HITL\)/i }));
    await user.click(await screen.findByRole("button", { name: /Fusionar en main/i }));
    await user.click(await screen.findByRole("button", { name: /Confirmar fusión/i }));

    expect(
      await screen.findByText(/La fusión fue bloqueada por compuertas pendientes/i),
    ).toBeInTheDocument();
    expect(screen.getByText(/MISSING_CITATION/)).toBeInTheDocument();
  });
});
