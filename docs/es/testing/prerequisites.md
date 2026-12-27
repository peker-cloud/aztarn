---
title: Requisitos previos
section: 11
status: complete
source_sha256: 530fe41a3f0bfc394555c0084fc37defd42a84db87b69a29db860858e007ede1
---

# Requisitos previos

Las baterías unitaria y golden solo necesitan la versión de Go indicada en `go.mod`. Las demás baterías necesitan algunas cosas del equipo. `make doctor` las comprueba todas e indica cómo resolver cada una que falte:

```bash
make doctor
```

## PostgreSQL para la batería de almacenamiento

La batería de almacenamiento ejecuta cada consulta contra SQLite y PostgreSQL. Usa la primera de estas opciones que funcione:

1. `AZTARN_TEST_PG_DSN`, un servidor existente donde las pruebas pueden crear y eliminar bases de datos.
2. `initdb` y `postgres` en el `PATH`, o en el directorio indicado por `AZTARN_PG_BIN`: se inicia un clúster temporal en un socket Unix y se elimina al terminar.
3. Docker o Podman con la imagen fijada en `internal/testkit/pg/image.txt`, solo si la imagen ya está descargada.

```bash
export AZTARN_TEST_PG_DSN="postgres://aztarn:secret@192.0.2.40:5432/postgres?sslmode=disable"
export AZTARN_PG_BIN=/usr/lib/postgresql/17/bin
make pull-test-images
```

`make pull-test-images` es el único paso de preparación que usa la red. Sin ninguna de las tres opciones, la mitad de PostgreSQL de la batería se omite y se indica el motivo.

## Servicio S3 para las pruebas del archivo

Las pruebas del archivo traen su propio servidor S3, que funciona dentro del proceso de prueba: no hay que instalar nada. Para ejecutarlas contra un servicio real, defina estas variables:

```bash
export AZTARN_TEST_S3_ENDPOINT=https://s3.example.com
export AZTARN_TEST_S3_REGION=eu-example-1
export AZTARN_TEST_S3_BUCKET=example-tests
export AZTARN_TEST_S3_ACCESS_KEY=EXAMPLEKEY
export AZTARN_TEST_S3_SECRET_KEY=example-secret
```

Use un bucket que no contenga nada más. Las pruebas escriben cada vez bajo un prefijo nuevo y no borran nada: agregue una regla de ciclo de vida que vacíe el bucket. Las pruebas que provocan fallas usan siempre el servidor incluido.

Si `duckdb` está en el `PATH`, una prueba más lee los archivos Parquet con él.

## Chromium para la batería de extremo a extremo y la documentación

La batería e2e, `make screenshots` y los diagramas de `make docs` controlan un Chromium sin interfaz gráfica. Se busca en el `PATH` (`chromium`, `chromium-browser`, `google-chrome`), o se puede indicar su ruta:

```bash
export AZTARN_CHROME=/usr/bin/chromium
```

El Chromium de Snap, que es el que instala Ubuntu, no puede leer `/tmp`. Indique a las pruebas un directorio temporal en su directorio personal, cuyo nombre no empiece con un punto:

```bash
mkdir -p ~/chromium-tmp
export AZTARN_CHROME=/snap/bin/chromium TMPDIR=~/chromium-tmp
```

La batería e2e también compara las pantallas principales con imágenes en `internal/ui/e2e/testdata/snapshots`. Cómo se dibujan las letras depende del sistema, sus fuentes y la versión de Chromium, que están en `place.txt`. En cualquier otro equipo las pantallas se dibujan y no se comparan, y la prueba lo dice. Cuando una pantalla cambia a propósito, escriba las imágenes de nuevo en ese equipo, mírelas e inclúyalas en el commit:

```bash
UI_SNAPSHOTS=write go test -tags e2e -run TestSnapshots ./internal/ui/e2e
```

## Espacios de nombres de red para la batería de integración

Las pruebas de integración y de seguridad ejecutan procesos y sockets reales dentro de un espacio de nombres de red privado, de modo que nunca tocan la red del equipo. Necesitan espacios de nombres de usuario sin privilegios:

```bash
sysctl kernel.unprivileged_userns_clone
sysctl user.max_user_namespaces
```

Si los espacios de nombres de usuario sin privilegios están desactivados, las pruebas intentan `sudo -n unshare`. Si nada de eso funciona, la batería se omite y `make doctor` indica qué parámetro cambiar.

`make test` da a cada paquete un espacio de nombres propio. Algunas pruebas cambian a otro usuario, y para eso hace falta root: sin él se omiten, así que una ejecución con `STRICT=1` necesita root.
