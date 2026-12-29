---
title: Planificación de capacidad y dimensionamiento
section: 8
status: complete
source_sha256: e184ea61ca03732ff913da7f147b0b89ff964ef02ffae9e5510b81febddbb12a
---

# Planificación de capacidad y dimensionamiento

Los números de esta página se midieron, y cada uno indica con qué datos. Provienen de llamadas sintéticas en una máquina de desarrollo: un contenedor con PostgreSQL 17 y su configuración por defecto. Úselos para elegir un primer tamaño, y después lea sus propios valores en las métricas.

## Equipo

| Instalación | CPU | Memoria |
|---|---|---|
| Colector y PostgreSQL en un equipo, hasta 5.000 llamadas simultáneas y 50 llamadas nuevas por segundo | 2 vCPU | 4 GB |

Se midió una hora con esa carga, con el colector y PostgreSQL compartiendo 2 CPU, límites de 4 GB para el colector y 2,5 GB para la base de datos, y 100.000 llamadas ya guardadas en el día:

| En una hora | Medido |
|---|---|
| Llamadas guardadas | 179.191 |
| Registros descartados | 0 |
| Retraso en vivo | p50 223 ms, p95 510 ms, p99 994 ms |
| Cola de escritura, máximo | 0,08 % |
| CPU del colector | 20 % de un núcleo |
| Memoria del colector, máximo | 292 MiB |
| Memoria del contenedor de la base, máximo | 1.070 MiB, con la caché de archivos |

Los dos juntos usaron menos de 1,4 GB. Las llamadas eran sintéticas, y las CPU eran dos hilos de un procesador portátil de 2020 a 2,4 GHz. Un servidor virtual chico puede tener menos margen.

## Disco

Una llamada necesita espacio para su resumen con los índices, que se conserva durante `retention.calls`, y para su detalle, que se conserva durante `retention.details`:

| Por llamada | Resumen e índices | Detalle | Total |
|---|---|---|---|
| Llamada típica: un diálogo `INVITE` visto por dos nodos, con RTCP. 20.000 llamadas en un día | 1.130 bytes | 1.709 bytes | 2.839 bytes |
| Mezcla del corpus golden: llamadas cortas y largas. 20.000 llamadas en un día | 1.078 bytes | 1.578 bytes | 2.656 bytes |
| Presupuesto para una llamada típica | | | 8.192 bytes |

Las llamadas sintéticas tienen pocas cabeceras, y cortas. Los mensajes reales con más cabeceras, más nodos o muchas retransmisiones necesitan más, sobre todo en el detalle. Hasta conocer su propio valor, planifique con el presupuesto:

```text
bytes = llamadas por día × (días de llamadas × resumen + días de detalles × detalle)
```

Con la retención por defecto de 30 y 15 días:

| Llamadas por día | Según lo medido | Con el presupuesto de 8 KB por llamada |
|---|---|---|
| 10.000 | 0,6 GB | 1,4 GB |
| 100.000 | 6 GB | 14 GB |
| 1.000.000 | 60 GB | 139 GB |
| 2.400.000 | 143 GB | 333 GB |

A eso agregue:

- 1 GB para el log de escritura anticipada, o su valor de `max_wal_size`;
- las estadísticas de calidad y de llamadas simultáneas. Con 50 llamadas por segundo en 50 troncales, 10 nodos y 20 grupos de destinos, un día ocupa 463 MiB por minuto (se guardan 30 días) y 42 MiB por cuarto de hora (13 meses): 14 GB y 16 GB en total. En modo autónomo, un día por minuto ocupa 314 MiB. 20 tenants agregan 362 MiB y 38 MiB, o 256 MiB y 35 MiB en modo autónomo. Dependen de las combinaciones que tienen llamadas, no de la cantidad de llamadas;
- el espacio libre que mantiene `storage.disk.min_free_pct`, el 10 % del volumen;
- lugar para diez segundos de escrituras, porque el espacio libre se mide con ese intervalo: use un volumen de 10 GB o más;
- los días que esperan al [archivo](../administration/archive.md), si está habilitado y el servicio no responde por un tiempo.

