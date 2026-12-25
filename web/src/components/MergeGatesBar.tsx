import { AlertTriangle, CheckCircle2, Clock, XCircle } from "lucide-react";
import type { MergeGatesReport } from "@/lib/api/client";
import { cn } from "@/lib/utils";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";

interface MergeGatesBarProps {
  gates: MergeGatesReport | undefined;
  prStatus: string;
}

type GateVisualState = "passed" | "failed" | "pending";

interface GateCardData {
  id: string;
  label: string;
  state: GateVisualState;
  detail: string;
}

export function MergeGatesBar({ gates, prStatus }: MergeGatesBarProps) {
  if (!gates) {
    return (
      <Alert variant="neutral" aria-live="polite">
        <AlertTitle>Compuertas de fusión</AlertTitle>
        <AlertDescription>
          {prStatus === "merged"
            ? "Propuesta fusionada. Consulta la pestaña Revisión y fusión (HITL) para ver la atestación."
            : "Estado de compuertas no disponible para esta propuesta."}
        </AlertDescription>
      </Alert>
    );
  }

  const g1 = gates.gate1_citations;
  const g2 = gates.gate2_approvals;
  const g3 = gates.gate3_merge_conflicts;
  const g4 = gates.gate4_checks;

  const missingCitations = g1.missing_target_keys ?? [];
  const requiredCitations = g1.required_target_keys ?? [];
  const validApprovers = g2.valid_approvers ?? [];
  const changesReq = g2.changes_requested_by ?? [];
  const unresolvedChecks = g4.unresolved_checks ?? [];
  const failedChecks = g4.failed_checks ?? [];
  const failedGates = gates.failed_gates ?? [];

  const cards: GateCardData[] = [
    {
      id: "gate1",
      label: "1. Citas verificables",
      state: g1.passed ? "passed" : "failed",
      detail: g1.passed
        ? requiredCitations.length === 0
          ? "Sin cambios que exijan cita"
          : `${(g1.covered_target_keys ?? []).length}/${requiredCitations.length} cambios citados`
        : `${missingCitations.length} cambio(s) sin cita`,
    },
    {
      id: "gate2",
      label: "2. Aprobación humana",
      state: g2.passed ? "passed" : "failed",
      detail: g2.passed
        ? `${validApprovers.length} aprobación(es) vigente(s)`
        : changesReq.length > 0
          ? `${changesReq.length} solicitud(es) de cambio`
          : "Sin aprobación vigente en head",
    },
    {
      id: "gate3",
      label: "3. Conflictos 3-way",
      state: g3.passed ? "passed" : "failed",
      detail: g3.passed
        ? "0 conflictos detectados"
        : g3.graph_error_code
          ? `Error de grafo (${g3.graph_error_code})`
          : `${g3.conflict_count} conflicto(s) pendiente(s)`,
    },
    {
      id: "gate4",
      label: "4. Verificaciones",
      state: g4.passed
        ? "passed"
        : failedChecks.length > 0 || g4.total_critical_hits > 0
          ? "failed"
          : "pending",
      detail: g4.passed
        ? `${(g4.passed_checks ?? []).length} verificación(es) aprobada(s)`
        : unresolvedChecks.length > 0
          ? `${unresolvedChecks.length} pendiente(s)`
          : `${failedChecks.length} fallida(s) · ${g4.total_critical_hits} crítico(s)`,
    },
  ];

  return (
    <section
      aria-label="Estado de las 4 compuertas de fusión"
      aria-live="polite"
      className="space-y-3"
    >
      <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2 xl:grid-cols-4">
        {cards.map((card) => (
          <div
            key={card.id}
            data-testid={card.id}
            data-state={card.state}
            className={cn(
              "rounded-md border px-3 py-2.5",
              card.state === "passed" &&
                "border-[#8CC0A4] bg-[#EAF4EE] text-[#165435]",
              card.state === "failed" &&
                "border-[#D99B9B] bg-[#FAEDED] text-[#7D1F1F]",
              card.state === "pending" &&
                "border-[#D6B06D] bg-[#FBF3E4] text-[#6E4006]",
            )}
          >
            <div className="flex items-center gap-1.5 text-xs font-semibold">
              {card.state === "passed" ? (
                <CheckCircle2 className="h-4 w-4 shrink-0" aria-hidden="true" />
              ) : card.state === "failed" ? (
                <XCircle className="h-4 w-4 shrink-0" aria-hidden="true" />
              ) : (
                <Clock className="h-4 w-4 shrink-0" aria-hidden="true" />
              )}
              <span>{card.label}</span>
            </div>
            <p className="mt-1 text-xs leading-snug">
              <strong className="font-semibold">
                {card.state === "passed"
                  ? "Cumplida"
                  : card.state === "failed"
                    ? "Bloqueada"
                    : "Pendiente"}
                :
              </strong>{" "}
              {card.detail}
            </p>
          </div>
        ))}
      </div>

      {!gates.ready_to_merge && failedGates.length > 0 ? (
        <Alert variant="warning">
          <div className="flex items-start gap-2">
            <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0" aria-hidden="true" />
            <div className="space-y-1">
              <AlertTitle>Fusión bloqueada (fail-closed)</AlertTitle>
              <AlertDescription>
                <ul className="list-disc space-y-0.5 pl-4 text-xs">
                  {failedGates.map((fg, idx) => (
                    <li key={`${fg.gate}-${fg.code}-${idx}`}>
                      <span className="font-mono font-semibold">{fg.code}</span>
                      {": "}
                      {fg.detail}
                    </li>
                  ))}
                </ul>
              </AlertDescription>
            </div>
          </div>
        </Alert>
      ) : null}
    </section>
  );
}
