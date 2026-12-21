---
title: Cómo leer los informes
section: 11
status: complete
source_sha256: f61dea7a5b4ae1c9df7182de45f930a2abad14438ff694ba6824078cbe12eff2
---

# Cómo leer los informes

Cada comando escribe sus resultados en `build/`, que git ignora.

## Informe de pruebas

`make test` imprime un resumen y escribe `build/test-report.json`:

```text
SUITE         RESULT    PASS  FAIL  SKIP  TIME
unit          passed     812     0     0  41.2s
golden        passed      64     0     0   8.9s
storage       SKIPPED      -     -     -   no PostgreSQL (see docs/en/testing/prerequisites.md)

REQUIREMENTS  covered 58  failing 0  uncovered (enforced) 0  pending 187
GOLDEN        passed 64  failed 0  pending 12  unreviewed 0
seed 1734567890
```

- Una batería **SKIPPED** no se ejecutó; su motivo indica qué falta.
- **covered**: un requisito con al menos una prueba, todas aprobadas. **failing**: falló una de sus pruebas. **uncovered (enforced)**: un requisito de una especificación en implementación sin ninguna prueba; `make check` falla por esto. **pending**: un requisito de una especificación que todavía no se construyó.
- Las etapas golden **pending** esperan una funcionalidad que todavía no se construyó; los casos **unreviewed** necesitan que una persona lea sus archivos esperados.
- `seed` es la semilla que mezcló el orden de las pruebas. Ejecute `go run ./tools/testrun -seed 1734567890` para repetir ese orden.

La salida `go test -json` sin procesar de cada batería está en `build/test/<suite>.jsonl`.

## Informe de benchmarks

`make bench` escribe `build/bench/report.json` y `build/bench/report.md`. La tabla Markdown se lee así:

```text
| Budget    | Threshold | Measured              | Result                  | Previous | Change |
| agent.cpu | < 1       | 0.62 percent_of_core  | pass regression (+12.7%) | 0.55     | +12.7% |
```

- **Result** es `pass` o `fail` respecto del presupuesto, o `info` para los presupuestos informativos y los benchmarks micro.
- **Previous** y **Change** comparan con la línea de base; `regression` marca un cambio significativo por encima de `BENCH_REGRESSION`.
- Los presupuestos que todavía no mide ningún benchmark figuran como todavía no medidos.

Las copias de publicación del informe de benchmarks se guardan en `bench/reports/` y son la línea de base de las ejecuciones posteriores.

## Informes de verificación

`make check` imprime una línea por verificación y escribe el detalle de cada una en `build/check/<verificación>.txt`.
