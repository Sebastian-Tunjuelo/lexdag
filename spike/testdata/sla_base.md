---
doc_key: sla-cloud
title: Acuerdo de Nivel de Servicio (SLA) — Demostrativo
doc_type: sla
terms:
  uptime_sla_pct:
    value: "99.9"
    unit: percent
  credit_claim_window:
    value: "30"
    unit: days
---
Este acuerdo demostrativo adapta patrones de Bonterms Service Level Agreement v1.0 (CC BY 4.0) y Common Paper CSA v1.0 (CC BY 4.0) para pruebas técnicas de `lexdag`. No constituye asesoría legal.

## 1. Niveles de servicio {#niveles-servicio}

El Proveedor hará esfuerzos comercialmente razonables para mantener el Servicio en la Nube igual o por encima de la Disponibilidad Objetivo definida en la [Tabla de términos clave](#tabla-terminos-clave).

## 2. Monitoreo {#monitoreo}

A solicitud del Cliente, el Proveedor entregará reportes que midan el Porcentaje de Disponibilidad Mensual frente a la Disponibilidad Objetivo.

```yaml
# Ejemplo de configuración de alertas (el numeral no es un encabezado)
alert_threshold_pct: 99.95
```

## 3. Créditos de servicio {#creditos-servicio}

Si se verifica un incumplimiento de la Disponibilidad Objetivo y el Cliente solicita el crédito dentro de los 30 días posteriores al cierre del mes, se aplicará el crédito correspondiente a la siguiente factura.

## 4. Limitación de responsabilidad {#limitacion-responsabilidad}

Sujeto a la legislación aplicable, la responsabilidad acumulada derivada de este SLA queda limitada a las remedios exclusivos aquí previstos.

### 4.1 Tope general {#tope-general}

El tope general de indemnización equivale a 12 meses de tarifas pagadas por el Cliente antes del incidente.

## 5. Fallas múltiples {#fallas-multiples}

Si ocurren Fallas Múltiples, el Cliente podrá terminar la Orden con aviso dentro de los 30 días siguientes y recibir el reembolso proporcional de las tarifas prepagadas no utilizadas.

## 6. Definiciones {#definiciones}

"Interrupción" significa una caída no planificada o afectación material del Servicio en la Nube, excluyendo mantenimiento programado, fuerza mayor y fallas de la red del Cliente.

## 7. Tabla de términos clave {#tabla-terminos-clave}

| Nivel | Disponibilidad Mensual | Crédito |
|---|---|---|
| Objetivo | 99.9% o superior | Ninguno |
| Nivel 1 | 99.00% - 99.89% | 5% de tarifas mensuales |
| Nivel 2 | 97.00% - 98.99% | 20% de tarifas mensuales |
| Nivel 3 | 95.00% - 96.99% | 35% de tarifas mensuales |
| Nivel 4 | < 95.00% | 50% de tarifas mensuales |