`collector_storage_bytes` dividido por las llamadas guardadas es su propio valor. `collector_storage_bytes_per_call` muestra el tamaño codificado sin índices.

### Lo que se escribe

Guardar una llamada típica escribe 5.549 bytes en el disco: la fila, sus índices y el log de escritura anticipada. Con 50 llamadas por segundo, el servidor escribió 0,64 MB/s durante una hora con 100.000 llamadas ya guardadas en el día. La tasa crece con las llamadas del día, porque se tocan más páginas de índices. La estimación para un día completo de 2,4 millones de llamadas es de 6 MB/s como máximo, y todavía no se midió. Vea [Ajuste de la base de datos](database-tuning.md).

## Tiempo

| Operación | Conjunto de datos | Medido |
|---|---|---|
| Abrir una llamada guardada, con el día conocido (p95) | 331.395 llamadas en 30 días, 150.000 en el día más lleno | 8,6 ms |
| Abrir una llamada guardada, sin conocer el día (p95) | El mismo | 21,2 ms |
| Eliminar un día vencido | 200.000 llamadas, 468 MiB | 188 ms, sin borrar filas una por una |
| Cinco minutos sin la base de datos a 50 llamadas por segundo | 16.000 llamadas | Ninguna llamada perdida ni repetida, cola de escritura al 12 % como máximo, vacía 30 s después de que volvió la base |

Abrir una llamada lee por su clave en un solo día, así que el tiempo depende del tamaño de un día y de lo que está en memoria, no de la cantidad de días.

## El análisis de las llamadas

| Operación | Conjunto de datos | Medido |
|---|---|---|
| Analizar una llamada cuando termina | El corpus golden | 0,04 ms en promedio |
| Lo mismo con 1.000 mensajes | | 2,3 ms en promedio |
| Mirar las llamadas en curso | Más de 5.000 llamadas simultáneas, 50 troncales, 2 de cada 100 llamadas con audio en un solo sentido | 0,1 % de un núcleo, y 0,4 % con otro trabajo en el host. El colector usó 23 % en total, 311 MiB, y no descartó nada |
| Abrir la calidad de 12 horas y 50 troncales, comparada con cuatro semanas | 30 días de estadísticas | p95 251 ms con PostgreSQL, 240 ms con SQLite |
| Abrir 30 días de una troncal, comparados con cuatro semanas | El mismo | p95 305 ms, 407 ms |
| Llamadas simultáneas de 50 troncales a la vez en 30 días | El mismo | p95 1,8 s, 2,0 s. La primera vez, sin nada en memoria, 6,4 s con SQLite |

## La correlación de legs

| Operación | Conjunto de datos | Medido |
|---|---|---|
| El colector con cada llamada en dos legs | Más de 5.000 legs simultáneos, 50 nuevos por segundo. La mitad de los pares tiene un encabezado en común, los demás solo sus medios | 25 % de un núcleo, del cual la correlación 0,8 %; 389 MiB, y no se descartó nada. Los legs de la correlación ocuparon 17 MiB |
| Avisar un vínculo después del segundo leg | 200 pares en curso, uno tras otro | Como máximo 8 ms |
| Escribir un lote de llamadas | 50 llamadas por segundo con SQLite, la mitad de las llamadas con un vínculo | 3,4 ms más que sin correlación |
| Similitud, con todas las llamadas a través de un host | 50 y 100 llamadas por segundo | 2,2 y 7,6 % de un núcleo, 38 y 47 MiB |
| Abrir una llamada completa de 4 legs y 200 mensajes, en el navegador | 40 veces | p95 301 ms |
| El agente, con 5 llamadas nuevas por segundo y flujos en curso todo el tiempo | 100 llamadas simultáneas | Una décima parte más de procesador, y ningún aumento medible de memoria ni de red |

Un leg queda en memoria mientras está en curso y 5 minutos más, y ocupa cerca de 1 KB, o 2 KB con sus medios. El límite de 64 MiB (`correlation.max_bytes`) alcanza para esta carga. Con varias veces más llamadas por segundo, observe `collector_correlation_bytes` y auméntelo.

