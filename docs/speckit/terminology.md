# Terminology

Aztarn speaks the language of telephony engineers. Terms follow the relevant standards (RFC 3261 SIP, RFC 3550 RTP/RTCP, RFC 3611 RTCP-XR, RFC 3326 Reason header, RFC 6076 SIP performance metrics, ITU-T E.411 and E.425 for ASR/NER, ITU-T G.107 E-model, ITU-T Q.850 release causes). This glossary is normative for code identifiers, UI strings, documentation and message catalogs. The Spanish column is the reference translation for the `es` catalog.

## Style rules

- Report measurements and observations, not judgments. Say "packet loss 4.8% (threshold 3%)", not "bad call".
- A finding is an observation produced by a rule with evidence. It is never presented as the root cause.
- Do not use: verdict, where it broke, problem, bad, good, broken, healthy, fault (unless proven), dead call, ghost call. Use the terms below.
- Thresholds are always shown next to the measured value that crossed them.
- Acronyms are kept in both languages (ASR, NER, PDD, MOS, SRD, SER, SEER).

## Diagnostics

| English | Español | Definition |
| --- | --- | --- |
| Call diagnostics | Diagnóstico de llamada | The set of measurements, findings and optional suggestions for a call |
| Analysis rule | Regla de análisis | A versioned, configurable test applied to a call or aggregate |
| Finding | Hallazgo | Output of a rule whose condition held, with measured value, threshold and evidence |
| Evidence | Evidencia | References to the messages, streams, reports or time ranges that support a finding |
| Severity: Info, Notice, Warning, Critical | Severidad: Información, Aviso, Advertencia, Crítica | Configurable per rule and scope |
| Analysis profile: Conservative, Standard, Strict, Custom | Perfil de análisis: Conservador, Estándar, Estricto, Personalizado | Preset set of enabled rules and thresholds |
| Assistance level: Off, Metrics only, Findings, Findings with suggestions | Nivel de asistencia: Desactivado, Solo métricas, Hallazgos, Hallazgos con sugerencias | How much interpretation the UI shows |
| Suggestion (possible cause, next check) | Sugerencia (causa posible, próxima verificación) | Curated, optional guidance attached to a finding |
| Acknowledge | Reconocer | Mark a finding as reviewed |
| Suppress (by rule and scope) | Suprimir (por regla y alcance) | Stop showing a finding type for a scope |
| Re-evaluate | Reevaluar | Recompute findings of a stored call with another profile, without changing stored data |
| Calls with active findings | Llamadas con hallazgos | Calls with at least one finding at or above the selected severity |

## Media path analysis

| English | Español | Definition |
| --- | --- | --- |
| Media path analysis | Análisis de la ruta de media | Side-by-side comparison of measurements at each observation point and RTCP reports, per leg and direction |
| Observation point | Punto de observación | A node where packets are captured (agent) or reported (HEP source) |
| Segment | Tramo | The path between two consecutive observation points, or beyond the last one |
| First segment with observed degradation | Primer tramo con degradación observada | The earliest segment where a measurement crosses its threshold; an observation, not a conclusion |
| Network measurement | Medición de red | Values computed from captured packets at an observation point |
| Endpoint report | Reporte del extremo | Values reported by an endpoint through RTCP or RTCP-XR |

## Media metrics

| English | Español | Definition |
| --- | --- | --- |
| Stream | Flujo (stream) | RTP packets of one SSRC in one direction |
| One-way media | Media unidireccional | Media observed in only one direction after answer, excluding negotiated hold or inactive |
| No media | Sin media | No RTP observed in either direction after answer |
| Packet loss / burst loss | Pérdida de paquetes / pérdida en ráfaga | From sequence gaps (RFC 3550) |
| Interarrival jitter | Jitter entre llegadas | As defined by RFC 3550 |
| Round-trip time (RTT) | Tiempo de ida y vuelta (RTT) | From RTCP LSR and DLSR |
| R-factor, MOS (estimated, E-model) | Factor R, MOS estimado (modelo E) | ITU-T G.107; marked as estimated when not reported by RTCP-XR |
| Silence period | Período de silencio | Gap in RTP longer than the configured threshold, distinct from loss |
| Early media | Media temprana | Media before the final 2xx response |

