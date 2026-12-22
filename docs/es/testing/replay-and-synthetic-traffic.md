---
title: Reproducción y tráfico sintético
section: 11
status: complete
source_sha256: a45e8d9791477c906668a1489ba26b1c1fe83d4e0805f1cb7c18e7ef36dbc3a2
---

# Reproducción y tráfico sintético

`aztarn replay` envía una captura, o tráfico generado, a un destino al ritmo de sus marcas de tiempo. Lo usan las pruebas, las pruebas de carga y los benchmarks.

```bash
aztarn replay --hep udp://192.0.2.40:9060 capture.pcapng
aztarn replay --hep tls://hep.example.net:9061 --tls-ca ca.pem --hep-rtp --speed 2 capture.pcapng
aztarn replay --iface veth0 --loop 10 --rate-scale 5 capture.pcapng
aztarn replay --hep udp://192.0.2.40:9060 --synth testdata/synth/profiles/typical.yaml --synth-calls 1000 --synth-cps 20 --stats
```

## Destinos

Se requiere exactamente uno:

- `--iface <nombre>` envía las tramas originales por una interfaz de red (Linux, requiere la capacidad de captura; normalmente dentro de un espacio de nombres de red).
- `--hep udp|tcp|tls://equipo:puerto` encapsula SIP y RTCP, y RTP con `--hep-rtp`, en HEP v3, con `--hep-node-id`, `--hep-node-name`, `--hep-password` y `--tls-ca`, `--tls-cert`, `--tls-key`.
- `--agent equipo:puerto` envía mediante el protocolo de agente. Está disponible cuando se construye el agente de captura; hasta entonces termina con el código 6.

## Ritmo

- `--speed` es un factor del tiempo de captura (`0.5`, `2`, `10`) o `max`.
- Los paquetes nunca se reordenan. Una cola acotada entre el lector y el destino frena al lector cuando el destino es más lento.
- `--loop N` repite la entrada; cada repetición reescribe Call-ID, tags, branches, puertos RTP y SSRC para que las llamadas sigan siendo distintas.
- `--rate-scale N` superpone N copias desplazadas para multiplicar la concurrencia.
- `--start-at` fija la hora real del primer paquete para los destinos HEP y de agente.
- `--stats` imprime al final paquetes, bytes y retraso de ritmo (p50 y p99) en YAML.

Códigos de salida: `0` enviado, `1` error de uso, `2` entrada no interpretable, `3` el destino no aceptó la conexión, `4` el destino rechazó los datos, `6` el destino no está disponible en esta compilación.

## Tráfico sintético

`--synth` genera llamadas a partir de un perfil en lugar de leer un archivo. La misma semilla siempre produce el mismo tráfico. El perfil fija:

```yaml
seed: 20261221
call_mix:
  answer_ratio: 0.62
  final_responses: {404: 0.10, 480: 0.12, 486: 0.30, 487: 0.38, 503: 0.10}
duration: {mu: 4.0, sigma: 0.9, cap_s: 3600}
quality: {loss: 0.05, burst: 0.02, jitter: 0.05, one_way: 0.01, no_media: 0.005, missing_rtcp: 0.20}
topology: {nodes: 2, b2bua_legs: 2, forking_ratio: 0.03, clock_skews_us: {node-b: 40000}}
noise: {options_per_second: 2, registers_per_second: 1, register_challenge_ratio: 0.5, scanner_bursts: 2, scanner_burst_packets: 50}
```

El ejemplo completo, con los códecs, es `testdata/synth/profiles/typical.yaml`. Las tasas de calidad son fracciones de las llamadas contestadas. Todas las direcciones y nombres provienen de los rangos de documentación.
