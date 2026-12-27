---
doc_key: sla
title: Acuerdo de Nivel de Servicio (SLA) — Evaluación RAG
doc_type: sla
terms:
  uptime_sla_pct:
    value: "99.9"
    unit: percent
  sev1_response_hours:
    value: "2"
    unit: hours
  credit_claim_days:
    value: "30"
    unit: days
---
Adaptación sintética de Bonterms Service Level Agreement (CC BY 4.0) para la suite de evaluación comparativa RAG de `lexdag`. No constituye asesoría legal.

## 1. Disponibilidad mensual comprometida {#disponibilidad-mensual}

El proveedor se compromete a mantener una disponibilidad mensual del servicio en la nube igual o superior al 99.9 %, excluyendo ventanas de mantenimiento programado debidamente comunicadas según [Mantenimiento programado](#mantenimiento-programado) y eventos de fuerza mayor acreditables.

## 2. Tiempos de respuesta ante incidentes críticos {#respuesta-critica}

Para incidentes de severidad 1 que impidan totalmente el acceso productivo al servicio, el equipo técnico del proveedor emitirá una primera respuesta documentada y abrirá la sala de mitigación en un plazo máximo de 2 horas desde la apertura del ticket de soporte.

## 3. Créditos de servicio y reclamaciones {#creditos-servicio}

Si la disponibilidad mensual cae por debajo del umbral comprometido, el cliente tendrá derecho a créditos de servicio proporcionales aplicables a la siguiente factura. El cliente deberá presentar la solicitud de crédito por escrito dentro de los 30 días calendario posteriores al cierre del mes afectado.

## 4. Ventanas de mantenimiento programado {#mantenimiento-programado}

El proveedor podrá ejecutar tareas de mantenimiento preventivo que generen interrupciones temporales fuera del horario laboral principal. Toda ventana de mantenimiento programado se notificará al cliente con un aviso previo mínimo de 5 días hábiles detallando duración estimada y servicios impactados.

## 5. Informe técnico posterior al incidente {#informe-postmortem}

Tras la resolución de cualquier incidente de severidad 1 que cause indisponibilidad superior a 30 minutos, el proveedor entregará un informe técnico de causa raíz y acciones preventivas en un plazo máximo de 5 días hábiles contados desde el restablecimiento total del servicio.

## 6. Exclusiones del cálculo de disponibilidad {#exclusiones-sla}

No se contabilizarán como tiempo de inactividad las interrupciones ocasionadas por fallas de red del cliente, configuraciones erróneas realizadas por usuarios autorizados, uso fuera de los límites documentados o suspensiones preventivas por motivos de seguridad justificables.
