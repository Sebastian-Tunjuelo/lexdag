---
status: proposed
date: 2026-12-25
---

# ADR-0005: Outbox transaccional en PostgreSQL y worker pool sin polling en reposo

En `lexdagd`, las verificaciones asíncronas sobre Propuestas de Cambio (como la detección híbrida de contradicciones RAG en `SPEC-14`) no pueden ejecutarse dentro de la petición HTTP ni acoplarse a una cola externa que rompa el presupuesto free-tier (Render Free 512 MB + Neon Free con escalado a cero). Decidimos usar una tabla `outbox_jobs` en el mismo PostgreSQL transaccional, operada por un rol dedicado de privilegio mínimo (`lexdag_worker`) y un worker pool en proceso impulsado por eventos (`notifyCh` + drenado al arranque + despertar diferido en memoria con `time.AfterFunc`), sin ningún *ticker* ni consulta periódica en reposo.

## Decisiones clave

- **Outbox transaccional atómico:** `pr.Service` inserta o reencola el trabajo en `outbox_jobs` dentro de la misma transacción SQL (`WithTenantTx`) en que persiste el PR y marca `pr_checks(rag_contradictions)` en estado `pending` (*fail-closed* en Compuerta 4). La notificación `notifyCh` ocurre estrictamente **después** de confirmar la transacción para evitar lecturas prematuras antes de visibilidad MVCC.
- **Rol mínimo `lexdag_worker` y excepción RLS acotada (`ADR-0004`):** `outbox_jobs` permanece fuera de RLS para permitir `SELECT ... FOR UPDATE SKIP LOCKED` entre organizaciones. El pool del worker conecta con `lexdag_worker` (`NOSUPERUSER`, `NOBYPASSRLS`), que solo tiene `SELECT, UPDATE` sobre `outbox_jobs` (sin `INSERT` ni `DELETE`), permisos de lectura estrictamente sobre `repositories`, `branches`, `commits`, `commit_documents` y `pull_requests`, escritura en `pr_checks` y `audit_logs` (append-only, `actor_type = 'system'`) mediante políticas `FORCE ROW LEVEL SECURITY` dedicadas `TO lexdag_worker` y `SELECT set_config('app.org_id', $1, true)`, y cero acceso a credenciales, identidad o revisiones HITL (`users`, `sessions`, `personal_access_tokens`, `invitations`, `user_keys`, `evidence_items`, `pr_citations`, `pr_reviews`).
- **Cero consultas en reposo para Neon Free:** prohibido cualquier `time.NewTicker` o polling periódico contra la base de datos. El worker drena trabajos al arrancar (`Run`), al recibir señal en `notifyCh`, y programa a lo sumo **un** temporizador en memoria (`time.AfterFunc`) únicamente cuando existen trabajos con `run_after` futuro (backoff) o leases activos cuyo vencimiento requiere vigilancia; si la cola está vacía, no hay temporizadores activos ni tráfico hacia Neon. Si Render Free escala a cero durante un backoff en memoria, el reintento se recoge automáticamente en el drenado del siguiente arranque o de inmediato mediante `POST .../prs/{prId}/checks/retry`.
- **Fencing simple monotónico y atómico:** cada reclamo incrementa `attempt_count` y fija `(locked_by, lease_expires_at)` (lease por defecto `2m`). El cómputo pesado del handler ocurre fuera de transacción; al confirmar el resultado (`completed`), reprogramar (`pending`) o enviar a `dead_letter`, la sentencia `UPDATE outbox_jobs ... WHERE id = $1 AND status = 'processing' AND attempt_count = $expected AND locked_by = $worker_id` se ejecuta **dentro de la misma transacción tenant** que escribe `pr_checks` (clave `UNIQUE`). Si un worker lento perdió el lease, el `UPDATE` afecta `0` filas y toda la transacción hace rollback sin sobrescribir resultados más recientes.
- **Tolerancia a fallos, `dead_letter` y `SIGTERM`:** reintentos con backoff exponencial acotado hasta `max_attempts = 5`; al agotar intentos (incluyendo un barrido ligero de intentos finales cuyo worker cayó por `SIGKILL`/OOM) o recibir un error permanente, el trabajo pasa a `dead_letter`, el check asociado pasa a `error` (*fail-closed*) y se registra `outbox.job_dead_lettered` en `audit_logs`. En `SIGTERM`, el worker cancela el temporizador y el contexto de handlers activos y libera de inmediato los leases propios (`attempt_count < max_attempts` → `pending` con `run_after = now`, sin decrementar `attempt_count`; si ya agotó `max_attempts` → `dead_letter`).

## Opciones consideradas

- **Polling periódico (`time.NewTicker` cada 1–5 s):** descartado porque impide el escalado a cero de Neon Free y consume cuota de horas activas sin tráfico real.
- **`LISTEN`/`NOTIFY` de PostgreSQL:** descartado como mecanismo principal porque no atraviesa de forma fiable el *transaction pooling* de PgBouncer en Neon Free y exige mantener conexiones abiertas indefinidamente.
- **Broker externo (Redis/BullMQ, NATS, RabbitMQ, SQS):** descartado por romper el principio *zero-extra-infra* del free-tier y perder la atomicidad transaccional directa con `pull_requests` y `pr_checks`.
- **Reutilizar el rol `lexdag_app` para el worker:** descartado porque expondría tablas sensibles de identidad/autenticación y permitiría mutaciones innecesarias desde el plano asíncrono.
- **Decrementar `attempt_count` en `SIGTERM`:** descartado porque rompe la monotonicidad estricta del token de fencing y abre una ventana teórica de colisión ABA si un handler tardase en abandonar una goroutine.

## Consecuencias

- El despliegue requiere configurar `LEXDAG_WORKER_DSN` con el rol `lexdag_worker` (validado al arranque sin `SUPERUSER` ni `BYPASSRLS`) y una piscina acotada (`MaxConns = 4`, `MinConns = 0`, `MaxConnIdleTime < 5m`, compatible con `QueryExecModeSimpleProtocol`).
- En Render Free con escalado a cero, un reintento programado en backoff puede demorarse hasta la siguiente petición que despierte la instancia o hasta que el usuario dispare `POST .../checks/retry`; la Compuerta 4 permanece *fail-closed* durante todo ese intervalo.
- `SPEC-13` entrega el bus resiliente completo y un `RAGAnalyzer` intercambiable (con `NoopRAGAnalyzer` por defecto); `SPEC-14` solo conectará la implementación real de RAG híbrido + LLM sin tocar el esquema ni el protocolo de la cola.
- Este ADR pasa de `proposed` a `accepted` al cerrar el hito `v0.3` (`SPEC-16`).
