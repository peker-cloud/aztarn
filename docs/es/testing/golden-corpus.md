---
title: Corpus golden
section: 11
status: complete
source_sha256: 6f5d769b3d02c2f45b5ef6f0f997ff6a5dd0bbe5231da4e8b87549f00e579787
---

# Corpus golden

El corpus golden es la referencia para el ensamblado de llamadas, el orden, la correlación, las métricas de calidad y los hallazgos. Cada caso es una captura pequeña más el resultado esperado de cada etapa. Toda falla detectada en campo se convierte en un caso golden antes de corregirla.

## Estructura de un caso

```text
testdata/golden/<case-id>/
├── case.yaml
├── capture.pcapng
├── README.md
└── expected/
    ├── packets.yaml
    ├── assembly.yaml
    └── findings.standard.yaml
```

`case.yaml` describe el caso:

```yaml
id: basic-call
description: One answered INVITE dialog over UDP between two documentation addresses.
tags: []
origin: synthetic
requirements: [012/FR-002]
profiles: []
reviewed: false
reviewed_by: ""
```

- `origin` es `synthetic`, `lab` o `field-anonymized`. Las capturas de campo deben anonimizarse primero (consulte [Anonimización de capturas](anonymization.md)); su `capture.pcapng` lleva el comentario `anonymized by aztarn`.
- La captura ocupa como máximo 2 MB, sin comprimir.
- `requirements` enumera los requisitos que verifica el caso.
- `reviewed_by` es un rol o un alias, nunca una dirección de correo.

Los archivos esperados son YAML canónico: claves en un orden fijo, tiempos en microsegundos enteros relativos al primer paquete, porcentajes con tres decimales. Al regenerarlos, el diff queda vacío si nada cambió.

## Cómo agregar un caso

1. Cree el directorio con `case.yaml` y `capture.pcapng`.
2. Ejecute todas las etapas y escriba los archivos esperados:

```bash
make golden-add CASE=testdata/golden/two-node-skew-40ms
```

3. Lea cada archivo de `expected/`. Es el resultado que el código debe seguir produciendo.
4. Fije `reviewed: true` y `reviewed_by` en `case.yaml`.

`make golden-add` valida primero el caso y termina con el código 1, sin escribir nada, cuando falta `case.yaml`, la captura supera los 2 MB, una captura de campo no está anonimizada o un requisito no existe. Siempre fija `reviewed: false`, porque los archivos esperados nuevos necesitan que una persona los lea.

## Cómo ejecutar el corpus

```bash
make test-golden
make test-golden RUN=TestGolden/basic-call/packets
```

Una diferencia muestra el resultado esperado y el obtenido uno al lado del otro y, para los flujos de llamada, un diagrama ASCII de ambos. Un caso sin revisar falla, y `make check` (verificación `golden`) enumera los casos sin revisar o mal formados.
