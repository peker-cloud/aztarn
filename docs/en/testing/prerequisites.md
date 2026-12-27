---
title: Prerequisites
section: 11
status: complete
---

# Prerequisites

The unit and golden suites need only the Go toolchain named in `go.mod`. The other suites need a few things from the machine. `make doctor` checks all of them and prints how to fix each one that is missing:

```bash
make doctor
```

## PostgreSQL for the storage suite

The storage suite runs every query against SQLite and PostgreSQL. It takes the first of these that works:

1. `AZTARN_TEST_PG_DSN`, an existing server where the tests may create and drop databases.
2. `initdb` and `postgres` on `PATH`, or in the directory named by `AZTARN_PG_BIN`: a temporary cluster is started on a Unix socket and removed afterwards.
3. Docker or Podman with the pinned image of `internal/testkit/pg/image.txt`, only if the image is already present.

```bash
export AZTARN_TEST_PG_DSN="postgres://aztarn:secret@192.0.2.40:5432/postgres?sslmode=disable"
export AZTARN_PG_BIN=/usr/lib/postgresql/17/bin
make pull-test-images
```

`make pull-test-images` is the one setup step that uses the network. Without any of the three, the PostgreSQL half of the suite is skipped with the reason.

## S3 service for the archive tests

The archive tests bring their own S3 server, which runs inside the test process: nothing has to be installed. To run them against a real service, set these variables:

```bash
export AZTARN_TEST_S3_ENDPOINT=https://s3.example.com
export AZTARN_TEST_S3_REGION=eu-example-1
export AZTARN_TEST_S3_BUCKET=example-tests
export AZTARN_TEST_S3_ACCESS_KEY=EXAMPLEKEY
export AZTARN_TEST_S3_SECRET_KEY=example-secret
```

Use a bucket that holds nothing else. The tests write below a new prefix each time and delete nothing: add a lifecycle rule that empties the bucket. Tests that inject failures always use the built-in server.

If `duckdb` is on `PATH`, one more test reads the Parquet files with it.

## Chromium for the end-to-end suite and the documentation

The e2e suite, `make screenshots` and the diagrams of `make docs` drive a headless Chromium. It is found on `PATH` (`chromium`, `chromium-browser`, `google-chrome`), or set its path:

```bash
export AZTARN_CHROME=/usr/bin/chromium
```

The Chromium of Snap, which Ubuntu installs, cannot read `/tmp`. Give the tests a temporary directory in your home directory, without a dot at the start of its name:

```bash
mkdir -p ~/chromium-tmp
export AZTARN_CHROME=/snap/bin/chromium TMPDIR=~/chromium-tmp
```

The e2e suite also compares the main screens with images in `internal/ui/e2e/testdata/snapshots`. How letters are drawn depends on the system, its fonts and the version of Chromium, which `place.txt` names. On any other machine the screens are drawn and not compared, and the test says so. When a screen changes on purpose, write the images again on that machine, look at them, and commit them:

```bash
UI_SNAPSHOTS=write go test -tags e2e -run TestSnapshots ./internal/ui/e2e
```

## Network namespaces for the integration suite

Integration and security tests run real processes and sockets inside a private network namespace, so they never touch the host network. They need unprivileged user namespaces:

```bash
sysctl kernel.unprivileged_userns_clone
sysctl user.max_user_namespaces
```

If unprivileged user namespaces are turned off, the tests try `sudo -n unshare`. If neither works, the suite is skipped and `make doctor` prints the setting to change.

`make test` gives each package a namespace of its own. A few tests change to another user, which needs root: without it they are skipped, so a run with `STRICT=1` needs root.
