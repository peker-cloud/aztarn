---
title: Guía de firewall
section: 9
status: stub
source_sha256: 480a024944153aba3aa26a5b5ed34d067be629ba2bac6a06f671191200ddb3f0
---

# Guía de firewall

El agente no abre ningún puerto. El colector abre estos, y de ellos trata el resto de la página:

| Puerto | Quién lo necesita | Qué lo protege |
|---|---|---|
| TCP 9060 | Los agentes | TLS 1.3 con un certificado de la autoridad interna |
| TCP 9062 | Su monitoreo, por defecto desde el mismo equipo | Los nombres de las troncales y los tenants, por un [token](../integrations/prometheus-grafana.md#prometheus-en-otro-equipo); el resto, por nada: ábralo solo a Prometheus |
| TCP 9063 | Los programas que usan la API, por defecto desde el mismo equipo | Un token, y el cifrado fuera del equipo |
| HEP, cerrado por defecto | Las fuentes declaradas | Su dirección y, si se configuró, una clave |

El colector abre conexiones solamente hacia lo que usted configura. Si el firewall limita también lo que sale, permita estas:

| Hacia | Puerto | Cuándo |
|---|---|---|
| La base de datos | TCP 5432 | Con PostgreSQL |
| El proveedor OIDC | TCP 443 | Con [inicio de sesión único](../administration/sso-and-tokens.md#inicio-de-sesión-único); los navegadores de las personas también necesitan llegar a él |
| El directorio | TCP 636, o 389 con `starttls` | Con un directorio; solo el colector |
| El servidor syslog del registro de auditoría | El de `audit.syslog.address` | Con el [reenvío](audit-log.md) |
| Los [destinos de alertas](../integrations/alerting.md) | El de cada dirección: 9093 para Alertmanager, 10051 para Zabbix, 443 para la mayoría de los webhooks | Con `alerts.destinations` |
| Su central telefónica | El de su fuente, 5038 para Asterisk | Con una [fuente que indica qué legs son de una llamada](../administration/correlation-settings.md) |

Más ejemplos, con iptables y para contenedores, llegan con la especificación 011.

## La API

Un firewall es la segunda barrera de la API; su [certificado o proxy](../installation/collector-configuration.md#abrir-la-api-a-la-red) y el token son la primera. Con un proxy en el mismo equipo, abra el puerto del proxy y no el 9063.

Este archivo para nftables deja que los agentes lleguen al 9060 y una red de clientes al 9063. Los demás no reciben respuesta de los puertos de Aztarn, y los otros puertos quedan como estaban. Las reglas son para IPv4: por IPv6 estos puertos quedan cerrados para todos.

```text
table inet aztarn {
    set agents {
        type ipv4_addr
        flags interval
        elements = { 192.0.2.0/24 }
    }
    set api_clients {
        type ipv4_addr
        flags interval
        elements = { 198.51.100.0/24 }
    }
    chain input {
        type filter hook input priority 0; policy accept;
        iifname "lo" accept
        tcp dport 9060 ip saddr @agents accept
        tcp dport 9063 ip saddr @api_clients accept
        tcp dport { 9060, 9062, 9063 } drop
    }
}
```

Guárdelo como `/etc/nftables.d/aztarn.nft`, verifíquelo y cárguelo:

```bash
sudo nft -c -f /etc/nftables.d/aztarn.nft
sudo nft -f /etc/nftables.d/aztarn.nft
sudo nft list table inet aztarn
```

Cargar el archivo otra vez agrega sus reglas de nuevo: ejecute antes `sudo nft delete table inet aztarn`. Un puerto que otra tabla descarta sigue cerrado.

## Verificarlo

En el colector, `ss` muestra qué direcciones escuchan. Desde un cliente permitido, `curl` recibe la versión; desde cualquier otro equipo termina a los 5 segundos sin respuesta:

```bash
sudo ss -lntp | grep aztarn
curl -m 5 https://collector.example.com:9063/api/v1/version
```
