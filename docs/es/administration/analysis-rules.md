---
title: Reglas de análisis
section: 7
status: complete
source_sha256: 8604e7ade9ce185219b8a4fc19274c2ec7c33c8c1885a7a7519dcdc359011352
---

# Reglas de análisis

La pantalla **Reglas** (`g` `r`) tiene cada regla con los valores en uso y de dónde viene cada uno. La puede leer quien puede ver llamadas. Para cambiar algo hace falta el permiso `rules.manage` en un token sin límite de nodos.

Qué son las reglas y cómo se leen sus hallazgos está en [Reglas de análisis, perfiles y hallazgos](../concepts/analysis.md).

No hace falta hacer nada aquí para que las reglas funcionen. Después de unos días conviene hacer dos cosas: cambiar los valores que no le van bien a su red, y confirmar el resto.

![Las reglas con sus valores y de dónde vienen](../images/rules.png)

## Confirmar los umbrales

**Confirmar todos los umbrales** deja los valores como están y los marca como elegidos por usted. Desde entonces, lo que los cruza tiene el color de su severidad. También se puede confirmar una sola regla, en su página.

Los valores confirmados quedan como están cuando cambia el perfil o cuando una versión nueva trae otros valores predeterminados.

## Cambiar una regla

Abra la regla, escriba los valores y guarde. Un campo sin valor usa el que está escrito debajo. Un decimal puede llevar punto o coma. El cambio lo usan las llamadas que terminan desde ese momento.

![Los valores de una regla](../images/rule.png)

**Volver al valor predeterminado** quita todo lo que se definió ahí.

Si otra persona guardó mientras tanto, no se pierde nada: la página muestra lo que está guardado ahora debajo de cada campo, junto a lo que usted escribió. Guardar de nuevo pone lo suyo en su lugar.

## Valores para un tenant, un nodo, una troncal o un perfil

Al final de la página de una regla, **Se aplica a** abre la misma regla para un tenant, un nodo, una troncal o un perfil propio. Cuando hay varios valores gana el que está más a la derecha, para cada valor por separado:

predeterminado → perfil → toda la instalación → tenant → nodo → troncal de entrada → troncal de salida

Por ejemplo, un nodo detrás de un enlace satelital puede tener 80 ms de jitter mientras el resto conserva 30 ms. En la lista, los valores de un nodo están debajo de los de la regla.

## Las reglas y sus valores predeterminados

| Regla | Conservative | Standard | Strict |
|---|---|---|---|
| Media unidireccional (`media.one-way`) | Advertencia, 10 s | Advertencia, 10 s | Advertencia, 5 s |
| Sin media (`media.none`) | Advertencia, 10 s | Advertencia, 10 s | Advertencia, 5 s |
| Pérdida de paquetes (`media.loss`) | Información, 3 % | Advertencia, 3 % | Advertencia, 1 % |
| Jitter (`media.jitter`) | Información, 30 ms | Aviso, 30 ms | Advertencia, 20 ms |
| MOS (`media.mos`) | Información, menos de 3,6 | Advertencia, menos de 3,6 | Advertencia, menos de 4,0 |
| Falta la media temprana esperada (`media.early-missing`) | Información | Aviso | Aviso |
| Inconsistencia de direcciones SDP/Contact (`sdp.address-mismatch`) | Información | Aviso | Aviso |
| Falla de negociación de códec (`sdp.negotiation-failure`) | Aviso | Aviso | Advertencia |
| Patrón de timeout de ACK (`sip.ack-timeout`) | Advertencia, 3 veces | Advertencia, 3 | Advertencia, 2 |
| Retransmisiones (`sip.retransmissions`) | Información, 4 veces | Aviso, 3 | Aviso, 2 |
| Desafíos repetidos (`sip.auth-loop`) | Información, 4 veces | Aviso, 3 | Advertencia, 3 |
| Tiempo de establecimiento sobre el umbral (`session.srd`) | Información, 8 s | Aviso, 8 s | Advertencia, 5 s |
| Corrección de desfase de reloj (`clock.offset-applied`) | Información, 50 ms | Información, 50 ms | Información, 50 ms |

La página de cada regla dice qué necesita haber observado. "Falta la media temprana esperada" no hace nada hasta que se sabe que una troncal envía medios tempranos.

De dónde vienen los valores:

| Valor | Fuente |
|---|---|
| Pérdida de 3 % y 1 % | ITU-T G.1010, tabla I.1 |
| MOS de 3,6 y 4,0 | ITU-T G.107, tabla B.1 |
| Tiempo de establecimiento de 8 s y 5 s | ITU-T E.671, demora posterior a la selección |
| Jitter de 30 ms | Práctica común. Ningún estándar da uno |
| Diez segundos sin medios, las cantidades, el reloj | Elecciones de Aztarn |

La segunda tabla de la pantalla tiene los umbrales de las vistas de calidad. ASR, ACD y la cantidad de llamadas no tienen, porque lo habitual depende de cada instalación.

## Perfiles

**Perfiles y niveles** elige el perfil en uso. Para hacer uno propio, copie uno, póngale un nombre y abra sus reglas desde la misma página. El copiado queda como está. El perfil en uso no se puede eliminar.

Lo definido para toda la instalación, un tenant, un nodo o una troncal gana a cualquier perfil. Si un perfil nuevo parece no cambiar nada en una regla, mire en la lista el origen de sus valores.

## Asistencia

En la misma página: el nivel de quien no eligió uno, el nivel más alto que una persona puede elegir, y si se ofrecen sugerencias. Quien había elegido un nivel mayor recibe el más alto permitido.

## Con comandos

Las definiciones son un documento, en el archivo `definitions.json` del directorio de estado. No edite el archivo mientras el colector funciona: estos comandos comprueban el documento, registran el cambio y lo ponen en uso.

```bash
sudo aztarn collector definitions show > rules.json
aztarn collector definitions check rules.json
sudo aztarn collector definitions apply rules.json
sudo aztarn collector definitions reset
```

- `show --effective` tiene cada valor en uso con su origen.
- `apply` muestra las diferencias y pregunta. `--yes` es para scripts, y `--version N` rechaza el cambio si alguien hizo otro después de la versión N.
- `reset` vuelve todo a los valores predeterminados. Si el archivo no se podía leer, se conserva con otro nombre.

Los programas pueden hacer lo mismo con [la API](../reference/api.md): `GET` y `PUT /definitions`, y `POST /definitions/confirm`.

Si el archivo no se puede leer al arrancar, el colector funciona con los valores predeterminados, lo dice (AZ-1507) y no escribe sobre él. Restaure el archivo o use `reset`.

Cada cambio deja en la [auditoría](../security/audit-log.md) quién lo hizo, y cada valor antes y después. Si el registro no se puede escribir, nada cambia.
