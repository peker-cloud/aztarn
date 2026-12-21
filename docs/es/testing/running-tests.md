---
title: Cómo ejecutar las pruebas
section: 11
status: complete
source_sha256: 8da39f1dafb6668e02ad709956c1472dc199c37a1b438510f8015079cc3710e0
---

# Cómo ejecutar las pruebas

Todas las pruebas se ejecutan sin conexión en un solo equipo. No hay CI: el mantenedor y quienes contribuyen ejecutan los mismos comandos antes de integrar un cambio.

## Baterías

Las pruebas se dividen en baterías mediante etiquetas de compilación de Go. `make test` ejecuta todas las baterías sin conexión e imprime un único resumen.

| Batería | Qué cubre | Requiere |
|---|---|---|
| `unit` | Lógica pura, analizadores, generadores | Solo Go |
| `golden` | El corpus golden a través de cada etapa registrada | Solo Go |
| `storage` | Consultas y migraciones en SQLite y PostgreSQL | PostgreSQL para la mitad |
| `integration` | Procesos y sockets reales dentro de un espacio de nombres de red | Espacios de nombres de usuario de Linux |
| `e2e` | La interfaz web en un navegador sin interfaz gráfica | Chromium |
| `security` | Entradas hostiles, permisos y cabeceras | Lo mismo que `integration` |

Consulte [Requisitos previos](prerequisites.md) para saber cómo disponer de PostgreSQL, Chromium y los espacios de nombres, y ejecute `make doctor` para ver qué tiene este equipo.

## Comandos

```bash
make test
make test-unit
make test-golden RUN=TestGolden/basic-call
make test-race
SUITES=unit,golden make test
STRICT=1 make test
```

- `make test-<batería>` ejecuta una sola batería; `RUN` se pasa a `go test -run`.
- `SUITES` elige un subconjunto separado por comas.
- `make test-race` ejecuta la batería unitaria con el detector de carreras.
- Una batería a la que le falta un requisito se informa como **SKIPPED** con el motivo, nunca como aprobada. Con `STRICT=1`, una batería omitida, o una prueba omitida dentro de una batería, hace que la ejecución termine con el código 2. Las publicaciones usan `STRICT=1`.

## Códigos de salida

| Código | Significado |
|---|---|
| `0` | Todas las baterías elegidas pasaron |
| `1` | Falló una prueba |
| `2` | Se omitió una batería o una prueba con `STRICT=1` |

## Anotaciones de requisitos

Cada prueba indica en su comentario de documentación los requisitos que verifica:

```go
// Requirements: 012/FR-003
func TestZeroSurvivorsOnFixture(t *testing.T) {
```

`make test` cuenta las pruebas por requisito, y `make check` (verificación `reqcov`) falla cuando un requisito de una especificación en implementación no tiene ninguna prueba. Consulte [Cómo leer los informes](reports.md).

## El tiempo en las pruebas

Las pruebas nunca duermen. El código recibe un reloj de `internal/clock`, y las pruebas usan su reloj simulado y avanzan el tiempo con `Advance`. `make check` (verificación `sleeps`) falla ante un `time.Sleep` en un archivo de pruebas, salvo que la línea lleve `//aztarn:allow-sleep <motivo>`.
