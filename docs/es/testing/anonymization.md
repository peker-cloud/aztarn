---
title: Anonimización de capturas
section: 11
status: complete
source_sha256: 6e8abf792bb4b1812e94e32cdc7deaecb805527bb62938999c619fa857e674a5
---

# Anonimización de capturas

`aztarn anonymize` convierte una captura de campo en una que se puede compartir o agregar al corpus golden. Reemplaza cada identificador por un sustituto de los rangos de documentación, mantiene la captura válida para cualquier herramienta y comprueba su propia salida.

```bash
aztarn anonymize --mapping ~/aztarn-mappings/case-17.yaml field.pcapng testdata/golden/case-17/capture.pcapng
```

## Qué reemplaza

Primero recorre toda la captura para descubrir los identificadores y luego la reescribe en una segunda pasada:

- direcciones IPv4 e IPv6, en cabeceras, SIP, SDP, RTCP y HEP, como texto y en formas codificadas;
- nombres de equipo y de dominio, partes de usuario, nombres visibles y números de teléfono;
- Call-ID, tags, branches, parámetros de digest y otros tokens;
- `User-Agent`, `Server` y cadenas similares con `--scrub-agents`;
- los valores adicionales indicados uno por línea en el archivo de `--identifiers`.

Los sustitutos se asignan en orden de primera aparición y son uno a uno por tipo: direcciones IPv4 de 192.0.2.0/24, 198.51.100.0/24 y 203.0.113.0/24, IPv6 de 2001:db8::/32, nombres bajo example.com, example.org y example.net, números del rango ficticio 555. Se reconstruyen Content-Length, las longitudes y sumas de verificación de IP, UDP y TCP, los números de secuencia y de confirmación de TCP y los fragmentos IP.

## Opciones

| Opción | Valor por defecto | Significado |
|---|---|---|
| `--rtp-payload` | `zero` | `zero` conserva los paquetes RTP con la carga en cero; `drop` los elimina; `keep` deja el audio e imprime un aviso |
| `--time-shift` | `epoch` | `epoch` lleva el primer paquete a 2000-01-01T00:00:00Z; `none` conserva los tiempos originales |
| `--scrub-agents` | `false` | Reemplaza las cadenas de producto |
| `--mapping` | — | Escribe la correspondencia entre valores originales y sustitutos. Se rechaza dentro de un árbol de trabajo git |
| `--mapping-in` | — | Reutiliza una correspondencia anterior, para que capturas relacionadas reciban los mismos sustitutos |
| `--identifiers` | — | Archivo con valores adicionales a reemplazar |
| `--verify` | `true` | Busca cada valor original en la salida y la elimina si encuentra alguno |
| `--max-ipv4` | `762` | Máximo de direcciones IPv4 distintas; solo se puede reducir |
| `--report` | — | Escribe un resumen YAML de la ejecución |

La salida comienza con el comentario de sección `anonymized by aztarn <versión>; options=…`.

## Códigos de salida

| Código | Significado |
|---|---|
| `0` | Escrita y verificada |
| `1` | Error de uso |
| `2` | La entrada no es una captura pcap ni pcapng |
| `3` | Más direcciones IPv4 distintas de las que caben en el rango |
| `4` | Quedan valores originales en la salida; la salida se eliminó |
| `5` | La ruta de la correspondencia está dentro de un árbol de trabajo git |

Guarde los archivos de correspondencia fuera de cualquier repositorio: vinculan los sustitutos con los valores reales.
