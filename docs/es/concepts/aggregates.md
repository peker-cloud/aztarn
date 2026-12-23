---
title: Agregados
section: 2
status: complete
source_sha256: 7cd0112c8b023b38ab9c4ba9c8f0e1fbaf21b96f95dfb84bb16d42b494744afa
---

# Agregados

Un agregado es una cantidad que Aztarn guarda por minuto, además de las propias llamadas. Un gráfico de un año lee las cantidades y no millones de llamadas, y las cantidades quedan después de que las llamadas vencen.

## Qué se cuenta

| Agregado | Un valor por | Se conserva |
|---|---|---|
| Llamadas cerradas | minuto, nodo, dirección de origen y resultado (`answered` o el estado final) | 396 días |
| Mensajes fuera de llamadas, como `REGISTER` y `OPTIONS` | minuto, nodo, dirección de origen y método | 7 días |

Una llamada se cuenta en el minuto en que empezó. Las cantidades por troncal y la calidad se agregan con la especificación 006.

## Correcciones

Los datos de un minuto pueden llegar después de que ese minuto se guardó: una llamada que empezó a las 10:00 puede cerrarse a las 11:30, y un agente que estuvo desconectado envía su cola más tarde. Las filas guardadas nunca se cambian. La diferencia se guarda como otra fila marcada como corrección, y el valor de un minuto es la **suma** de sus filas. Las lecturas lo hacen por usted. Si consulta las tablas o un [archivo](../administration/archive.md) por su cuenta, sume las filas; no tome la primera.

## Las cantidades y las llamadas pueden diferir

- Hay cantidades de minutos cuyas llamadas ya vencieron.
- Con `non_invite.store_full`, las transacciones por encima de `storage.non_invite_tx.max_per_day` se cuentan y no se guardan.
- Una llamada cuyo registro se descartó porque la cola de escritura estaba llena puede estar igual en las cantidades, que se guardan aparte. `collector_drops_total` tiene el número de registros descartados.

Cuánto se conserva cada una se describe en [Retención y archivo](../administration/retention.md).
