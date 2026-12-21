---
title: Fuzzing
section: 11
status: complete
source_sha256: d560c54d308f99f044ee283c2b6280b2a86eac34523022e2b7e15b0a1ac03fe9
---

# Fuzzing

Cada analizador que lee entrada de red tiene un objetivo de fuzzing de Go: pcap y pcapng, Ethernet, IP y fragmentos, UDP y TCP, HEP, y cada analizador de protocolo que agregan las funcionalidades. `make check` (verificación `parsers-fuzzed`) falla cuando un analizador no tiene objetivo de fuzzing.

```bash
make fuzz
make fuzz FUZZ=HEP FUZZTIME=10m
```

- `FUZZ` es una expresión regular que elige los objetivos; por defecto se ejecutan todos.
- `FUZZTIME` es el tiempo por objetivo; por defecto, `60s`.
- Antes de ejecutar, el corpus semilla de cada objetivo se completa con las capturas golden, de modo que el fuzzing parte de tráfico real.

Cuando un objetivo encuentra una entrada que hace que el analizador entre en pánico, se cuelgue o viole un invariante, Go la escribe en `testdata/fuzz/<FuzzName>/` y `make fuzz` termina con el código 1. Ese archivo se ejecuta después como un caso de prueba normal en `make test-unit`. Corrija el analizador, conserve el archivo y confirme ambos.
