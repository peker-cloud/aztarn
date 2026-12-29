---
title: Prometheus y Grafana
section: 10
status: complete
source_sha256: 3a479b93b7e7646174ac2d7fdbc26d0c723a93c2da5f583246cfa358b9648d7e
---

# Prometheus y Grafana

El colector publica sus métricas en `observe.listen`, en el formato de Prometheus: las llamadas por troncal, nodo y tenant, lo que informa cada agente y el estado del colector. Se cuentan siempre, con reglas de alerta o sin ellas. Cuatro [tableros para Grafana](../operations/dashboards.md) vienen con el producto.

Las métricas no tienen números, Call-ID ni direcciones de llamadas. La [referencia de métricas](../reference/metrics.md) las lista todas.

## Prometheus en el mismo equipo

El colector escucha en `127.0.0.1:9062`. No hay que configurar nada en Aztarn:

```yaml
scrape_configs:
  - job_name: aztarn
    static_configs:
      - targets: ["127.0.0.1:9062"]
```

## Prometheus en otro equipo

Los nombres de las troncales y los tenants pueden ser los de sus clientes, así que desde otro equipo necesitan un token. Sin él, la respuesta tiene todo excepto lo que se divide por troncal o por tenant.

1. Cree el token y permita que el servicio lo lea:

   ```bash
   openssl rand -hex 32 | sudo install -m 0640 -o root -g aztarn /dev/stdin /etc/aztarn/metrics.token
   ```

2. En `collector.yaml`, escuche en una dirección interna:

   ```yaml
   observe:
     listen: 192.0.2.20:9062
     token_file: /etc/aztarn/metrics.token
   ```

   La dirección necesita reiniciar el colector; el token, solo recargarlo.

3. Permita el puerto solo para Prometheus en el [firewall](../security/firewall.md). La conexión no está cifrada: use una red interna, o un proxy con HTTPS delante.

4. En Prometheus:

   ```yaml
   scrape_configs:
     - job_name: aztarn
       authorization:
         credentials_file: /etc/prometheus/aztarn.token
       static_configs:
         - targets: ["192.0.2.20:9062"]
   ```

Para comprobarlo, sin el token y con él:

```bash
curl -s http://192.0.2.20:9062/metrics | grep -c aztarn_trunk_
curl -s -H "Authorization: Bearer $(sudo cat /etc/aztarn/metrics.token)" http://192.0.2.20:9062/metrics | grep -c aztarn_trunk_
```

El primero muestra 0.

### Quién ve los nombres

| `observe.names` | Nombres de troncales, tenants y destinos de alertas |
|---|---|
| `local` (predeterminado) | Para este equipo sin token, y para quien tiene el token |
| `token` | Solo con el token |
| `off` | Nadie |

> **Con un proxy en el mismo equipo, use `token`.** Un proxy se conecta desde este equipo, así que con `local` quien llega al proxy parece el propio equipo y obtiene los nombres.

El puerto de la API también tiene `/metrics`, siempre con un token propio: consulte la [guía de la API](api-guide.md).

## Qué cuenta una llamada

| Métrica | Se cuenta cuando |
|---|---|
| `…_attempts_total` | La llamada comienza |
| `…_ended_total`, `…_effective_total`, medios, pérdida, jitter, MOS, duración, tiempo de establecimiento | La llamada termina |
| `…_in_progress` | Ahora |

Hay una familia para todo (`aztarn_calls_`), una para las troncales, una para los nodos y una para los tenants. Para los totales use la primera: una llamada que entra por una troncal y sale por otra cuenta en las dos.

```text
# Attempts per second of each trunk
sum by (trunk) (rate(aztarn_trunk_attempts_total[5m]))

# ASR of the last 15 minutes, in percent
100 * sum by (trunk) (increase(aztarn_trunk_ended_total{result="answered"}[15m]))
    / sum by (trunk) (increase(aztarn_trunk_ended_total[15m]))

# Packets lost, in percent
100 * sum by (trunk) (increase(aztarn_trunk_packets_lost_total[15m]))
    / sum by (trunk) (increase(aztarn_trunk_packets_expected_total[15m]))
```

### Por qué un valor difiere del de Calidad

[Calidad](../user-guide/quality.md) pone una llamada en el minuto en que **comenzó**, y estas métricas en el que **terminó**, porque un contador solo puede crecer. Sobre las mismas llamadas los conteos son iguales. En una ventana corta pueden diferir, sobre todo cuando terminan llamadas largas. Otras tres cosas que conviene saber:

- Los contadores comienzan en 0 cuando se inicia el colector. `rate` e `increase` lo tienen en cuenta. Las llamadas que terminaron mientras estaba detenido no están aquí.
- `increase` es una estimación de Prometheus a partir de sus muestras, así que 13 llamadas pueden aparecer como 12,8. Los números exactos están en Aztarn.
- Con pocas llamadas, un porcentaje se mueve mucho. Mire los intentos a su lado.

## Cuántas series

| Por cada | Como máximo |
|---|---|
| Troncal con llamadas entrantes y salientes | 80 series; 40 si sus llamadas van en una sola dirección |
| Nodo | 40 por sus llamadas, y unas 30 de su agente |
| Tenant | 40 |
| El propio colector | Unas 500 |

200 troncales en ambas direcciones, 50 nodos y 20 tenants son unas 20.800 series. El límite es `observe.max_series`, 25.000 por defecto. Por encima, lo nuevo cuenta en `other`, `collector_metrics_folded_total` crece y la pantalla **Sistema** lo indica. No se pierde nada de los totales. Para subirlo, sume sus troncales como en la tabla; Prometheus necesita unos pocos KB de memoria por serie.

`collector_metrics_series` indica cuántas hay ahora.

## Reglas de alerta de Prometheus

Puede escribir en Prometheus reglas sobre estas métricas. Las [alertas de Aztarn](../administration/alerts.md) se diferencian en lo que conocen: el mínimo de llamadas, el valor habitual de las semanas anteriores, los hallazgos, las búsquedas, los tenants y el vínculo a las llamadas que hay detrás del valor. En cualquier caso conviene tener una regla en Prometheus, porque el colector no puede informarlo:

```yaml
groups:
  - name: aztarn
    rules:
      - alert: AztarnNotRunning
        expr: up{job="aztarn"} == 0
        for: 2m
        labels: {severity: critical}
        annotations: {summary: "The collector of Aztarn does not answer"}
```
