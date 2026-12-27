---
title: Fuentes HEP
section: 4
status: complete
source_sha256: 4b8cada2e29803832655a04d6ee060675338e901a29d00a9b59162ae1c7db8cb
---

# Fuentes HEP

Los nodos que no pueden ejecutar el agente pueden enviar HEP al colector: heplify, el módulo HEP de una PBX o el módulo de traza de un proxy SIP. El colector acepta HEP v3, y HEP v2 de fuentes sin clave.

## Permitir una fuente

La pantalla **Nodos**, con **Preparar una fuente HEP**, escribe las líneas y los comandos de esta página con sus valores, y genera la clave: vea [Nodos y enrolamiento](../administration/nodes.md#preparar-una-fuente-hep).

Solo se aceptan las fuentes listadas. Todo lo demás se rechaza y se cuenta.

```yaml
hep:
  listen:
    udp: 192.0.2.5:9064
    tls: 192.0.2.5:9065
  sources:
    - name: edge-proxy
      addresses: [192.0.2.10/32]
      node_ids: [2001]
      key_file: /etc/aztarn/hep-edge-proxy.key
    - name: old-pbx
      addresses: [198.51.100.0/28]
      no_key: true
```

| Clave | Significado |
|---|---|
| `name` | Letras minúsculas, dígitos y guiones, único. El nodo aparece como `edge-proxy/2001`: la fuente y el ID de captura HEP |
| `addresses` | CIDR desde donde llegan los paquetes. No pueden superponerse entre fuentes |
| `node_ids` | Opcional: los ID de captura que esta fuente puede usar |
| `key_file`, `key_env`, `no_key` | Exactamente una de ellas |

Cree una clave y configure el mismo valor en el emisor:

```bash
openssl rand -hex 24 | sudo install -m 0600 -o aztarn -g aztarn /dev/stdin /etc/aztarn/hep-edge-proxy.key
sudo systemctl reload aztarn-collector
```

Las direcciones de escucha necesitan un reinicio; las fuentes y sus claves se aplican al recargar.

### Fuentes sin clave

`no_key: true` acepta todos los paquetes de esas direcciones y es la única forma de aceptar HEP v2. Sus nodos se muestran como no autenticados. Las direcciones de origen UDP pueden falsificarse, así que úselo solo en una red donde nadie más pueda enviar al colector.

### Transporte

La clave viaja en cada paquete HEP. Sobre UDP y TCP puede leerse en la red: use `hep.listen.tls` cuando el camino no sea de confianza. TLS usa `hep.tls.cert_file` y `hep.tls.key_file`, o el certificado de la CA interna cuando no están definidos. HEP v2 funciona solo sobre UDP.

## heplify

```bash
heplify -i eth0 -m SIPRTCP -hs 192.0.2.5:9064 -hi 2001 -hp "$HEP_KEY"
```

`-hs` es el colector, `-hi` el ID de captura y `-hp` la clave. `-nt tcp` o `-nt tls` cambia el transporte. Los nombres de las opciones pueden variar entre versiones; `heplify -h` las lista.

Por TLS heplify revisa el certificado del colector. Con la CA interna, la fuente debe confiar en `/var/lib/aztarn/collector/ca.crt` del colector: agréguelo a los certificados en los que confía su sistema, y use en `-hs` uno de los nombres de `agents.server_names`. `-skipverify` cifra sin revisar quién responde.

## Módulos HEP de PBX

Busque estos ajustes en la documentación del módulo:

| Ajuste, por sus nombres habituales | Valor |
|---|---|
| Servidor o dirección de captura | `192.0.2.5:9064` |
| ID de captura, de nodo o de agente | Uno de `node_ids`, distinto para cada PBX |
| Contraseña de captura, clave de autenticación | La clave |
| Versión de HEP | 3 |
| ID de correlación | El Call-ID de SIP, así los reportes RTCP encuentran su llamada |

Cuando el módulo ofrece un nombre de canal u otro identificador como ID de correlación, elija el Call-ID. Sin él, los reportes RTCP se unen a su llamada por la dirección de media.

## Módulos de traza de proxies SIP

Un módulo de traza duplica cada mensaje que el proxy recibe y envía. Configure el destino HEP, la versión 3, el ID de captura y la clave, y active la traza para solicitudes, respuestas y los mensajes que genera el propio proxy. Si el módulo no puede enviar una clave, declare el proxy como fuente `no_key`.

## Relojes

HEP lleva la hora del emisor y ninguna forma de medir su reloj. El colector estima el desfase cuando un agente ve algunos de los mismos mensajes; vea [Corrección de reloj](../overview/collector.md#corrección-de-reloj). Sin un agente en común, mantenga sincronizado el reloj del emisor: sus tiempos se usan como llegan.

## Verificar que llega

```bash
aztarn collector status
curl -s http://127.0.0.1:9062/metrics | grep collector_hep_refused_total
```

El estado lista cada nodo HEP como recibiendo, o como inactivo tras cinco minutos sin paquetes. Los motivos de los paquetes rechazados se explican en [Diagnóstico del colector](../operations/collector-troubleshooting.md#hep-no-llega).
