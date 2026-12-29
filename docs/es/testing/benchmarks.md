---
title: Benchmarks y hardware de referencia
section: 11
status: complete
source_sha256: d2e33d7432bc54ceaa421106638d89c08081fe5d4f4c17931f18a97a58a5c7f0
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
| `storage.call_size` | como máximo 8192 bytes para una llamada típica, con índices |
| `storage.queue_fill` | cola de escritura por debajo del 10 % con 50 llamadas cerradas por segundo |
| `storage.write_rate` | como máximo 6 MB/s escritos por la base de datos con 50 llamadas cerradas por segundo |
| `search.wildcard_p95` | menos de 500 ms en el p95 para un número con comodín, sobre un día |
| `search.overrun` | una búsqueda termina como máximo 1000 ms después de su límite de tiempo |
| `api.open_p95` | menos de 200 ms en el p95 para abrir una llamada guardada por la API |
| `api.live_p95` | menos de 2000 ms en el p95 desde la captura hasta uno de 100 suscriptores |
| `deep.share` | búsquedas profundas como máximo 50% de un núcleo, en 10 segundos |
| `deep.search_p95` | búsquedas como máximo 25% más lentas en el p95 mientras trabaja una búsqueda profunda |
| `deep.drops` | 0 descartes mientras trabaja una búsqueda profunda |
| `ui.panels_cpu` | 20 paneles en vivo agregan como máximo 25 % de un núcleo |
| `ui.panels_rss` | 20 paneles en vivo agregan como máximo 64 MiB |
| `ui.panels_p95` | como máximo 2000 ms en el p95 desde la captura de una llamada nueva hasta un panel en vivo |
| `ui.panels_drops` | 0 descartes con 20 paneles en vivo |
| `ui.page_weight` | cada página por debajo de 300 KiB con sus estilos y scripts, comprimidos |
| `ui.live_first` | menos de 1000 ms desde abrir el panel en vivo hasta sus primeros datos |
| `ui.call_first` | menos de 1000 ms desde abrir una llamada de 5.000 mensajes hasta sus primeros mensajes |
| `ui.call_pause` | como máximo 100 ms entre dos imágenes al recorrer esa llamada |
| `analysis.close_mean` | menos de 1 ms de un núcleo en promedio para analizar una llamada cuando termina |
| `analysis.live_share` | analizar las llamadas en curso usa como máximo el 3 % de un núcleo con la carga sostenida |
| `quality.view_p95` | menos de 1000 ms en el p95 para 12 horas de 50 troncales, y 30 días de una troncal |
| `quality.size` | las estadísticas de un día ocupan menos del 5 % del espacio de sus llamadas |
| `quality.tenants_size` | las estadísticas de 20 tenants agregan menos del 5 % de ese espacio |
| `correlation.store_added` | un lote de llamadas se escribe como máximo en 10 ms más con correlación, con 50 llamadas nuevas por segundo |
| `correlation.link_delay` | un vínculo se avisa como máximo 5000 ms después del segundo leg |
| `correlation.open_p95` | menos de 500 ms en el p95 para abrir una llamada completa de 4 legs y 200 mensajes |
| `correlation.similarity_cpu` | la similitud usa como máximo el 5 % de un núcleo con 50 llamadas nuevas por segundo a través de un host |
| `access.decision_mean` | una consulta pequeña tarda menos de 5 ms en promedio con 2.000 cuentas, incluida la decisión de acceso |
| `access.search_p95` | menos de 500 ms en el p95 para las búsquedas de alguien limitado a un tenant |
| `access.audit_search` | el mayor registro de accesos de los valores predeterminados se recorre en menos de 10.000 ms |
| `access.sign_in_drops` | no se descarta nada mientras 50 personas inician sesión a la vez con la carga sostenida |
| `access.sign_in_live` | mientras tanto, latencia en vivo menor de 2000 ms en el p99 |
| `alerts.evaluation_p95` | una evaluación de 100 reglas sobre 200 troncales tarda menos de 50 ms en el p95 |
| `alerts.cpu` | esas reglas agregan menos del 2 % de un núcleo con 50 llamadas por segundo |
| `alerts.idle_cpu` | sin reglas, las alertas no agregan nada más allá del error de la medición (0,1 %) |
| `alerts.metrics_cpu`, `alerts.metrics_memory` | las métricas de 200 troncales y 50 nodos ocupan menos del 0,5 % de un núcleo y 16 MiB |

Los resultados de las últimas mediciones, con el tamaño de sus datos, están en [Planificación de capacidad](../operations/capacity.md). La búsqueda sobre 30 días de 2,4 millones de llamadas, y las búsquedas profundas junto a 5.000 llamadas simultáneas, esperan al hardware de referencia.

