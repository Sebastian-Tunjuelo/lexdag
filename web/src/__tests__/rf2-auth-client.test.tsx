import { screen, waitFor } from "@testing-library/react";
import { createMemoryHistory } from "@tanstack/react-router";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { App } from "@/App";
import { createLexdagClient } from "@/lib/api/client";
import {
  ORG_A_ID,
  ORG_B_ID,
  jsonResponse,
  renderWithQuery,
} from "./test-utils";

describe("RF-2: cliente HTTP CSRF, sesión opaca y ciclo de login/logout/401", () => {
  beforeEach(() => {
    vi.restoreAllMocks();
    window.localStorage.clear();
    window.sessionStorage.clear();
    window.history.replaceState(null, "", "/");
  });

  it("RF-2: cliente HTTP adjunta credentials: include y X-LexDAG-CSRF: 1 en mutaciones sin Authorization", async () => {
    const calls: { url: string; method: string; credentials: string; csrf: string | null; auth: string | null }[] = [];
    const mockFetch: typeof fetch = async (input) => {
      const req = input instanceof Request ? input : new Request(input);
      calls.push({
        url: req.url,
        method: req.method,
        credentials: req.credentials,
        csrf: req.headers.get("X-LexDAG-CSRF"),
        auth: req.headers.get("Authorization"),
      });
      return jsonResponse({ ok: true });
    };

    const client = createLexdagClient(mockFetch);
    await client.GET("/api/v1/auth/me");
    await client.POST("/api/v1/auth/login", {
      body: { email: "approver@demo.lexdag.local", password: "secret" },
    });

    expect(calls[0]?.method).toBe("GET");
    expect(calls[0]?.credentials).toBe("include");
    expect(calls[0]?.csrf).toBeNull();
    expect(calls[0]?.auth).toBeNull();

    expect(calls[1]?.method).toBe("POST");
    expect(calls[1]?.credentials).toBe("include");
    expect(calls[1]?.csrf).toBe("1");
    expect(calls[1]?.auth).toBeNull();
  });

  it("RF-2: muestra login con aviso legal tras 401, conserva correo en error y no persiste secretos", async () => {
    const fetchMock = vi.fn<typeof fetch>(async (input, init) => {
      const req = input instanceof Request ? input : new Request(input, init);
      const url = new URL(req.url, "http://localhost:5173");
      if (url.pathname === "/api/v1/auth/me") {
        return jsonResponse({ status: 401, code: "UNAUTHORIZED", detail: "no autenticado" }, 401);
      }
      if (url.pathname === "/api/v1/auth/login") {
        const body = (await req.json()) as { email: string; password: string };
        if (body.password === "malaclave") {
          return jsonResponse(
            { status: 401, code: "UNAUTHORIZED", detail: "Credenciales inválidas." },
            401,
          );
        }
        return jsonResponse({
          user_id: "u-1",
          display_name: "Ana Aprobadora",
          memberships: [
            { organization_id: ORG_A_ID, org_slug: "acme", org_name: "Acme Demo", role: "approver" },
            { organization_id: ORG_B_ID, org_slug: "beta", org_name: "Beta Corp", role: "viewer" },
          ],
        });
      }
      if (url.pathname === "/api/v1/auth/logout") {
        return new Response(null, { status: 204 });
      }
      if (url.pathname.endsWith("/repos")) {
        return jsonResponse({ items: [] });
      }
      return jsonResponse({ items: [] });
    });
    vi.stubGlobal("fetch", fetchMock);

    const user = userEvent.setup();
    renderWithQuery(
      <App history={createMemoryHistory({ initialEntries: ["/"] })} />,
    );

    expect(await screen.findByRole("heading", { name: /Iniciar sesión/i })).toBeInTheDocument();
    expect(screen.getByText(/No constituye asesoría legal/i)).toBeInTheDocument();

    const emailInput = screen.getByLabelText("Correo electrónico");
    const passwordInput = screen.getByLabelText("Contraseña");

    await user.type(emailInput, "approver@demo.lexdag.local");
    await user.type(passwordInput, "malaclave");
    await user.click(screen.getByRole("button", { name: "Iniciar sesión" }));

    expect(await screen.findByText("Credenciales inválidas.")).toBeInTheDocument();
    expect(emailInput).toHaveValue("approver@demo.lexdag.local");

    await user.clear(passwordInput);
    await user.type(passwordInput, "LexdagDemo2026!");
    await user.click(screen.getByRole("button", { name: "Iniciar sesión" }));

    expect(await screen.findByTestId("user-display-name")).toHaveTextContent("Ana Aprobadora");
    expect(screen.getByTestId("active-role-badge")).toHaveTextContent("approver");
    expect(window.localStorage.length).toBe(0);
    expect(window.sessionStorage.length).toBe(0);

    await user.click(screen.getByRole("button", { name: /Cerrar sesión/i }));
    await waitFor(() => {
      expect(screen.getByRole("heading", { name: /Iniciar sesión/i })).toBeInTheDocument();
    });
  });

  it("RF-2: regresa a login con aviso claro si una petición autenticada responde 401", async () => {
    let reposAttempts = 0;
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
        reposAttempts++;
        return jsonResponse({ status: 401, code: "UNAUTHORIZED", detail: "Sesión revocada" }, 401);
      }
      return jsonResponse({ items: [] });
    });
    vi.stubGlobal("fetch", fetchMock);

    renderWithQuery(
      <App history={createMemoryHistory({ initialEntries: ["/"] })} />,
    );

    expect(await screen.findByText(/expirado o fue revocada/i)).toBeInTheDocument();
    expect(reposAttempts).toBeGreaterThanOrEqual(1);
  });
});
