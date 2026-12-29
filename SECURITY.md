# Política de seguridad y modelo de amenazas (`lexdag`)

Este documento describe con honestidad qué protege `lexdag`, qué **no** protege y cómo reportar vulnerabilidades.

> **Aviso de alcance:** `lexdag` es una herramienta técnica de control de versiones y trazabilidad documental. **No constituye asesoría legal** (*not legal advice*).

## 1. Modelo de amenazas y límites de confianza

### Integridad criptográfica (`Ed25519` y hashing canónico `v1`)
- **Qué sí protege:** las confirmaciones firmadas por autor desde el CLI (`lexdag commit --sign`) y por el servidor (`LEXDAG_SIGNING_KEY`, almacenada fuera de la base de datos) hacen el historial *tamper-evident* frente a corrupción o modificación directa en PostgreSQL. `lexdag verify` recomputa hashes y verifica firmas en el cliente.
- **Qué no protege:** una firma Ed25519 prueba **posesión de la clave privada**, no intención humana. Frente a un compromiso total del servidor de aplicación, solo las confirmaciones firmadas por clave de autor en el CLI conservan verificación independiente (el anclaje externo de `HEAD` queda fuera de v1).

### Control humano (*Human-in-the-Loop*, HITL)
- **Qué sí protege:** aprobar (`approve`) y fusionar (`merge`) son operaciones **exclusivas de la interfaz web** con sesión opaca verificada en base de datos y rol vivo. Los Personal Access Tokens con `kind=agent` tienen un techo duro en servidor que prohíbe `pr:review`, `pr:merge` y `admin` (responde `403 Forbidden` y registra el evento en `audit_logs`). Esto impide que un agente local con shell use un PAT o invoque el CLI para aprobar o fusionar cambios.
- **Qué no protege:** no protege contra un compromiso total del sistema operativo, el navegador activo o la sesión humana ya autenticada del usuario.

### Frontera de proxy Cloudflare Pages, CSRF y cabeceras de seguridad (`web/`)
- **Proxy *first-party* (`web/functions/api/[[path]].ts`):** la UI web en Cloudflare Pages reenvía `/api/*` hacia `lexdagd` mediante Pages Functions, preservando cookies `HttpOnly` *first-party* con timeout explícito (`504 GATEWAY_TIMEOUT` RFC 9457) y `X-Content-Type-Options: nosniff`.
- **Secreto de proxy (`X-LexDAG-Proxy-Secret`):** cuando está configurado, `lexdagd` exige el secreto compartido inyectado por el proxy para confiar en la cabecera `CF-Connecting-IP` en el *rate limiting* y evitar suplantación directa contra el origen.
- **Exclusión de `/mcp` en Pages:** el proxy web bloquea explícitamente cualquier solicitud hacia `/mcp` respondiendo `404` (el endpoint remoto `/mcp` solo se consume directamente contra `lexdagd` con `Authorization: Bearer <PAT kind=agent>`).
- **CSRF y cabeceras (`web/public/_headers`):** toda mutación autenticada por cookie exige la cabecera explícita `X-LexDAG-CSRF: 1` (además de `SameSite` y `Origin`), y el frontend declara `Content-Security-Policy` restrictiva (`default-src 'self'`, `frame-ancestors 'none'`) junto con `Strict-Transport-Security`.

### Aislamiento multi-tenant (PostgreSQL RLS)
- **Qué sí protege:** `organization_id` obligatorio en consultas y entidades, respaldado por PostgreSQL Row-Level Security (`FORCE ROW LEVEL SECURITY`) usando `SELECT set_config('app.org_id', $1, true)` + `NULLIF(current_setting('app.org_id', true), '')::uuid` y un rol de aplicación separado del rol de migraciones (sin `BYPASSRLS`).
- **Excepciones acotadas:** `outbox_jobs`, `server_keys` (claves públicas del servidor) y los lookups pre-tenant (`users` para login, `sessions` + `memberships(org_id, user_id)` y `personal_access_tokens` por hash) operan fuera de RLS con roles/consultas mínimos. El worker fija `app.org_id` al reclamar cada tarea.
- **Auditoría:** `audit_logs` revoca `UPDATE`/`DELETE` al rol de aplicación, tiene trigger de protección y encadena registros con `prev_hash` serializado por `organization_id` + firma Ed25519 (`key_id` en `server_keys`, clave privada `LEXDAG_SIGNING_KEY` fuera de la base de datos).

### IA aplicada y *indirect prompt injection*
- Todo texto contractual entregado al servidor MCP o a los modelos LLM se delimita explícitamente como **dato no confiable**.
- El servidor valida contra los candidatos reales que cada `clause_id` y extracto reportado por el LLM exista antes de persistir hallazgos.
- La ausencia de hallazgos `critical` **no** garantiza ausencia de contradicciones jurídicas.

## 2. Privacidad y datos personales (Ley 1581)

- Los identificadores `author_id` en el historial inmutable son UUID opacos; eliminar un usuario pseudonimiza su fila en `users` sin romper hashes históricos.
- **No subir datos personales (PII)** dentro del cuerpo de las cláusulas ni en los mensajes de commit: al formar parte de la cadena de hashes inmutables, no admiten supresión física sin invalidar la integridad del grafo.
- El entorno demostrativo opera únicamente con plantillas abiertas CC BY 4.0 adaptadas; no se envían contratos confidenciales reales a proveedores de IA de capa gratuita.
- Nunca se registran contraseñas, tokens, cookies de sesión, claves privadas ni contenido contractual sensible en logs o telemetría.

## 3. Reporte de vulnerabilidades

Si encuentras una vulnerabilidad de seguridad, **no abras un issue público**. En su lugar, utiliza la función *Report a vulnerability* (Security Advisories) del repositorio en GitHub describiendo los pasos de reproducción y el impacto estimado.
