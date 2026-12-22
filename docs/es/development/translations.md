---
title: Traducciones y catálogos
section: 12
status: complete
source_sha256: ff90f80a61c3ce7257d3b5e0ba2788b54d36802ef52b6b83b61a5a740839e70c
---

# Traducciones y catálogos

El inglés es el idioma de origen. El español es la primera traducción completa, y todo texto para los usuarios existe en ambos.

## Catálogos de mensajes

Todo texto que ve un usuario proviene de `internal/i18n/catalog/en.yaml` y `internal/i18n/catalog/es.yaml`:

```yaml
cli.anonymize.done: "Wrote %d packets to %s; %d identifiers replaced."
err.AZ-2120.message: "the IPv4 documentation pool is exhausted after %d addresses"
```

- Ambos catálogos tienen las mismas claves, con los mismos verbos de formato en el mismo orden.
- El código los lee con `Loc.T("clave", args...)` o `i18n.T("clave", args...)`.
- `make check` (verificación `translations`) falla cuando falta en un catálogo una clave usada en el código, o cuando los catálogos difieren.
- Los registros y las respuestas de la API quedan en inglés. Los códigos de error, métodos SIP, cabeceras, códigos de respuesta y nombres de métricas nunca se traducen.
- Los términos siguen `docs/speckit/terminology.md`, que da el término de referencia en español para cada uno.

## Documentación

`docs/en/` y `docs/es/` tienen las mismas páginas, encabezados y bloques de código. Los comandos y bloques de configuración son idénticos en ambos idiomas. Cada página en español registra el hash de la página en inglés que traduce:

```yaml
source_sha256: 4c1d0f7e9a2b
```

Cuando cambia la página en inglés, `make check` (verificación `docs`) falla hasta que se actualiza la página en español. Después de actualizarla, registre el hash nuevo:

```bash
make docs-translated PAGE=testing/fuzzing.md
```

Las páginas de referencia se generan a partir del código y los catálogos con `make docs-gen`; nunca las edite a mano.