## Benchmarks micro y de sistema

- Los benchmarks **micro** son funciones `Benchmark` de Go sobre las rutas críticas (decodificación de paquetes, analizadores). Cada uno se ejecuta seis veces y se compara la mediana.
- Los benchmarks **de sistema** inician procesos reales con las tasas de tráfico del perfil y leen de `/proc` la CPU, la memoria máxima y las escrituras en disco durante una ventana estable. El colector se ejecuta dentro de un cgroup de 2 vCPU y 4 GB. Cada funcionalidad agrega los benchmarks de sistema de sus presupuestos; mientras tanto, el presupuesto figura como todavía no medido.

Un perfil puede nombrar sus propios benchmarks de sistema. El colector tiene cuatro, en Linux:

```bash
unshare -rn make bench-system BENCH_PROFILE=collector-sustain
unshare -rn make bench-system BENCH_PROFILE=collector-idle
unshare -rn make bench-system BENCH_PROFILE=live-api
unshare -rn make bench-system BENCH_PROFILE=ui-panels
```

- `collector-sustain` mantiene 5.000 llamadas simultáneas a 50 llamadas nuevas por segundo, enviadas por agentes sintéticos con el protocolo del agente, durante diez minutos. Hay 50 troncales de 20 tenants definidas, todas las reglas están activas, y 2 de cada 100 llamadas tienen audio en un solo sentido; la ejecución informa el tiempo de procesador de las llamadas en curso y la memoria de sus valores a lo largo del tiempo. `AZTARN_BENCH_COLLECTOR_WINDOW_S` cambia el tiempo medido. `AZTARN_BENCH_COLLECTOR_LOG` indica un archivo para el log del colector, con el retraso en vivo de cada minuto. La ejecución falla en lugar de informar un resultado cuando no se alcanzó la carga. Las llamadas cerradas van a memoria con una latencia de escritura simulada, o a PostgreSQL con `BENCH_SINK=postgres`.
- `collector-idle` lee la memoria residente del colector tras 60 segundos sin entrada.
- `live-api` pone 100 suscriptores de `GET /live/events`, con 25 tokens y varias consultas, sobre la carga de `collector-sustain`. Mide desde la captura del mensaje más nuevo de un evento hasta que el cliente lo tiene (`api.live_p95`). El reloj de una máquina virtual puede adelantarse a saltos. `live-api` y `collector-sustain` los dejan fuera de las demoras, e informan cuántos hubo y las demoras con ellos.
- `ui-panels` pone 20 paneles en vivo de la interfaz web, con 5 filtros, sobre la misma carga. Se ejecuta dos veces, así que tarda el doble: primero sin paneles, para la memoria, y después con partes de la ventana sin ellos y con ellos, para el procesador.

Con `BENCH_SINK=postgres` la ejecución también informa cuánto se llenó la cola de escritura y cuánto escribió el servidor de base de datos. Hay que ejecutarla como root sin `unshare`, porque un espacio de red propio solo llega a la base de datos por un socket Unix. `AZTARN_BENCH_STORAGE_CALLS` guarda antes esa cantidad de llamadas en el día actual, porque las escrituras crecen con el tamaño de los índices.

Cuatro perfiles miden el almacenamiento, en cualquier plataforma:

```bash
make bench-system BENCH_PROFILE=storage-size
make bench-system BENCH_PROFILE=storage-open
make bench-system BENCH_PROFILE=storage-retention
make bench-system BENCH_PROFILE=storage-outage
```

- `storage-size` guarda llamadas típicas y las llamadas del corpus golden, e informa los bytes en disco por llamada con todos los índices.
- `storage-open` llena 30 días y abre llamadas elegidas al azar, con y sin su día. El conjunto completo necesita unos 20 GB; `AZTARN_BENCH_STORAGE_CALLS` define un día más lleno de menor tamaño, y la ejecución indica el tamaño que usó.
- `storage-retention` aplica la retención a un día de 2,4 millones de llamadas e informa el tiempo y las filas eliminadas una por una, que deben ser cero. El día completo necesita unos 7 GB; `AZTARN_BENCH_STORAGE_CALLS` define uno más pequeño.
- `storage-outage` quita la base de datos durante cinco minutos mientras se cierran 50 llamadas por segundo, e informa las llamadas que después faltan o están repetidas, que deben ser cero. `AZTARN_BENCH_OUTAGE_S` define una interrupción más corta.

Un perfil mide las búsquedas:

```bash
make bench-system BENCH_PROFILE=search
```

