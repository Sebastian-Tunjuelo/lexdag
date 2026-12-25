export interface TreeConflictDetail {
  doc_key: string;
  kind: string;
  target: string;
  base: string;
  ours: string;
  theirs: string;
}

export interface GateFailureDetail {
  gate: string;
  code: string;
  detail: string;
}

export interface FieldProblemDetail {
  message?: string;
  location?: string;
  value?: unknown;
}

export interface ProblemDetailsPayload {
  type?: string;
  title?: string;
  status?: number;
  detail?: string;
  instance?: string;
  code?: string;
  errors?: FieldProblemDetail[] | null;
  conflicts?: TreeConflictDetail[] | null;
  failed_gates?: GateFailureDetail[] | null;
}

export class ApiProblemError extends Error {
  readonly status: number;
  readonly code: string;
  readonly title: string;
  readonly detail: string;
  readonly errors: FieldProblemDetail[];
  readonly conflicts: TreeConflictDetail[];
  readonly failedGates: GateFailureDetail[];

  constructor(status: number, payload: ProblemDetailsPayload = {}) {
    const code = payload.code ?? defaultCodeForStatus(status);
    const title = payload.title ?? defaultTitleForStatus(status);
    const detail = payload.detail ?? defaultDetailForStatus(status);
    super(detail);
    this.name = "ApiProblemError";
    this.status = payload.status ?? status;
    this.code = code;
    this.title = title;
    this.detail = detail;
    this.errors = Array.isArray(payload.errors) ? payload.errors : [];
    this.conflicts = Array.isArray(payload.conflicts) ? payload.conflicts : [];
    this.failedGates = Array.isArray(payload.failed_gates)
      ? payload.failed_gates
      : [];
  }
}

function defaultCodeForStatus(status: number): string {
  switch (status) {
    case 400:
      return "INVALID_REQUEST";
    case 401:
      return "UNAUTHORIZED";
    case 403:
      return "FORBIDDEN";
    case 404:
      return "RESOURCE_NOT_FOUND";
    case 409:
      return "CONFLICT";
    case 422:
      return "VALIDATION_ERROR";
    case 429:
      return "RATE_LIMIT_EXCEEDED";
    case 503:
      return "SERVICE_UNAVAILABLE";
    default:
      return status >= 500 ? "INTERNAL_ERROR" : "UNKNOWN_ERROR";
  }
}

function defaultTitleForStatus(status: number): string {
  switch (status) {
    case 400:
      return "Solicitud inválida";
    case 401:
      return "No autenticado";
    case 403:
      return "Acceso denegado";
    case 404:
      return "Recurso no encontrado";
    case 409:
      return "Conflicto";
    case 422:
      return "Error de validación";
    case 429:
      return "Límite de solicitudes excedido";
    case 503:
      return "Servicio no disponible";
    default:
      return "Error del servidor";
  }
}

function defaultDetailForStatus(status: number): string {
  switch (status) {
    case 401:
      return "Tu sesión no es válida o ha expirado. Inicia sesión nuevamente.";
    case 403:
      return "No cuentas con permisos suficientes para ejecutar esta acción.";
    case 404:
      return "El recurso solicitado no existe o no pertenece a la organización activa.";
    case 429:
      return "Demasiadas solicitudes en poco tiempo. Espera un momento e intenta de nuevo.";
    case 503:
      return "El servicio está temporalmente ocupado o no disponible. Intenta de nuevo en unos segundos.";
    default:
      return "Ocurrió un error al comunicarse con lexdagd.";
  }
}

export function toApiProblemError(
  status: number,
  rawError: unknown,
): ApiProblemError {
  if (rawError && typeof rawError === "object") {
    return new ApiProblemError(status, rawError as ProblemDetailsPayload);
  }
  if (typeof rawError === "string" && rawError.trim().length > 0) {
    return new ApiProblemError(status, { detail: rawError });
  }
  return new ApiProblemError(status);
}

export function isApiProblemError(err: unknown): err is ApiProblemError {
  return err instanceof ApiProblemError;
}

export function conflictKindLabel(kind: string): string {
  switch (kind) {
    case "modify-modify":
      return "Modificación concurrente";
    case "delete-modify":
      return "Eliminado en un lado y modificado en otro";
    case "delete-parent":
      return "Eliminación de cláusula padre con hijas";
    case "move-cycle":
      return "Ciclo jerárquico al mover cláusulas";
    case "move-move":
      return "Movimiento concurrente de cláusula";
    case "level-conflict":
      return "Conflicto de nivel jerárquico";
    case "term-conflict":
      return "Conflicto en término de portada";
    case "meta-conflict":
      return "Conflicto en metadatos";
    case "preamble-conflict":
      return "Conflicto en preámbulo";
    case "rules-conflict":
      return "Conflicto en .lexdag/rules.yaml";
    default:
      return kind;
  }
}
