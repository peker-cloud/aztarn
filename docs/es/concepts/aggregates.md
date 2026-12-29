---
title: Agregados
section: 2
status: complete
source_sha256: d8ee8bac4e3e9041bbdf5dbcce11a2cdc1ff4aba2d75c20ac9301e9ec5fc851d
---

# Agregados

Un agregado es una cantidad que Aztarn guarda por minuto, además de las propias llamadas. Un gráfico de un año lee las cantidades y no millones de llamadas, y las cantidades quedan después de que las llamadas vencen.

## Qué se cuenta

| Agregado | Un valor por | Se conserva |
|---|---|---|
| Llamadas cerradas | minuto, nodo, dirección de origen, resultado (`answered` o el estado final), y las troncales y los [tenants](../administration/tenants.md) de la llamada | 396 días |
| Calidad y llamadas en curso | minuto, y troncal, destino y nodo; y lo mismo para cada tenant | 30 días |
| Lo mismo | cuarto de hora | 396 días |
| Mensajes fuera de llamadas, como `REGISTER` y `OPTIONS` | minuto, nodo, dirección de origen y método | 7 días |

Una llamada se cuenta en el minuto en que empezó. Un cuarto de hora tiene todo lo de sus quince minutos, así que la [calidad en el tiempo](../user-guide/quality.md) lee pocas filas para un período largo.

## Correcciones

Los datos de un minuto pueden llegar después de que ese minuto se guardó: una llamada que empezó a las 10:00 puede cerrarse a las 11:30, y un agente que estuvo desconectado envía su cola más tarde. Las filas guardadas nunca se cambian. La diferencia se guarda como otra fila marcada como corrección, y el valor de un minuto es la **suma** de sus filas. Las lecturas lo hacen por usted. Si consulta las tablas o un [archivo](../administration/archive.md) por su cuenta, sume las filas; no tome la primera.

Se cuentan como máximo 5.000 combinaciones de troncal, destino y nodo en un minuto (`limits.quality_keys`). Las demás se juntan como *Otros*, el total siempre tiene todas las llamadas, y el evento `quality_folded` lo dice.

## Después de una detención

Cuando el colector se detiene en orden, escribe lo que tenía. Después de una caída o un corte de energía, a las estadísticas de calidad les puede faltar lo que hasta 15 minutos de llamadas agregaron a minutos anteriores, aunque las llamadas estén guardadas. Calcule de nuevo esos días a partir de sus llamadas:

```bash
sudo aztarn collector statistics recompute --from 2026-03-05 --to 2026-03-05 --dry-run
sudo aztarn collector statistics recompute --from 2026-03-05 --to 2026-03-05
```

Escribe solo la diferencia, espera mientras las llamadas llegan más rápido de lo que se guardan, y deja un registro en los [archivos de auditoría](../security/audit-log.md). La segunda vez no escribe nada. Funciona con los días que están completos y cuyas llamadas siguen guardadas; nombra los demás y termina con el código de salida 11. El tiempo en que el colector no estuvo en marcha queda sin datos.

## Las cantidades y las llamadas pueden diferir

- Hay cantidades de minutos cuyas llamadas ya vencieron.
- Con `non_invite.store_full`, las transacciones por encima de `storage.non_invite_tx.max_per_day` se cuentan y no se guardan.
- Una llamada cuyo registro se descartó porque la cola de escritura estaba llena puede estar igual en las cantidades, que se guardan aparte. `collector_drops_total` tiene el número de registros descartados.

Cuánto se conserva cada una se describe en [Retención y archivo](../administration/retention.md).
