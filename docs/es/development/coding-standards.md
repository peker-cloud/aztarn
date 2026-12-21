---
title: Normas de código
section: 12
status: complete
source_sha256: 778ca95be7aa7f98614be18e18ff0363122b1ee73c441098168dcf4a2a0ab2ff
---

# Normas de código

`make check` hace cumplir la mayoría de estas reglas; ejecútelo, junto con `make test`, antes de cada pull request.

## Código

- Go, formateado con gofumpt, sin observaciones de `go vet` ni de staticcheck.
- Un único binario estático, `CGO_ENABLED=0`. Una dependencia nueva necesita una licencia aceptada (consulte [Licencia](licensing.md)) y la menor cantidad posible de módulos transitivos.
- Cada archivo fuente comienza con su cabecera SPDX:

```go
// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later
```

- Todo está acotado: colas, búferes, mapas, mensajes y búsquedas tienen un límite configurado y un contador de lo descartado.
- El código obtiene la hora de `internal/clock`, nunca directamente de `time.Now` donde las pruebas necesitan controlarla.
- Los errores que llegan a los usuarios llevan un código estable de `internal/errcode` (cada especificación tiene su bloque de códigos `AZ-NNNN`) y un mensaje del catálogo en ambos idiomas.
- Los registros, los identificadores y las respuestas de la API están en inglés; el texto para los usuarios pasa por los catálogos (consulte [Traducciones y catálogos](translations.md)).
- La redacción informa mediciones, hallazgos y umbrales, tal como los define `docs/speckit/terminology.md`.

## Pruebas

- Cada cambio incluye pruebas; cada prueba indica los requisitos que verifica con una línea `// Requirements:`.
- Las pruebas no duermen: use el reloj simulado.
- Los analizadores de entrada de red tienen un objetivo de fuzzing.
- Los ejemplos y los datos de prueba usan example.com, example.org y example.net, los rangos de direcciones de documentación (192.0.2.0/24, 198.51.100.0/24, 203.0.113.0/24, 2001:db8::/32) y números ficticios. Nunca nombran empresas, clientes, proveedores ni entornos privados, y nunca contienen datos de contacto personales.
