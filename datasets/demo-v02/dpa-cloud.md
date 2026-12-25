---
doc_key: dpa-cloud
title: Anexo de Procesamiento de Datos (DPA) — Demostrativo
doc_type: dpa
terms:
  data_retention:
    value: "5"
    unit: years
  breach_notification:
    value: "72"
    unit: hours
  subprocessor_notice:
    value: "30"
    unit: days
---
Adaptación demostrativa de Common Paper Data Processing Agreement v1.0 (CC BY 4.0) para pruebas técnicas de `lexdag`. No constituye asesoría legal.

## 1. Objeto y alcance {#objeto-y-alcance}

Este Anexo regula el tratamiento técnico de datos personales por cuenta del Cliente conforme a las instrucciones documentadas y a las [Medidas de seguridad](#medidas-de-seguridad).

## 2. Medidas de seguridad {#medidas-de-seguridad}

El Proveedor mantendrá controles técnicos y organizativos adecuados, cifrado en tránsito y en reposo, aislamiento lógico por organización y registro inmutable de auditoría.

## 3. Notificación de incidentes {#notificacion-de-incidentes}

Ante un incidente de seguridad confirmado que afecte datos del Cliente, el Proveedor notificará sin demora indebida dentro del plazo definido en `breach_notification`.

## 4. Subencargados {#subencargados}

El Proveedor publicará la lista vigente de subencargados y notificará cualquier incorporación con el aviso previo fijado en `subprocessor_notice`.

## 5. Conservación y supresión {#conservacion-y-supresion}

Al término del contrato, los registros obligatorios se conservarán por el plazo indicado en `data_retention` y posteriormente serán eliminados o anonimizados de manera verificable.