## Signaling and session metrics

| English | Español | Definition |
| --- | --- | --- |
| Post-dial delay (PDD) / Session Request Delay (SRD) | Retardo post-marcación (PDD) / SRD | Time from INVITE to first ringing or answer indication (RFC 6076 SRD) |
| Session Disconnect Delay (SDD) | Retardo de desconexión (SDD) | Time from BYE to its final response (RFC 6076) |
| Answer-Seizure Ratio (ASR) | ASR | Answered attempts over total attempts (ITU-T E.411) |
| Network Effectiveness Ratio (NER) | NER | Attempts answered or rejected by the user (busy, no answer, decline) over total attempts (ITU-T E.411/E.425). In SIP: answered, 480, 486, 600 and 603, and 408, 487 or no final answer after 180 or 183 |
| Session Establishment Ratio (SER) | SER | Answered attempts over those that were not redirected (RFC 6076) |
| Session Establishment Effectiveness Ratio (SEER) | SEER | Answered, 480, 486, 600 and 603 over those that were not redirected (RFC 6076) |
| Average Call Duration (ACD) | ACD | Mean duration of answered calls |
| Release initiator | Origen de la liberación | The side that sent BYE or CANCEL, or the element that rejected the call |
| Release cause | Causa de liberación | SIP status, Reason header (RFC 3326) and Q.850 cause |
| ACK timeout pattern | Patrón de timeout de ACK | 2xx retransmissions without ACK followed by session termination |
| Retransmission | Retransmisión | Repeated request or response per RFC 3261 timers |
| SDP / Contact address mismatch | Inconsistencia de direcciones SDP/Contact | Address announced in SDP or Contact differs from the observed source (possible NAT traversal issue) |
| Codec negotiation failure | Falla de negociación de códec | 488 or 606 after an offer, or no common payload type |
| Hold / resume | Espera / reanudación | Direction attributes sendonly, recvonly, inactive |
| Clock offset correction | Corrección de desfase de reloj | Adjustment applied to a node's timestamps, measured or estimated |

## Product terms

| English | Español |
| --- | --- |
| Call flow (ladder diagram) | Diagrama de flujo SIP (callflow) |
| Leg | Leg |
| Correlation group, deterministic link, probable link | Grupo de correlación, vínculo determinístico, vínculo probable |
| Trunk, node, tenant | Troncal, nodo, tenant |
| Live monitoring | Monitoreo en vivo |
| Live audio monitoring | Monitoreo de audio en vivo |
| On-demand RTP capture | Captura RTP bajo demanda |
| Evidence package (capture file, call flow, report) | Paquete de evidencia |
| Quality heatmap | Mapa de calidad |
| Baseline comparison (same weekday and time) | Comparación con línea de base |
| Deep search | Búsqueda profunda |
| Saved search | Búsqueda guardada |
| API token; owner of a token | Token de API; titular de un token |
| Account; role; permission; limits (tenants, trunks and nodes of a person or a token) | Cuenta; rol; permiso; límites |
| Second factor; recovery code | Segundo factor; código de recuperación |
| Single sign-on (SSO); provider; mapping of a group; trial sign-in | Inicio de sesión único (SSO); proveedor; asignación de un grupo; ingreso de prueba |
| Administrative record (audit log) | Registro administrativo (registro de auditoría) |
| Access record (who searched or read what; separate from the audit of administrative actions) | Registro de accesos |
| Alert rule; alert; active alert | Regla de alerta; alerta; alerta activa |
| Silence (stop the notifications of some alerts for a time) | Silencio; silenciar |
| Destination (of alerts); notification; reminder; test | Destino (de alertas); notificación; recordatorio; prueba |
| Window; duration to start; duration to recover | Ventana; duración para iniciar; duración para recuperarse |
| Periodic signal (Aztarn is running) | Señal periódica (Aztarn está en funcionamiento) |
| Enrollment | Enrolamiento |
