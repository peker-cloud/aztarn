---
title: Fuentes de correlación
section: 10
status: complete
source_sha256: efb74bc2c9fbad8860562790ccf1c0f17bf134a99759cf2035c27df7710fd7bd
---

# Fuentes de correlación

Una PBX sabe qué llamadas unió. Cuando Aztarn lo escucha de ella, el [vínculo](../concepts/correlation.md) entre los legs es seguro. Hay dos maneras: Aztarn le pregunta a un Asterisk, o cualquier programa envía pares de Call-ID.

Si una fuente se detiene, las llamadas se siguen capturando, guardando y vinculando con los otros métodos.

## Asterisk

Aztarn se conecta a la interfaz de administración (AMI) de Asterisk 16 o posterior con `chan_pjsip`, y lee los eventos de sus canales. Nunca envía otra acción que su propio inicio de sesión.

### Del lado de Asterisk

En `manager.conf`:

```ini
[general]
enabled = yes
tlsenable = yes
tlsbindaddr = 192.0.2.20:5039
tlscertfile = /etc/asterisk/keys/ami.pem
channelvars = CHANNEL(pjsip,call-id)

[aztarn]
secret = CHANGE_ME
deny = 0.0.0.0/0.0.0.0
permit = 192.0.2.10/255.255.255.255
read = call
write =
```

- `read = call` y un `write` vacío dan una cuenta que puede escuchar eventos y no puede hacer nada.
- `permit` tiene solo la dirección del colector.
- `channelvars` agrega el Call-ID a los eventos. **Vale para todas las cuentas de esta PBX.** Si la opción ya está, agregue el valor después de una coma. Sin ella Aztarn no puede encontrar las llamadas, y registra AZ-1612.

Recargue con `asterisk -rx "manager reload"`.

### Del lado del colector

```yaml
correlation:
  platforms:
    - name: pbx-a
      address: 192.0.2.20:5039
      ca_file: /etc/aztarn/pbx-ca.pem
      user: aztarn
      secret_file: /etc/aztarn/pbx-a.secret
```

Dé el secreto en un archivo que solo el colector pueda leer, o en una variable de entorno con `secret_env`. Recargue con `sudo systemctl reload aztarn-collector`: no hace falta reiniciar. Puede haber 16 plataformas.

`insecure: true` se conecta sin TLS. Entonces el secreto y los números de las llamadas viajan sin cifrar, así que úselo solo cuando Asterisk esté en el mismo host.

### Su estado

La [configuración de la correlación](../administration/correlation-settings.md) y `aztarn collector status` tienen cada plataforma:

| Estado | Significado |
|---|---|
| Conectada | Responde. *Últimos datos* es el último evento |
| Conectando | No responde (AZ-1611). El colector vuelve a intentarlo por sí solo, primero después de un segundo y luego con menos frecuencia |
| Rechazada | Rechazó la cuenta, o su certificado no es válido (AZ-1610). Corrija la configuración y recargue |
| Desactivada | La correlación o el método están desactivados |

Este método no une las llamadas que ya estaban en curso cuando empezó la conexión.

## Enviar pares

Cualquier programa que conozca los Call-ID de dos legs puede enviarlos, como un centro de contacto o un script junto a la PBX. Cree un token que no pueda hacer nada más:

```bash
sudo aztarn collector api-token create --name contact-center --permission correlation.send
```

```bash
curl -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"pairs": [{"a": "leg-1@example.com", "b": "leg-2@example.com"}]}' \
  https://aztarn.example.com/api/v1/correlation/pairs
```

```json
{"accepted": 1, "refused": []}
```

- Hasta 500 pares por solicitud. `refused` tiene la posición de cada par que no es válido, con el motivo: `empty`, `too_long` o `equal`.
- **La respuesta nunca dice si una llamada existe.** Un token que solo envía no se entera de nada sobre sus llamadas.
- El orden de los dos y enviar un par otra vez no cambian nada.
- El token no se puede limitar a nodos: no tiene cómo saber dónde se vio una llamada.
- Con varios legs, envíe cada uno con el primero: `1, 2` y `1, 3`.

### Cuándo enviarlos

Lo mejor es cuando empieza el segundo leg: el vínculo aparece entonces de inmediato en el panel en vivo. Un par también se puede enviar después:

| Las llamadas | Qué ocurre |
|---|---|
| En curso, o terminadas hace menos de 5 minutos | Se vinculan de inmediato |
| Terminadas en las últimas 24 horas (`correlation.pairs_max_age`) | Se buscan en el almacenamiento, 20 por segundo. Esto espera mientras el colector tenga llamadas por guardar |
| Todavía desconocidas | El par las espera 5 minutos |

**Los pares que esperan están solo en memoria**: un reinicio del colector los pierde. Si su programa puede, envíe otra vez los de los últimos minutos; no tiene otro efecto. Cuando esperan demasiados, la respuesta es 429 con AZ-1604, y `Retry-After` dice cuándo volver a intentarlo.

`collector_pairs_total` cuenta los pares que se vincularon y los que quedaron sin su llamada. Muchos del segundo tipo significan que los Call-ID no son los que viajan en los mensajes, o que un leg pasa por donde nadie lo captura.

## Vea también

- [Que la PBX lleve un identificador](../administration/correlation-settings.md#que-la-pbx-lleve-un-identificador), que no necesita ninguna fuente
- [Métricas](../reference/metrics.md)
