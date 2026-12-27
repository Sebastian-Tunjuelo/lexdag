import { clsx, type ClassValue } from "clsx";
import { twMerge } from "tailwind-merge";

export function cn(...inputs: ClassValue[]): string {
  return twMerge(clsx(inputs));
}

export function shortHash(hash: string | null | undefined, length = 10): string {
  if (!hash) return "—";
  return hash.slice(0, length);
}

export function formatDateTime(iso: string | null | undefined): string {
  if (!iso) return "—";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  return new Intl.DateTimeFormat("es-CO", {
    dateStyle: "medium",
    timeStyle: "short",
  }).format(d);
}

export function roleLabel(role: string | undefined): string {
  switch (role) {
    case "owner":
      return "Propietario (owner)";
    case "approver":
      return "Aprobador (approver)";
    case "editor":
      return "Editor (editor)";
    case "viewer":
      return "Lector (viewer)";
    default:
      return role ?? "Sin rol";
  }
}

export function prStatusLabel(status: string | undefined): string {
  switch (status) {
    case "open":
      return "Abierta";
    case "merged":
      return "Fusionada";
    case "closed":
      return "Cerrada";
    default:
      return status ?? "Desconocido";
  }
}

export function checkTypeLabel(checkType: string): string {
  switch (checkType) {
    case "dangling_refs":
      return "Referencias cruzadas";
    case "term_rules":
      return "Reglas de términos (.lexdag/rules.yaml)";
    case "rag_contradictions":
      return "Detección asistida de contradicciones (RAG)";
    default:
      return checkType;
  }
}

export function blameEventLabel(event: string): string {
  switch (event) {
    case "added":
      return "Añadida";
    case "modified":
      return "Modificada";
    case "moved":
      return "Movida";
    case "level_changed":
      return "Nivel cambiado";
    case "removed":
      return "Eliminada";
    default:
      return event;
  }
}

export function signerTypeLabel(signerType: string): string {
  switch (signerType) {
    case "user":
      return "Autor Ed25519";
    case "server":
      return "Servidor Ed25519";
    default:
      return signerType;
  }
}

export function searchModeLabel(mode: string): string {
  switch (mode) {
    case "hybrid":
      return "Híbrida (RRF)";
    case "fts":
      return "Texto exacto (FTS)";
    case "vector":
      return "Semántica (Vector)";
    default:
      return mode;
  }
}

export function checkStatusLabel(status: string): string {
  switch (status) {
    case "passed":
      return "Aprobada";
    case "failed":
      return "Fallida";
    case "error":
      return "Error";
    case "running":
      return "En ejecución";
    case "pending":
      return "Pendiente";
    default:
      return status;
  }
}

export function evidenceKindLabel(kind: string): string {
  switch (kind) {
    case "clause_ref":
      return "Cláusula interna";
    case "attachment":
      return "Adjunto";
    case "external_url":
      return "URL externa";
    default:
      return kind;
  }
}

export function canReviewOrMergeRole(role: string | undefined): boolean {
  return role === "owner" || role === "approver";
}

export function canWriteRole(role: string | undefined): boolean {
  return role === "owner" || role === "approver" || role === "editor";
}
