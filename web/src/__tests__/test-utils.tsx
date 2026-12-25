import type { ReactElement } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render } from "@testing-library/react";
import type { PRDetail, PRDiffReport } from "@/lib/api/client";

export const ORG_A_ID = "11111111-1111-4111-8111-111111111111";
export const ORG_B_ID = "22222222-2222-4222-8222-222222222222";
export const REPO_1_ID = "33333333-3333-4333-8333-333333333333";
export const REPO_2_ID = "44444444-4444-4444-8444-444444444444";
export const PR_1_ID = "55555555-5555-4555-8555-555555555555";
export const EV_1_ID = "66666666-6666-4666-8666-666666666666";
export const HEAD_HASH =
  "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa";
export const PREV_HASH =
  "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb";
export const TARGET_HASH =
  "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc";
export const MERGE_HASH =
  "dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd";
export const ATTEST_HASH =
  "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee";
export const SHA256_EV =
  "ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff";

export function renderWithQuery(ui: ReactElement) {
  const client = new QueryClient({
    defaultOptions: {
      queries: { retry: false, staleTime: 0 },
      mutations: { retry: false },
    },
  });
  return {
    client,
    ...render(<QueryClientProvider client={client}>{ui}</QueryClientProvider>),
  };
}

export function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: {
      "Content-Type":
        status >= 400 ? "application/problem+json" : "application/json",
    },
  });
}

export function makePRDetail(overrides: Partial<PRDetail> = {}): PRDetail {
  return {
    id: PR_1_ID,
    organization_id: ORG_A_ID,
    repo_id: REPO_1_ID,
    pr_number: 1,
    title: "Actualización de disponibilidad SLA 2026",
    description: "Ajuste de tiempo de respuesta y métricas de soporte.",
    source_branch: "propuesta-sla-2026",
    target_branch: "main",
    status: "open",
    base_commit_hash: TARGET_HASH,
    head_commit_hash: HEAD_HASH,
    created_by: "77777777-7777-4777-8777-777777777777",
    created_at: "2026-12-25T15:00:00Z",
    updated_at: "2026-12-25T16:00:00Z",
    citations: [],
    reviews: [],
    checks: [
      {
        check_type: "dangling_refs",
        head_commit_hash: HEAD_HASH,
        target_commit_hash: TARGET_HASH,
        status: "passed",
        critical_count: 0,
        warning_count: 0,
        findings: [],
        summary: "Sin referencias rotas.",
      },
      {
        check_type: "term_rules",
        head_commit_hash: HEAD_HASH,
        target_commit_hash: TARGET_HASH,
        status: "passed",
        critical_count: 0,
        warning_count: 0,
        findings: [],
        summary: "Todas las reglas interdocumento se cumplen.",
      },
    ],
    gates: {
      pr_id: PR_1_ID,
      pr_status: "open",
      head_commit_hash: HEAD_HASH,
      target_commit_hash: TARGET_HASH,
      ready_to_merge: false,
      gate1_citations: {
        passed: false,
        required_target_keys: ["doc:sla-cloud:clause:disponibilidad"],
        covered_target_keys: [],
        missing_target_keys: ["doc:sla-cloud:clause:disponibilidad"],
      },
      gate2_approvals: {
        passed: false,
        valid_approvers: [],
        changes_requested_by: [],
        ineligible_reviewers_seen: [],
        revoked_role_approvers: [],
      },
      gate3_merge_conflicts: {
        passed: true,
        conflict_count: 0,
      },
      gate4_checks: {
        passed: true,
        required_checks: ["dangling_refs", "term_rules"],
        passed_checks: ["dangling_refs", "term_rules"],
        unresolved_checks: [],
        failed_checks: [],
        total_critical_hits: 0,
      },
      failed_gates: [
        {
          gate: "citations",
          code: "MISSING_CITATION",
          detail: "faltan citas verificables para: doc:sla-cloud:clause:disponibilidad",
        },
        {
          gate: "approvals",
          code: "MISSING_APPROVAL",
          detail: "se requiere al menos una aprobación humana vigente",
        },
      ],
    },
    ...overrides,
  };
}

export function makeDiffReport(overrides: Partial<PRDiffReport> = {}): PRDiffReport {
  return {
    pr_id: PR_1_ID,
    comparison_base: "target_vs_merged",
    lca_commit_hash: TARGET_HASH,
    source_head_hash: HEAD_HASH,
    target_head_hash: TARGET_HASH,
    has_conflicts: false,
    conflicts: [],
    added_docs: [],
    removed_docs: [],
    modified_docs: [
      {
        doc_key: "sla-cloud",
        metadata_changed: false,
        preamble_changed: false,
        term_changes: [
          {
            key: "uptime_pct",
            old: "99.5%",
            new: "99.9%",
          },
        ],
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
    rules_changed: false,
    substantive_changes: [],
    ...overrides,
  };
}
