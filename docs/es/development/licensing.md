---
title: Licencia
section: 12
status: complete
source_sha256: 914fd88e441daf428b4d1d9c02fe41dbf4057bb478e9346262420d47b0467385
---

# Licencia

Aztarn es software libre bajo la Licencia Pública General Affero de GNU, versión 3 o posterior (`AGPL-3.0-or-later`). El texto completo está en `LICENSE`.

## Qué pide la licencia a quienes lo operan y a las bifurcaciones

- Puede ejecutar, estudiar, modificar y compartir Aztarn.
- Si lo distribuye, con o sin cambios, entrega a quienes lo reciben su código fuente bajo la misma licencia.
- Si ejecuta una versión **modificada** a la que los usuarios acceden por red, la sección 13 le pide ofrecer a esos usuarios el código fuente de la versión que ejecuta. Aztarn lo facilita: la interfaz web, la API y `aztarn version` muestran un enlace al código fuente tomado de la clave de configuración `server.source_url`. Apúntelo al código fuente de su versión.
- Ejecutar una versión publicada sin cambios no requiere nada más: el enlace por defecto apunta al código fuente oficial de esa versión.

## Cabeceras

Cada archivo fuente comienza con:

```text
SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
SPDX-License-Identifier: AGPL-3.0-or-later
```

en la sintaxis de comentarios de su lenguaje.

## Licencias de las dependencias

Una dependencia debe ser compatible con AGPL-3.0:

| Aceptadas | No aceptadas |
|---|---|
| MIT, BSD, ISC, Apache-2.0, zlib, 0BSD, MPL-2.0, LGPL-3.0, GPL-3.0, AGPL-3.0 | GPL-2.0-only, licencias de código disponible y no comerciales (SSPL, BUSL, Elastic License, Commons Clause) |

`tools/check/licenses.yaml` enumera la licencia de cada módulo de la lista de compilación. Lea el archivo de licencia del módulo y agréguelo allí en el mismo commit que agrega el módulo; `make check` (verificación `licenses`) falla ante un módulo ausente de la lista o con una licencia fuera del conjunto aceptado.
