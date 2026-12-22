---
title: Agente
section: 4
status: complete
source_sha256: 8fccc6a0825c2913334a606f4032f083bc4e5778bcac44757436bd29ded7c27b
---

# Agente

El agente es el binario `aztarn` iniciado como `aztarn agent run`. Necesita Linux 3.2 o posterior y la capacidad `CAP_NET_RAW`; no necesita ningún otro privilegio y no abre ningún puerto de escucha en la red.

## Requisitos

- Kernel Linux 3.2 o posterior (`TPACKET_V3`). En kernels anteriores el agente no arranca y reporta AZ-1001; en ese nodo envíe HEP en su lugar.
- TCP saliente desde el nodo hacia el puerto del colector.
- Las interfaces que transportan SIP y RTP. En un puerto espejo, configure `capture.promiscuous: true`.

## Instalar el binario y el usuario del servicio

```bash
sudo install -m 0755 aztarn /usr/local/bin/aztarn
sudo useradd --system --no-create-home --shell /usr/sbin/nologin aztarn
sudo install -d -m 0750 -o root -g aztarn /etc/aztarn
sudo install -d -m 0700 -o aztarn -g aztarn /var/lib/aztarn/agent
```

## Configurar

Escriba `/etc/aztarn/agent.yaml` con al menos el colector y las interfaces:

```yaml
collector:
  addresses: ["collector.example.com:4433"]
capture:
  interfaces: [eth0]
  sip:
    ports: [5060]
  rtp:
    port_ranges: ["10000-20000"]
```

Verifíquelo antes de iniciar:

```bash
aztarn agent --check-config --config /etc/aztarn/agent.yaml
```

Cada clave se describe en [Configuración del agente](agent-configuration.md) y en la [referencia de configuración](../reference/configuration.md).

## Enrolar

El administrador del colector emite un token de enrolamiento de un solo uso. El agente genera su clave en el nodo, envía una solicitud de certificado con el token y verifica el certificado del colector contra la huella de la CA incluida en el token. La clave nunca sale del nodo.

Enrole una vez a mano:

```bash
sudo -u aztarn aztarn agent enroll --collector collector.example.com:4433 --token "$TOKEN" --config /etc/aztarn/agent.yaml
```

o entregue el token al servicio por su entorno, y el primer `aztarn agent run` enrola antes de empezar a capturar:

```bash
AZTARN_AGENT_ENROLLMENT_TOKEN=<token>
```

El enrolamiento escribe `agent.key`, `agent.crt` y `ca.crt` en `identity.dir` (por defecto `/var/lib/aztarn/agent`) con modo 0600. El comando imprime el ID del nodo. Los errores del token se reportan con AZ-1010 (vencido), AZ-1011 (ya usado), AZ-1012 (desconocido) y AZ-1014 (la CA del colector no coincide con el token).

## Ejecutar como servicio

Una unidad de systemd le da al agente `CAP_NET_RAW` como usuario `aztarn` y limita sus recursos:

```ini
[Unit]
Description=Aztarn capture agent
After=network-online.target
Wants=network-online.target

[Service]
User=aztarn
Group=aztarn
EnvironmentFile=-/etc/aztarn/agent.env
ExecStart=/usr/local/bin/aztarn agent run --config /etc/aztarn/agent.yaml
ExecReload=/bin/kill -HUP $MAINPID
AmbientCapabilities=CAP_NET_RAW
CapabilityBoundingSet=CAP_NET_RAW
NoNewPrivileges=true
RuntimeDirectory=aztarn
MemoryMax=64M
CPUQuota=50%
Restart=on-failure

[Install]
WantedBy=multi-user.target
```

```bash
sudo systemctl daemon-reload
sudo systemctl enable --now aztarn-agent
aztarn agent status
```

`aztarn agent status` muestra el estado del enrolamiento, la conexión con el colector y la captura por interfaz; vea [Estado del agente](../operations/agent-status.md).
