import { act, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { CopyButton } from "@/components/CopyButton";
import { PRDetailView } from "@/components/PRDetailView";
import {
  EV_1_ID,
  HEAD_HASH,
  ORG_A_ID,
  PR_1_ID,
  REPO_1_ID,
  SHA256_EV,
  TARGET_HASH,
  jsonResponse,
  makeDiffReport,
  makePRDetail,
  renderWithQuery,
} from "./test-utils";

describe("RF-5: citas Gate 1 con descarga segura, checks/retry explícito y sync con 409", () => {
  beforeEach(() => {
    vi.restoreAllMocks();
  });

  it("RF-5: muestra cobertura Gate 1, enlace de descarga attachment, retry explícito (nunca en GET) y 409 MERGE_CONFLICT en sync", async () => {
    let retryCalls = 0;
    let syncCalls = 0;
    const fetchMock = vi.fn<typeof fetch>(async (input, init) => {
      const req = input instanceof Request ? input : new Request(input, init);
      const url = new URL(req.url, "http://localhost:5173");
      if (url.pathname.endsWith(`/prs/${PR_1_ID}`)) {
        return jsonResponse(
          makePRDetail({
            citations: [
              {
                id: "cit-1",
                pr_id: PR_1_ID,
                target_key: "doc:sla-cloud:term:uptime_pct",
                evidence_id: EV_1_ID,
                evidence_kind: "attachment",
                evidence_title: "Auditoría SOC 2",
                evidence_sha256: SHA256_EV,
                note: "Sustento técnico",
                created_by: "u-1",
                created_at: "2026-12-25T15:10:00Z",
              },
            ],
            checks: [
              {
                check_type: "term_rules",
                head_commit_hash: HEAD_HASH,
                target_commit_hash: TARGET_HASH,
                status: "failed",
                critical_count: 1,
                warning_count: 0,
                findings: [
                  {
                    code: "RULE_VIOLATION",
                    severity: "critical",
                    doc_key: "sla-cloud",
                    rule_id: "r1",
                    message: "uptime menor al comprometido en CSA",
                  },
                ],
                summary: "1 regla incumplida",
              },
            ],
          }),
        );
      }
      if (url.pathname.endsWith(`/prs/${PR_1_ID}/diff`)) {
        return jsonResponse(makeDiffReport({ modified_docs: [] }));
      }
      if (url.pathname.endsWith("/checks/retry")) {
        retryCalls++;
        return jsonResponse(
          { status: 429, code: "RATE_LIMIT_EXCEEDED", detail: "Espera antes de reintentar checks." },
          429,
        );
      }
      if (url.pathname.endsWith("/sync")) {
        syncCalls++;
        return jsonResponse(
          {
            status: 409,
            code: "MERGE_CONFLICT",
            detail: "Conflictos detectados al sincronizar con main.",
            conflicts: [
              {
                doc_key: "sla-cloud",
                kind: "modify-modify",
                target: "disponibilidad",
                base: "99.5%",
                ours: "99.9%",
                theirs: "99.7%",
              },
            ],
          },
          409,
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
        activeRole="editor"
        onResetPRSelection={vi.fn()}
      />,
    );

    expect(
      await screen.findByRole("heading", {
        name: /Actualización de disponibilidad SLA 2026/i,
      }),
    ).toBeInTheDocument();
    expect(retryCalls).toBe(0);
    expect(syncCalls).toBe(0);

    // Pestaña Citas y evidencias
    await user.click(screen.getByRole("tab", { name: /Citas y evidencias/i }));
    const downloadLink = await screen.findByRole("link", { name: /Descargar/i });
    expect(downloadLink).toHaveAttribute(
      "href",
      `/api/v1/orgs/${ORG_A_ID}/repos/${REPO_1_ID}/evidence/${EV_1_ID}/download`,
    );
    expect(downloadLink).toHaveAttribute("download");
    expect(screen.getByText(/lexdag pr citation add/i)).toBeInTheDocument();

    // Pestaña Verificaciones
    await user.click(screen.getByRole("tab", { name: /Verificaciones/i }));
    expect(await screen.findByText(/RULE_VIOLATION/)).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: /Re-ejecutar verificaciones/i }));
    expect(await screen.findByText(/Espera antes de reintentar checks/i)).toBeInTheDocument();
    expect(retryCalls).toBe(1);

    // Sincronización explícita -> 409 MERGE_CONFLICT
    await user.click(screen.getByRole("button", { name: /Sincronizar con main/i }));
    await waitFor(() => {
      expect(screen.getByText(/409 MERGE_CONFLICT/)).toBeInTheDocument();
    });
    expect(screen.getByText(/99\.7%/)).toBeInTheDocument();
    expect(syncCalls).toBe(1);
  });

  it("AUD-13: detiene el polling de checks tras 3 fallos consecutivos y CopyButton limpia su timer al desmontar", async () => {
    vi.useFakeTimers();
    try {
      let prCalls = 0;
      const fetchMock = vi.fn<typeof fetch>(async (input, init) => {
        const req = input instanceof Request ? input : new Request(input, init);
        const url = new URL(req.url, "http://localhost:5173");
        if (url.pathname.endsWith(`/prs/${PR_1_ID}`)) {
          prCalls += 1;
          if (prCalls === 1) {
            return jsonResponse(
              makePRDetail({
                checks: [
                  {
                    check_type: "rag_contradictions",
                    head_commit_hash: HEAD_HASH,
                    target_commit_hash: TARGET_HASH,
                    status: "running",
                    critical_count: 0,
                    warning_count: 0,
                    findings: [],
                    summary: "Evaluando…",
                  },
                ],
              }),
            );
          }
          return jsonResponse(
            { status: 500, code: "INTERNAL_ERROR", detail: "Fallo transitorio" },
            500,
          );
        }
        if (url.pathname.endsWith(`/prs/${PR_1_ID}/diff`)) {
          return jsonResponse(makeDiffReport({ modified_docs: [] }));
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

      // Carga inicial exitosa con check running.
      await act(async () => {
        await vi.advanceTimersByTimeAsync(10);
      });
      expect(prCalls).toBe(1);

      // 3 fallos consecutivos de polling (5s cada uno) y luego corte.
      for (let i = 0; i < 6; i++) {
        await act(async () => {
          await vi.advanceTimersByTimeAsync(10000);
        });
      }
      expect(prCalls).toBe(4);
      expect(screen.getByTestId("pr-polling-paused-alert")).toBeInTheDocument();

      // Verifica que no continúa consultando después del corte.
      await act(async () => {
        await vi.advanceTimersByTimeAsync(60000);
      });
      expect(prCalls).toBe(4);

      // CopyButton limpia su timer al desmontarse sin warnings ni errores.
      Object.defineProperty(navigator, "clipboard", {
        value: { writeText: vi.fn().mockResolvedValue(undefined) },
        configurable: true,
      });
      const clearTimeoutSpy = vi.spyOn(window, "clearTimeout");
      const { unmount, getByRole } = renderWithQuery(
        <CopyButton value="abc123" label="Copiar prueba" />,
      );
      await act(async () => {
        getByRole("button", { name: "Copiar prueba" }).click();
        await vi.advanceTimersByTimeAsync(1);
      });
      unmount();
      expect(clearTimeoutSpy).toHaveBeenCalled();
      clearTimeoutSpy.mockRestore();
    } finally {
      vi.useRealTimers();
    }
  });
});