`search` carga un día con 2,4 millones de llamadas sin su detalle en PostgreSQL y 500.000 en SQLite, y las busca con el servicio de búsqueda, de a una por vez. Informa el tiempo de la primera página de cada tipo de búsqueda, y cuánto se exceden de su límite de tiempo las búsquedas amplias cuando corren tres a la vez. Necesita unos 5 GB; `AZTARN_BENCH_STORAGE_CALLS` define un día más chico. Durante la medición no llegan llamadas. Algunas búsquedas son de alguien limitado a un tenant que tiene el 30 % de las llamadas, el 0,1 % o ninguna.

Otro mide la API:

```bash
make bench-system BENCH_PROFILE=api-open
```

`api-open` llena los mismos 30 días que `storage-open`, ejecuta un colector sobre ellos y abre por HTTP llamadas elegidas al azar con su SIP sin procesar, de a una por vez. Cada una comprueba el token y escribe el registro de accesos. `AZTARN_BENCH_STORAGE_CALLS` define un día más lleno de menor tamaño.

Otro mide las búsquedas profundas:

```bash
make bench-system BENCH_PROFILE=deep-search
```

`deep-search` llena un día de llamadas con su detalle, en PostgreSQL y después en SQLite, ejecuta un colector sobre él y hace llegar 50 llamadas cortas por segundo todo el tiempo. En turnos de 20 segundos busca sin una búsqueda profunda y con una al lado. Informa la mayor parte de un procesador en 10 segundos, cuánto crece el p95 de las búsquedas y lo que se descartó. SQLite recibe como máximo 100.000 llamadas. El día completo necesita unos 7 GB; `AZTARN_BENCH_STORAGE_CALLS` define uno más chico, y `BENCH_SINK=postgres` o `BENCH_SINK=sqlite` mide una sola base de datos.

Estos siete usan el servidor de base de datos de las pruebas de almacenamiento (ver [requisitos](prerequisites.md)), iniciado de modo que escriba en disco como uno de producción.

Dos miden el análisis y sus estadísticas, en cualquier plataforma:

```bash
make bench-system BENCH_PROFILE=analysis
make bench-system BENCH_PROFILE=quality
```

- `analysis` analiza las llamadas del corpus golden, y llamadas con 1.000 mensajes, como lo hace el colector cuando termina una llamada. No necesita un servidor de base de datos.
- `quality` llena 30 días de estadísticas con 50 troncales, 20 tenants, 10 nodos y 20 grupos de destinos, el último día por minuto, en PostgreSQL y en SQLite. Abre las vistas en el tiempo 60 veces cada una, y compara el espacio de un día con el de sus llamadas. Usa el mismo servidor de base de datos; `BENCH_SINK=postgres` o `BENCH_SINK=sqlite` mide una sola base de datos.

Otro mide las páginas en un navegador del mismo equipo, en cualquier plataforma:

```bash
make bench-system BENCH_PROFILE=ui-open
```

`ui-open` abre cada página en los dos idiomas, y después el panel en vivo y una llamada de 5.000 mensajes cinco veces cada uno, siempre con la caché vacía. Necesita [Chromium](prerequisites.md#chromium-para-la-batería-de-extremo-a-extremo-y-la-documentación), y ningún servidor de base de datos. La red entre una persona y el colector no está en los tiempos.

Uno mide la correlación de legs, en todas las plataformas:

```bash
make bench-system BENCH_PROFILE=correlation
```

`correlation` da las mismas llamadas a un colector con correlación y a uno sin ella, durante un minuto a 50 por segundo y después tan rápido como las aceptan. Toma el tiempo hasta que se avisa un vínculo, abre una llamada completa 40 veces en un navegador, y compara los legs de un servidor que no conserva ningún identificador. Necesita Chromium, y ningún servidor de base de datos.

Otro mide las cuentas, el acceso y la auditoría, en Linux:

```bash
unshare -rn make bench-system BENCH_PROFILE=access
```

`access` hace que 50 personas inicien sesión a la vez, tres veces, durante dos minutos de la carga de `collector-sustain`. Después crea 2.000 cuentas y consulta a un colector con los tokens de 200 de ellas, y llena un registro de accesos de 256 MiB para recorrerlo entero. No necesita un servidor de base de datos. Las búsquedas de alguien limitado a un tenant están en `search`.

Uno mide las alertas y las métricas de las llamadas:

```bash
unshare -rn make bench-system BENCH_PROFILE=alerts
```

`alerts` cuenta la misma media hora de llamadas, en tiempo simulado, de cuatro maneras: solo las estadísticas, con las alertas y ninguna regla, con 100 reglas sobre 200 troncales, y con las métricas leídas cada 15 segundos. Lo hace tres veces y compara su tiempo de procesador y su memoria. Después ejecuta la carga de `collector-sustain` con esas reglas, para saber qué se descarta. La primera parte funciona en todas las plataformas.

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
