# lexdag

Lenguaje ubicuo del dominio de control de versiones verificable y gobernanza de documentos contractuales y de compliance. Este glosario describe conceptos de negocio puros, sin detalles de implementación.

## Estructura documental

**Repositorio Contractual**:
Conjunto versionado de documentos legales y de compliance que evolucionan de forma atómica bajo una misma historia y reglas compartidas.
_Avoid_: Proyecto, carpeta, espacio de trabajo

**Documento Canónico**:
Archivo contractual estructurado que combina metadatos de portada, un preámbulo opcional y una jerarquía ordenada de cláusulas identificadas explícitamente.
_Avoid_: Contrato crudo, archivo Word, plantilla plana

**Cláusula**:
Unidad mínima con identidad propia dentro de un documento contractual, compuesta por un encabezado y su texto propio sin incluir el contenido de sus subcláusulas hijas.
_Avoid_: Párrafo, línea, sección suelta

**Preámbulo**:
Texto introductorio opcional que aparece antes de la primera cláusula de un documento canónico y posee integridad verificable independiente.
_Avoid_: Encabezado, portada, nota libre

**Término de Portada**:
Variable estructurada con valor numérico y unidad explícita declarada en la cabecera de un documento canónico para permitir comparaciones verificables.
_Avoid_: Campo libre, constante mágica, variable de texto

**Regla Interdocumento**:
Invariante comparativa declarada entre términos de portada de dos documentos hermanos dentro de un mismo repositorio contractual.
_Avoid_: Validación informal, checklist manual

**Referencia Cruzada**:
Enlace interno desde el texto de una cláusula hacia otra cláusula identificada dentro del mismo documento contractual.
_Avoid_: Mención textual, cita externa

## Historial y cambios

**Confirmación (Commit)**:
Instantánea inmutable del árbol completo de un repositorio contractual vinculada a sus confirmaciones padre y verificable por integridad.
_Avoid_: Guardado, versión temporal, snapshot suelto

**Rama**:
Puntero móvil con nombre que identifica la última confirmación aceptada de una línea de evolución de un repositorio contractual.
_Avoid_: Copia, carpeta paralela

**Propuesta de Cambio (Pull Request)**:
Solicitud formal para fusionar los cambios de una rama origen hacia la rama principal, sujeta a revisión humana y compuertas de fusión.
_Avoid_: Ticket, correo de revisión, borrador suelto

**Evidencia Trazable**:
Respaldo verificable (cláusula interna, documento adjunto o fuente externa con copia verificable) que sustenta un cambio relevante.
_Avoid_: Comentario informal, justificación verbal

**Cita**:
Vínculo formal entre un cambio específico dentro de una propuesta de cambio y una evidencia trazable que lo respalda ante la compuerta de fusión.
_Avoid_: Nota al pie, referencia suelta

**Compuerta de Fusión (Merge Gate)**:
Conjunto de condiciones obligatorias y cerradas por defecto (citas con evidencia trazable, aprobación humana, ausencia de conflictos y verificaciones resueltas sin hallazgos críticos) que debe cumplirse antes de actualizar la rama principal.
_Avoid_: Validación opcional, permiso rápido

**Verificación (Check)**:
Evaluación determinística o asistida ejecutada sobre el árbol resultante de fusionar una propuesta de cambio contra la rama principal para detectar referencias rotas, violaciones de reglas interdocumento o contradicciones.
_Avoid_: Prueba suelta, revisión manual

**Hallazgo**:
Resultado estructurado producido por una verificación que señala una violación de regla o una posible contradicción con severidad definida.
_Avoid_: Alerta genérica, comentario libre

**Contradicción**:
Inconsistencia verificable entre dos cláusulas o términos de portada dentro del árbol resultante de fusionar un cambio contra la rama principal.
_Avoid_: Error de estilo, sugerencia editorial

## Gobernanza y actores

**Organización**:
Frontera lógica de aislamiento que agrupa repositorios contractuales, miembros, claves y registros de auditoría independientes.
_Avoid_: Cuenta, cliente, equipo

**Aprobador**:
Persona autorizada dentro de una organización para revisar y aprobar una propuesta de cambio y habilitar su fusión desde la interfaz web.
_Avoid_: Agente, editor, bot

**Agente**:
Cliente automatizado que consulta el repositorio contractual y redacta propuestas de cambio con permisos limitados, sin capacidad de aprobar ni fusionar cambios.
_Avoid_: Usuario humano, administrador
