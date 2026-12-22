---
title: Benchmarks y hardware de referencia
section: 11
status: complete
source_sha256: 479ac51e8a46d4fabef5a01fe4071977d12c57fdc755df8d79443883e55be38d
---

# Benchmarks y hardware de referencia

Los presupuestos de recursos de la constitución son requisitos. `make bench` los mide y compara cada resultado con el presupuesto y con la versión anterior.

```bash
make bench
make bench-micro
make bench-system
make bench-micro BENCH_REGRESSION=5 BENCH_BASELINE=bench/reports/v0.3.0.json
```

## Presupuestos

`bench/budgets.yaml` tiene una entrada por cada presupuesto de la constitución, con el mismo valor. Una prueba unitaria falla cuando la constitución incorpora un presupuesto sin su entrada.

| Presupuesto | Umbral |
|---|---|
| `agent.cpu` | menos del 1% de un núcleo, 100 llamadas concurrentes |
| `agent.rss` | menos de 30 MiB de memoria residente |
| `agent.disk_writes` | 0 bytes |
| `agent.net_per_call` | como máximo 4096 bytes por segundo por llamada activa |
| `collector.sustain_drops` | 0 descartes con 5.000 llamadas concurrentes y 50 llamadas nuevas por segundo en 2 vCPU y 4 GB |
| `live.latency` | menos de 2000 ms desde la captura hasta el navegador |
| `call.open_p95` | menos de 200 ms en el p95 |
| `search.1d_p95` | menos de 500 ms en el p95 sobre un día de 2,4 millones de llamadas |
| `collector.idle_rss` | menos de 100 MiB en reposo |
| `storage.bytes_per_call` | se mide y documenta, nunca falla |

## Benchmarks micro y de sistema

- Los benchmarks **micro** son funciones `Benchmark` de Go sobre las rutas críticas (decodificación de paquetes, analizadores). Cada uno se ejecuta seis veces y se compara la mediana.
- Los benchmarks **de sistema** inician procesos reales con las tasas de tráfico del perfil y leen de `/proc` la CPU, la memoria máxima y las escrituras en disco durante una ventana estable. El colector se ejecuta dentro de un cgroup de 2 vCPU y 4 GB. Cada funcionalidad agrega los benchmarks de sistema de sus presupuestos; mientras tanto, el presupuesto figura como todavía no medido.

Un perfil puede nombrar sus propios benchmarks de sistema. El colector tiene dos, en Linux:

```bash
unshare -rn make bench-system BENCH_PROFILE=collector-sustain
unshare -rn make bench-system BENCH_PROFILE=collector-idle
```

- `collector-sustain` mantiene 5.000 llamadas simultáneas a 50 llamadas nuevas por segundo, enviadas por agentes sintéticos con el protocolo del agente, durante diez minutos. `AZTARN_BENCH_COLLECTOR_WINDOW_S` cambia el tiempo medido. La ejecución falla en lugar de informar un resultado cuando no se alcanzó la carga. Hasta que exista el almacenamiento, las llamadas cerradas van a memoria con una latencia de escritura simulada.
- `collector-idle` lee la memoria residente del colector tras 60 segundos sin entrada.

Sin un gestor de usuario de systemd, el colector se fija a 2 CPU y su pico de memoria se compara con el límite.

## Regresiones

La línea de base es el `bench/reports/vX.Y.Z.json` más reciente medido con el mismo perfil, o el informe indicado en `BENCH_BASELINE` (`none` desactiva la comparación). Un resultado es una regresión cuando supera la línea de base en más de `BENCH_REGRESSION` por ciento (10 por defecto) y la diferencia es estadísticamente significativa (prueba U de Mann-Whitney, 0,05). La regresión se informa aunque el presupuesto se cumpla.

| Código | Significado |
|---|---|
| `0` | Todos los presupuestos cumplidos, sin regresiones |
| `1` | No se cumplió un presupuesto |
| `3` | Presupuestos cumplidos, al menos una regresión |

## Hardware de referencia

Los presupuestos se miden en la clase descrita en `bench/profiles/reference.yaml`: x86-64, 4 núcleos físicos de una microarquitectura de 2020 o posterior a 2,5 GHz base o más, 16 GB de memoria, almacenamiento NVMe local, kernel Linux 6, gobernador de CPU `performance`, sin otra carga. Cada informe registra una huella corta del modelo de CPU, de modo que solo se comparan ejecuciones de la misma clase de equipo.
