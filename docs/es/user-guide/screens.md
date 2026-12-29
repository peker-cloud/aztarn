---
title: Pantallas
section: 6
status: complete
source_sha256: 2767b0d42ea8d94104b2cb588f932b4c7a84c796c04351c6b433d96f776c18f1
---

# Pantallas

La interfaz web muestra lo que el colector sabe, a quien tenga una cuenta. Esta página explica el marco que comparten todas las pantallas, sus preferencias, el panel en vivo y la búsqueda. La [búsqueda profunda](deep-search.md#con-la-pantalla) y las [búsquedas guardadas](search.md#guardar-una-búsqueda) están en sus propias guías. Una pantalla aparece solo cuando existe en su versión y usted puede abrirla.

## Iniciar sesión

Abra la dirección del colector, por ejemplo `https://aztarn.example.com`, e inicie sesión con el nombre y la contraseña que le dio el administrador. La primera vez elige su propia contraseña y, si su rol lo exige, un segundo factor. Donde la organización tiene [sus propias cuentas](../administration/sso-and-tokens.md#inicio-de-sesión-único), hay un botón para ellas, o un campo para elegir de quién es la cuenta.

![La página de inicio de sesión con nombre y contraseña](../images/sign-in.png)

- Una sesión termina cuando la cierra, cuando nadie la usa durante 12 horas, o después de 7 días. El administrador puede cambiar ambos tiempos. También termina cuando se deshabilita su cuenta, y en sus otros navegadores cuando cambia su contraseña.
- Después de que termina, la página siguiente le pide iniciar sesión y luego lo lleva a donde estaba.
- **Mi cuenta** tiene su contraseña, su segundo factor, sus sesiones abiertas y sus [tokens](../administration/sso-and-tokens.md) para scripts.
- **Usar un token** es para una pantalla en la pared. Su sesión abre solo el panel en vivo, sin importar lo que permita el token. Cuando el token vence en 14 días o menos, la pantalla lo dice, con el ID que el administrador necesita para renovarlo.

La interfaz sigue el idioma, la zona horaria y el tema claro u oscuro de su navegador. El idioma es inglés o español; un navegador en cualquier otro idioma recibe inglés. Debajo del formulario puede elegir otro idioma u otro tema para este navegador. Después de iniciar la sesión, valen primero sus [preferencias](#preferencias).

## El marco

- A la izquierda están las pantallas que puede abrir, su nombre y cómo cerrar la sesión. En una ventana angosta están arriba.
- **Preferencias** y **Atajos de teclado** están debajo de su nombre.
- **Acerca de** muestra la versión, el commit con el que se compiló y la fecha de su código, la licencia y dónde está el código fuente. `aztarn version` muestra lo mismo en el servidor.
- **Código fuente** lleva al código fuente de la versión en ejecución.
- Un error tiene un código como `AZ-1305`, qué significa y qué revisar. El número de la solicitud lo encuentra en el registro del colector.
- Un guion (–) es un valor que no se observó o no se midió. Nunca es un cero.

### Atajos de teclado

Presione `?`, o seleccione **Atajos de teclado**, para ver las teclas que usted puede usar. Todo lo que hace una tecla tiene también un botón o un enlace.

| Tecla | Qué hace |
|---|---|
| `/` | Va al campo de búsqueda |
| `g` y después `l` | Abre el panel en vivo |
| `g` y después `s` | Abre la búsqueda |
| `g` y después `f` | Abre los hallazgos |
| `g` y después `q` | Abre la calidad |
| `g` y después `d` | Abre la búsqueda profunda |
| `g` y después `n` | Abre los nodos |
| `g` y después `t` | Abre las troncales |
| `g` y después `r` | Abre las reglas |
| `j`, `k` o las flechas abajo y arriba | La fila siguiente y la anterior de una lista, o el mensaje de una llamada |
| `Inicio`, `Fin` | La primera fila y la última |
| `Intro` | Abre la fila |
| Flechas derecha e izquierda | Despliegan y pliegan un mensaje que vieron varios nodos |
| `r` | Muestra u oculta el SIP sin procesar |
| `Esc` | Cierra el SIP sin procesar, o vuelve a la lista |
| `?` | Muestra la ayuda |

Ninguna tecla hace esto mientras escribe en un campo.

## Preferencias

Lo que elige se guarda con su cuenta: es igual en cualquier navegador. Cuando se elimina la cuenta, se borra. Nadie más ve un cambio.

![Las preferencias de una persona](../images/preferences.png)

| Preferencia | Valores | Sin elegir |
|---|---|---|
| Idioma | Inglés o español | El del navegador |
| Tema | Claro u oscuro | El del sistema operativo |
| Zona horaria | Un nombre como `America/Buenos_Aires` o `UTC` | La del navegador cuando inició la sesión |
| Filas por página | 25, 50, 100 o 200, en el panel en vivo y la búsqueda | 50 |
| Atajos de teclado | Activados o desactivados | Activados |

- El idioma cambia los textos y cómo se escriben las fechas y los números. Los métodos, códigos y encabezados SIP están siempre como se capturaron.
- Cada hora que muestra una pantalla tiene su zona horaria. Dos personas en zonas distintas que abren el mismo enlace ven el mismo período, cada una en su hora.
- Con los atajos desactivados, las letras y los signos no hacen nada. Las flechas, `Intro`, `Inicio` y `Fin` siguen funcionando en una lista.

## En vivo

La primera pantalla: lo que pasa ahora. Cambia sola, sin volver a cargar la página.

![El panel en vivo con llamadas en curso y las llamadas por minuto](../images/live.png)

- **Llamadas en curso** y **Llamadas de hoy** cuentan todas las llamadas que puede ver. Hoy comienza a la medianoche en su zona horaria, e incluye las llamadas que siguen en curso.
- **NER, ASR y media unidireccional** son los de la última hora, y **Calidad por troncal** tiene lo mismo de cada troncal, con sus llamadas en curso y las últimas 12 horas. Sin troncales es por nodo. [Calidad en el tiempo](quality.md) explica los valores y las marcas.
- **Llamadas por minuto, última hora** pone cada llamada en el minuto en que inició, según cómo terminó. La línea discontinua es la misma hora de una semana antes. Cuando ese día no está guardado, la pantalla lo dice y no hay línea. Seleccione un tramo para buscar sus llamadas, o abra **Tabla** para ver los números, que también son enlaces. Estos recuentos se leen una vez por minuto.
- **La lista** tiene las llamadas en curso más nuevas, 50 si sus preferencias no indican otro número. Las barras son los paquetes RTP de cada lado, dibujados contra el mayor de la llamada: una barra casi vacía junto a una llena es audio en una sola dirección. Un guion significa que no se observó audio de ese lado.
- **Hallazgos hasta ahora**, en la lista, es el hallazgo de mayor severidad de una llamada que no terminó: media unidireccional o sin media, unos diez segundos después de que comienza. Si los medios volvieron, dice cuándo terminó. Las demás reglas se evalúan cuando termina la llamada.
- **3 legs** junto a una llamada es la marca de una [llamada completa](correlation.md): aparece por sí sola cuando los legs se vinculan, y lleva a todos ellos. En la búsqueda las llamadas también tienen la marca.
- **Nodos**, en la barra lateral, tienen su conexión, sus llamadas en curso y cuánto se aparta su reloj del reloj del colector.

El filtro es solo para la lista. Acepta el [lenguaje de búsqueda](search.md) con los campos que tiene una llamada en curso, por ejemplo `state:confirmed`, `node:edge-1` o `finding:media.one-way`. La dirección de la página tiene el filtro, así que puede guardarla como marcador.

**Las filas conservan su lugar** mientras el puntero se mueve sobre ellas o una tiene el foco. Las llamadas que terminan mientras tanto dicen *Finalizada*, y un botón muestra cuántas hay nuevas. La lista continúa cuando la deja, o un minuto después de que el puntero se detiene.

**Cuando los valores no son actuales** la página dice desde cuándo, y se vuelve a conectar sola. Eso ocurre después de 5 segundos sin conexión. Una persona puede tener abiertas cuatro transmisiones en vivo a la vez, y un panel es una: otra pestaña muestra el estado de cuando se cargó, con el código del motivo. Una pestaña que nadie ve se detiene después de 10 segundos, y continúa cuando vuelve a ella.

Cuando el colector necesita su tiempo para recibir y guardar llamadas, el panel cambia cada 5 segundos y lo dice.

### Una pantalla en la pared

Elija **Usar un token** y **Pantalla de monitoreo**, con un token propio que solo tenga el permiso de ver llamadas. El panel queda entonces abierto aunque nadie lo use, hasta que el token vence o se revoca. Todo lo demás pide iniciar sesión. Agregue un filtro a la dirección para mostrar un solo nodo, o limite el token a él.

## Búsqueda

Alcanza con un número o un Call-ID: escríbalo, elija el período y presione Intro. La pantalla escribe la condición por usted, así ve qué se buscó. Para lo demás están el [lenguaje de búsqueda](search.md) y **Agregar un filtro**, que arma una condición con un campo, una comparación y un valor.

![Resultados de una búsqueda con una condición y un período](../images/search.png)

Cada condición se convierte en una ficha dentro del campo. Para cambiar una, selecciónela; la cruz la quita. Con el teclado:

| Tecla | Qué hace |
|---|---|
| Espacio, después de una condición | La convierte en ficha |
| Flecha abajo y después Intro | Toma un campo o un valor sugerido |
| Flecha izquierda | Va a las fichas |
| Intro, en una ficha | La cambia |
| Suprimir, en una ficha | La quita |

Nada se busca mientras escribe. Cuando el texto tiene un error, queda como lo escribió, con el error marcado y, cuando se puede saber, lo que quizás quiso decir.

### Resultados

Las llamadas más nuevas van primero, 50 por página si sus preferencias no indican otro número. El título dice cuántas hay solo cuando se sabe; si no, dice que hay más.

- **Una búsqueda que llega a su límite de tiempo** muestra lo que encontró, desde cuándo está completa y un enlace para continuar.
- **Un período mayor que el máximo** (`search.max_range`, 7 días) no se busca. Obtiene un gráfico y una tabla con cuántas llamadas hubo en él. Cuentan todas las llamadas que puede ver, sin sus condiciones. Abra un día o una hora para buscar ahí. Un número entero o un Call-ID entero se pueden buscar en cualquier período.
- **Un campo que esta versión no mide**, como `mos`, se nombra. Una lista vacía no dice entonces nada sobre las llamadas.
- **Resultado** es *Atendida* o el código final. Los códigos de error de SIP, de 400 a 699, están en rojo.
- **Notas** marca las llamadas cuyo inicio no se observó, aquellas de las que solo se conserva el resumen y las traídas del archivo.

Cuando sale de la lista y vuelve, el período, las condiciones y la fila están como los dejó. La lista se lee de nuevo, lo que deja otro registro de accesos.

Para poner dos llamadas de la lista lado a lado, marque sus casillas y seleccione **Comparar**: vea [Comparar dos llamadas](call-detail.md#comparar-dos-llamadas).

### Compartir una búsqueda

La dirección de una página con resultados siempre tiene su período como dos momentos fijos, también cuando eligió la última hora. Quien la abre ve el mismo período, con las llamadas que puede ver.

- **Copiar enlace** copia esa dirección.
- **Copiar enlace hasta ahora** copia una que cuenta hacia atrás desde el momento en que alguien la abre.
- **Volver a buscar hasta ahora** la abre.

### Qué contiene una dirección

Las condiciones están en la dirección: eso es lo que hace que un enlace funcione. Por eso **una dirección puede contener números de teléfono**. Queda en el historial del navegador, y un proxy inverso delante del colector la escribe en su registro. El colector no escribe direcciones en su registro; su [registro de accesos](../security/audit-log.md) tiene cada búsqueda, con quién la hizo.

Para que los números no queden en el registro del proxy, desactive ese registro para Aztarn. En nginx:

```nginx
access_log off;
```

La página nunca envía su dirección a otros sitios. Lo que un navegador guarda para volver a una lista es el ID interno de una llamada, nunca un número.

Sin JavaScript la búsqueda funciona igual, salvo las sugerencias, los cambios de fichas sueltas y los botones que copian.
