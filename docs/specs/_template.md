# SPEC-NN — <Título de la capacidad>

| Campo | Valor |
| --- | --- |
| Estado | Borrador |
| Etapa | N — <Hito y nombre> |
| Tareas | ENG-xxx, ENG-yyy |
| Referencias | `.agents/CONTEXT.md` §a · `docs/ARQUITECTURA.md` §b · `ADR-000X` |
| Aprobada por / fecha | — |

## 1. Contexto y objetivo

Qué problema resuelve esta capacidad, para quién y por qué en esta etapa. Enlazar documentos superiores sin copiarlos.

## 2. Alcance

- **Incluye:**
  - …
- **No incluye (y dónde se cubre):**
  - … → `SPEC-XX` / `.agents/CONTEXT.md` §2.4.

## 3. Requisitos funcionales

**RF-1 — <Título del comportamiento>.**

- **Dado** <estado inicial concreto>
  **Cuando** <acción>
  **Entonces** <resultado observable verificable>.

## 4. Reglas de negocio

Invariantes que cruzan varios `RF` (límites, formatos, máquinas de estado o idempotencia).

## 5. Contrato de API / Interfaces

Endpoints HTTP, comandos CLI o firmas públicas Go con entradas, salidas y códigos de error estables (`UPPER_SNAKE_CASE`).

## 6. Modelo de datos

Tablas, columnas, índices, restricciones, RLS y migraciones nuevas o modificadas (o `"No aplica — <motivo>"`).

## 7. Interfaz

Pantallas, comandos o salida de usuario con sus estados y accesibilidad (o `"No aplica — <motivo>"`).

## 8. Seguridad y privacidad

Autorización, aislamiento, datos sensibles/PII, logs prohibidos y auditoría.

## 9. Pruebas

Cada `RF-n` debe citarse individualmente por su número (sin rangos).

| RF | Nivel | Nombre de la prueba |
| -- | ----- | ------------------- |
| RF-1 | Unitaria / Integración / E2E / CLI | `RF-1: <comportamiento verificable>` |

## 10. Fuera de alcance y decisiones diferidas

Exclusiones deliberadas y su destino.

## 11. Preguntas abiertas

| # | Pregunta | Propuesta vigente | Responsable | Fecha límite | Bloquea |
| - | -------- | ----------------- | ----------- | ------------ | ------- |

*(Si no hay preguntas abiertas: "Ninguna a la fecha de esta versión.")*

## 12. Registro de cambios

| Fecha | Cambio | Motivo |
| ----- | ------ | ------ |
| AAAA-MM-DD | Creación del borrador | Tarea `SPEC-NN` del taskboard |
