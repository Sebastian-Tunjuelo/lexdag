---
doc_key: sla-cloud
title: Acuerdo de Nivel de Servicio (SLA) — Demostrativo
doc_type: sla
terms:
  uptime_sla_pct:
    value: "99.9"
    unit: percent
  credit_claim_window:
    value: "45"
    unit: days
  notice_period:
    value: "30"
    unit: days
---
Este acuerdo demostrativo adapta patrones de Bonterms Service Level Agreement v1.0 (CC BY 4.0) para pruebas técnicas de `lexdag`. No constituye asesoría legal.

## 1. Niveles de servicio {#niveles-servicio}

El Proveedor hará esfuerzos comercialmente razonables para mantener el Servicio en la Nube igual o por encima de la Disponibilidad Objetivo definida en la [Tabla de términos clave](#tabla-terminos-clave).

## 2. Monitoreo {#monitoreo}

A solicitud del Cliente, el Proveedor entregará reportes mensuales que midan el Porcentaje de Disponibilidad Mensual frente a la Disponibilidad Objetivo, incluyendo resumen de incidentes mayores.

## 3. Créditos de servicio {#creditos-servicio}

Si se verifica un incumplimiento de la Disponibilidad Objetivo y el Cliente solicita el crédito dentro de los 45 días posteriores al cierre del mes, se aplicará el crédito correspondiente a la siguiente factura.

## 4. Fallas múltiples {#fallas-multiples}

Si ocurren Fallas Múltiples, el Cliente podrá terminar la Orden con aviso dentro del plazo indicado y recibir el reembolso proporcional de las tarifas prepagadas no utilizadas.

## 5. Tabla de términos clave {#tabla-terminos-clave}

| Nivel | Disponibilidad Mensual | Crédito |
| --- | --- | --- |
| Objetivo | 99.9% o superior | Ninguno |
| Nivel 1 | 99.00% - 99.89% | 10% de tarifas mensuales |
| Nivel 2 | 97.00% - 98.99% | 25% de tarifas mensuales |
| Nivel 3 | 95.00% - 96.99% | 35% de tarifas mensuales |
| Nivel 4 | < 95.00% | 50% de tarifas mensuales |
