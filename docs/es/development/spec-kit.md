---
title: Flujo de trabajo con Spec Kit
section: 12
status: complete
source_sha256: 560fc8f66310a8774f676f11756212ca09703fbd041f105cdcd89a13dda8e29f
---

# Flujo de trabajo con Spec Kit

Cada funcionalidad parte de una especificación y sigue el flujo de Spec Kit. La constitución (`docs/speckit/constitution.md`) rige sobre todas ellas.

1. **Especificar**: `specs/NNN-nombre/spec.md` con historias de usuario, requisitos funcionales (`FR-NNN`) y criterios de éxito.
2. **Aclarar**: se responden las preguntas abiertas y se registran en la especificación.
3. **Planificar**: `plan.md`, `research.md`, `data-model.md`, `contracts/` y `quickstart.md`, con una verificación de cada principio de la constitución.
4. **Tareas**: `tasks.md`, ordenado por historia de usuario, cada tarea con sus archivos.
5. **Analizar**: una revisión de coherencia entre especificación, plan y tareas.
6. **Implementar**: las tareas se realizan en orden y se marcan con `[X]`.

## Estado y cobertura de requisitos

Cada especificación tiene una línea `**Status**:`: `Draft`, `Planned`, `Implementing` o `Implemented`. Los identificadores de requisito se califican con su especificación, por ejemplo `012/FR-003`, y las pruebas los citan.

- Mientras una especificación está en `Implementing`, `make check` falla ante cualquiera de sus requisitos sin prueba, salvo los listados en `## Delivery Passes` para una pasada posterior.
- Cuando está en `Implemented`, todos los requisitos necesitan una prueba.
- Con `STRICT_REQ=1` (publicaciones), se exigen todos los requisitos de todas las especificaciones.

## Pasadas de entrega

Algunas funcionalidades se construyen en dos pasadas. La pasada de base aporta primero lo que otras funcionalidades necesitan; la pasada de finalización completa lo que depende de funcionalidades posteriores. La especificación enumera los requisitos de la pasada de finalización, de modo que la cobertura los informa como pendientes hasta entonces.
