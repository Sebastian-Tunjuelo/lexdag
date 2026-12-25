export interface UrlSelection {
  orgId: string | null;
  repoId: string | null;
  prId: string | null;
}

const UUID_RE =
  /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

function readUuidParam(params: URLSearchParams, name: string): string | null {
  const val = params.get(name)?.trim() ?? "";
  return UUID_RE.test(val) ? val : null;
}

export function readUrlSelection(search = window.location.search): UrlSelection {
  const params = new URLSearchParams(search);
  return {
    orgId: readUuidParam(params, "org"),
    repoId: readUuidParam(params, "repo"),
    prId: readUuidParam(params, "pr"),
  };
}

export function writeUrlSelection(
  selection: UrlSelection,
  mode: "push" | "replace" = "push",
): void {
  const params = new URLSearchParams();
  if (selection.orgId) params.set("org", selection.orgId);
  if (selection.repoId) params.set("repo", selection.repoId);
  if (selection.prId) params.set("pr", selection.prId);
  const query = params.toString();
  const nextUrl = `${window.location.pathname}${query ? `?${query}` : ""}`;
  const currentUrl = `${window.location.pathname}${window.location.search}`;
  if (nextUrl === currentUrl) return;
  if (mode === "replace") {
    window.history.replaceState(null, "", nextUrl);
  } else {
    window.history.pushState(null, "", nextUrl);
  }
}
