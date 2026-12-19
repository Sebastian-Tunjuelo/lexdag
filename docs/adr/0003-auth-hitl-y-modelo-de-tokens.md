---
status: proposed
date: 2026-12-19
---

# ADR-0003: Autenticación, sesiones opacas, HITL real y protección CSRF

La amenaza principal de `lexdag` es un agente local con shell que intenta aprobar o fusionar un Pull Request usando credenciales humanas. Decidimos eliminar `approve` y `merge` del CLI (exclusivos de la interfaz web), sustituir JWT por sesiones opacas hasheadas en base de datos y aplicar un techo duro en servidor para PATs `kind=agent`.

## Decisiones clave

- **HITL real:** `approve` y `merge` solo existen en la UI web autenticada con sesión humana opaca (incluida como UI mínima de gobernanza al cierre de `v0.2` en `SPEC-12` para operar `v0.2` y `v0.3` de extremo a extremo). Un agente local que lea el keychain del SO o ejecute el CLI no dispone de comandos ni tokens válidos para aprobar o fusionar.
- **Sesiones opacas en lugar de JWT y multi-organización:** como `lexdagd` ya consulta la base de datos para validar el **rol vivo** en cada acción sensible, una sesión opaca (token aleatorio de alta entropía hasheado en BD) simplifica el diseño y permite revocación inmediata. Las sesiones son a nivel de usuario y validan membresía en `memberships(org_id, user_id)` contra `{orgId}` de la ruta; los PATs quedan acotados a una única `organization_id` verificada contra `{orgId}`.
- **Login local y demo reproducible:** contraseñas con `Argon2id` protegido por semáforo de concurrencia (límite de 512 MB RAM en Render Free), cuentas demo sembradas (`editor` y `approver`) e invitaciones (detalle en `P-1`, cerrado en `SPEC-06`).
- **PATs tipados y RBAC:** `kind=personal|agent` con permisos efectivos = `rol_vivo_en_BD ∩ scopes_del_token`. `kind=agent` nunca recibe `pr:review`, `pr:merge` ni `admin` (`403 Forbidden` + evento en `audit_logs`).
- **Protección web (CSRF y proxy):** cookies `first-party` vía Cloudflare Pages Functions (`/api/*`), `SameSite=Lax` + validación de `Origin`/header propio compatible con el proxy, y rate limit usando `CF-Connecting-IP` cuando se valida el secreto compartido de proxy (más rate limit por `token_id`/`user_id` y header confiable del balanceador de Render para tráfico directo CLI/MCP).

## Opciones consideradas

- **Mantener `approve`/`merge` en el CLI con *device flow*:** descartado por añadir complejidad de flujo cuando la revisión y fusión en UI web cierra el vector directamente.
- **JWT con expiración corta:** descartado porque no evita la consulta a BD para el rol vivo y complica la revocación.
- **Solo GitHub OAuth:** pospuesto como opción futura; el login local/seed mantiene reproducibles `docker compose` y CI offline.

## Consecuencias

- La experiencia CLI cubre todo el flujo de autoría (`auth`, `repo`, `branch`, `commit --sign`, `blame`, `evidence`, `pr create|list|view|diff|sync`, `verify`, más `search` en `v0.3`), mientras que la decisión final humana vive exclusivamente en la web.
- El límite de confianza es honesto: no protege contra un compromiso total del navegador activo ni del sistema operativo del revisor.
- Este ADR pasa de `proposed` a `accepted` al cerrar el hito `v0.2` (`SPEC-12`).
