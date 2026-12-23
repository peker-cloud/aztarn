---
title: "Agentes: enrolamiento y estado"
section: 8
status: complete
source_sha256: 7a0428040d739197f077063e31fe0f271df6cd5f378ce5eeee93bd5a34e4167c
---

# Agentes: enrolamiento y estado

Cada agente tiene su propio certificado, emitido por la CA interna del colector a cambio de un token de un solo uso. Los comandos de esta página hablan con el colector en ejecución por su socket de administración. `status` es para root y los miembros de `admin.group`; los tokens y los agentes son solo para root.

## Enrolar un agente

En el colector, cree un token:

```bash
sudo aztarn collector token create --node edge-1
```

El token se imprime una sola vez y no se guarda: el colector conserva solo un hash de su secreto.

| Opción | Por defecto | Significado |
|---|---|---|
| `--node` | Se asigna al enrolar | El ID de nodo que llevará el certificado |
| `--ttl` | `agents.token_ttl` (24 h) | De 1 minuto a 30 días |
| `--address` | La primera entrada de `agents.server_names` y el puerto de `agents.listen` | La dirección escrita en el token |

En el nodo, use el token como se describe en [Instalar el agente](../installation/agent.md). El agente crea su clave localmente y verifica al colector con la huella de la CA que lleva el token.

Pueden existir como máximo 1.000 tokens sin usar (AZ-1112). Cree un token para cada agente cuando lo necesite.

## Listar agentes

```bash
sudo aztarn collector agent list
sudo aztarn collector agent list --json
```

La lista muestra cada nodo con su conexión, el vencimiento de su certificado, si está revocado y cuándo llegaron sus últimos datos.

| Estado | Significado |
|---|---|
| conectado | El agente tiene una sesión abierta |
| desconectado | Enrolado, sin sesión |
| revocado | Su certificado ya no se acepta |

Los certificados valen por `agents.cert_validity` (90 días) y los agentes los renuevan solos al cumplirse dos tercios de ese tiempo. Un agente que estuvo apagado hasta que venció su certificado necesita un token nuevo.

## Revocar un agente

```bash
sudo aztarn collector agent revoke edge-1
```

La sesión se cierra antes de 60 segundos y desde entonces el agente se rechaza (AZ-1013). Para que el nodo vuelva, cree un token nuevo y enrólelo otra vez.

## Dos sesiones con un mismo ID

Cuando llega una segunda sesión con el ID de un nodo conectado, reemplaza a la primera y se registra un evento AZ-1180. Un solo evento suele ser el agente que se reconecta antes de que el colector notara que la conexión anterior se perdió. Eventos repetidos significan que dos hosts usan el mismo directorio de identidad, por ejemplo después de clonar una máquina virtual: revoque el nodo y enrole cada host con su propio token.

## Estado del colector

```bash
aztarn collector status
aztarn collector status --json
```

La vista muestra si el colector está listo y qué condición no se cumple, los agentes, las llamadas activas con su límite, la cola de escritura, el almacenamiento, la API con su certificado y sus tokens válidos, los nodos HEP y los eventos recientes. Un evento indica el valor medido y su umbral.

| Condición | Significado |
|---|---|
| `sink` | El almacenamiento no acepta escrituras |
| `write_queue` | La cola de escritura supera `observe.ready_queue_pct` |
| `agent_listener` | El puerto de agentes no está abierto |
| `storage_paused` | El espacio libre o el tamaño de los datos guardados llegó a su límite y la escritura está en pausa |

Las mismas condiciones las sirve `/readyz` en `observe.listen`, con 503 mientras alguna no se cumpla.

## Auditoría

Crear un token, revocar un agente y recargar la configuración se escriben en `state.dir/audit/`, con el usuario, el objetivo y el resultado. Cada registro lleva el hash del anterior, así se detecta un registro modificado o faltante; `aztarn collector status --diag` informa la verificación.

Una acción cuyo registro no puede escribirse se rechaza (AZ-1152). El colector nunca borra los archivos: al llegar a 16 archivos de 16 MiB rechaza nuevas acciones hasta que usted archive los más antiguos en otro lugar.