La similitud compara cada leg con los que empezaron o terminaron cerca de él en el mismo host, así que su costo crece más rápido que las llamadas. Al principio está desactivada.

## Cuentas, tenants y la auditoría

| Operación | Conjunto de datos | Medido |
|---|---|---|
| Decidir quién puede pedir algo, con todo lo demás que hace una consulta pequeña | 2.000 cuentas, tokens de 200 de ellas | 0,2 ms en promedio, p99 0,7 ms |
| 50 personas inician sesión a la vez | Más de 5.000 llamadas simultáneas, 50 nuevas por segundo | No se descartó nada. La última entró después de 3,4 s. El colector usó como máximo 816 MiB, contra 470 MiB sin ellas, y la latencia en vivo quedó en 1,1 s en el p99 |
| Buscar quién abrió una llamada en todo el registro de accesos | 256 MiB, 700.000 registros | Como máximo 0,8 s. Los 100 más nuevos: 2 ms |
| Buscar las llamadas de un tenant que tiene el 30 % del día, el 0,1 % o ninguna | El día de [Búsquedas y la API](#búsquedas-y-la-api) | p95 de 17 ms como máximo con PostgreSQL, 7 ms con SQLite |
| Las estadísticas de un día | 50 troncales, 10 nodos, 20 grupos de destinos | 4,2 % del espacio de sus llamadas con PostgreSQL, 3,0 % con SQLite |
| Lo que les agregan 20 tenants | El mismo | 3,4 % y 2,4 % más |

- **Memoria**: cada contraseña que se comprueba ocupa 19 MiB durante menos de una décima de segundo, de a dos por vez. Lo que deja se devuelve un rato después, así que el máximo que usó una ronda de 50 es mayor.
- **Tenants**: sin ninguno, no se agrega nada. Con ellos, cada llamada cuenta también en las estadísticas de su tenant. Los recuentos por minuto tienen una fila por cada combinación de tenants y troncales: 400 filas pasaron a ser 1.088 para 3.000 llamadas cuyos orígenes llegan a tres troncales salientes, y nunca hay más de una fila por llamada.

## Alertas y métricas

| Operación | Datos | Medido |
|---|---|---|
| Evaluar todas las reglas, cada 15 segundos | 100 reglas por cada una de 200 troncales: 20.000 valores, 223 alertas activas; 50 llamadas por segundo | p50 14 ms, p95 19 ms, incluida la escritura del estado |
| Lo que agregan esas reglas | Los mismos | 0,15 % de un núcleo y 23 MiB |
| El motor sin reglas | | Nada que se pueda medir |
| Las métricas por troncal, nodo y tenant, leídas cada 15 segundos | 200 troncales, 50 nodos y 20 tenants | 0,1 % de un núcleo y 0,2 MiB |
| El colector con las 100 reglas | Más de 5.000 llamadas simultáneas, 50 nuevas por segundo, 4 minutos | 27 % de un núcleo en total, nada descartado |

La memoria de una regla crece con el número de sus troncales, nodos o tenants, y no con las llamadas. Los percentiles son los que más ocupan. `alerts.max_bytes` es 64 MiB; una regla que no cabe se muestra como sin evaluar, y las demás siguen. La vista previa de una regla lee las estadísticas como una página de [Calidad](../user-guide/quality.md), de a una por persona.

En el disco de `state.dir`, el historial de alertas ocupa hasta 256 MiB. Una alerta ocupa entre 1 y 2 KB.

## Búsquedas y la API

| Primera página, un día (p95) | PostgreSQL, 2,4 millones de llamadas | SQLite, 500.000 llamadas |
|---|---|---|
| Número exacto, o Call-ID | 11 ms | 2 ms |
| Número que termina en 4 dígitos | 30 ms | 9 ms |
| Dirección de origen | 52 ms | 33 ms |
| Código de respuesta, nodo o códec que tienen muchas llamadas | 11 ms | 4 ms |
| Nodo, duración, códec, puerto o User-Agent que no tiene ninguna llamada: se lee el día completo | 0,8 a 1,9 s | 0,8 a 1,3 s |
| La más lenta que se encontró: el comienzo de un User-Agent, sin resultado | 5,0 s | 2,1 s |

Se midieron de a una, con los datos en memoria y sin llamadas entrando. Un día que no está en memoria tarda más la primera vez. La fila del User-Agent y las que leen el día completo son la más lenta de 3.

| Operación | Conjunto de datos | Medido |
|---|---|---|
| Abrir una llamada por la API con su SIP sin procesar | 331.395 llamadas en 30 días | p95 25,9 ms |
| 100 transmisiones en vivo de 25 tokens | Más de 5.000 llamadas simultáneas, 50 nuevas por segundo en dos nodos | p95 1,4 s desde la captura hasta el cliente, ningún evento perdido. El colector pasó del 26 % a un máximo de 73 % de un núcleo, y de 276 a un máximo de 353 MiB |
| 20 paneles en vivo de la interfaz web, 5 filtros | La misma carga, en una máquina virtual de 8 núcleos | p95 1,2 s desde la captura hasta el panel, nada descartado. Agregaron entre 1 y 5 % de un núcleo, y 8 MiB |
| Búsqueda profunda sobre 100.000 y 300.000 llamadas cortas | SQLite, PostgreSQL | 0,06 a 0,13 ms por llamada. Como máximo 49,6 % de un núcleo en 10 s |
| Búsquedas mientras trabaja una búsqueda profunda | 50 llamadas nuevas por segundo | p95 de 4,3 a 4,7 ms con SQLite, sin aumento con PostgreSQL, nada descartado |

Qué prever:

- **Procesador**: medio núcleo para las búsquedas profundas (`deep_search.cpu_cores`) mientras una trabaja, y medio núcleo para 100 transmisiones en vivo de la API. Los paneles en vivo cuestan poco: los que tienen el mismo filtro comparten uno, sin importar quién los mira.
- **Conexiones**: con PostgreSQL el colector usa como máximo 7 a la vez. Una de ellas es para las búsquedas profundas y está abierta solo mientras una trabaja; con `deep_search.cpu_cores` por encima de uno puede haber 10 en total.
- **Disco de `state.dir`**: hasta 256 MiB para el registro de accesos, y las coincidencias de las búsquedas profundas durante 24 horas.

## Dimensionar una troncal

El colector guarda las llamadas en curso de cada troncal y nodo: su máximo y su media por minuto durante 30 días, y por cuarto de hora durante 13 meses. [Llamadas simultáneas](../user-guide/quality.md#llamadas-simultáneas) las muestra, y `GET /api/v1/concurrency` las entrega a otros programas.

1. Abra la troncal con los últimos 30 días y anote el máximo y su hora.
2. Compárelo con la semana anterior: un valor que se repite es el pico habitual, y uno que no se repite es un evento.
3. Compare el máximo con los canales que tiene la troncal. El colector no conoce ese número, y nunca lo compara.
4. Lea la media de la hora con más llamadas. Un máximo muy por encima dura segundos, y uno cercano dura toda la hora.

Una troncal sin canales libres también se ve en sus fallas por código: muchas responden 503 en ese caso. Las llamadas que nunca llegaron a la troncal no están en sus cuentas.

## La cola de escritura

La cola de escritura guarda las llamadas cerradas mientras la base de datos no responde. Su tamaño, `writeq.max_bytes` (256 MiB), es la interrupción que puede cubrir: cinco minutos a 50 llamadas por segundo usaron el 12 %, así que el valor por defecto dura unos 40 minutos. Las llamadas reales con detalles más grandes la llenan antes.

## Todavía sin medir

- Un día de 2,4 millones de llamadas con su detalle, y 30 días de ese tamaño: abrir una llamada, buscar, eliminar el día, y las escrituras al final del día. Hace falta el hardware de referencia descrito en [Benchmarks](../testing/benchmarks.md#hardware-de-referencia).
- El modo autónomo con tasas altas. Es para instalaciones chicas; use PostgreSQL para decenas de llamadas por segundo.

Para medir en su propio hardware, vea [Benchmarks](../testing/benchmarks.md#benchmarks-micro-y-de-sistema).
