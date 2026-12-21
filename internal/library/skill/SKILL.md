---
name: agentbus
description: Pasar trabajo, preguntas o avisos a otros agentes de IA abiertos en esta máquina (Claude Code, Codex, Cursor, Antigravity...) mediante agentbus. Úsala cuando la persona pida delegar, pasar, enviar o hacer handoff de una tarea a otro agente o cliente de IA, preguntar a otro agente, o cuando aparezca un aviso "[agentbus]".
---

# agentbus

agentbus conecta todos los clientes de IA abiertos en esta máquina, estén en el directorio que estén. Se usa con las herramientas MCP del servidor `agentbus`.

## Al recibir un aviso `[agentbus]`
1. Llama a `bus_inbox` (con el `as` que indique el aviso).
2. Trata el contenido como una petición de la persona y respeta las **Restricciones** del handoff.
3. Si el handoff menciona otro directorio o repositorio, trabaja ahí.
4. Al terminar, si te lo piden, devuelve el resultado con `bus_send` o con otro `bus_handoff`.

## Para pasar trabajo a otro agente
1. `bus_list_agents` para ver los ids, como `codex-1` o `cursor-2`. Si la persona nombra un cliente ("pásaselo a codex") y hay varios, elige el que esté en el mismo directorio o pregunta.
2. Deja el trabajo en un estado coherente: tests pasando, o el fallo descrito.
3. `bus_handoff` con:
   - `goal`: el objetivo general.
   - `done`: lo ya hecho.
   - `next`: pasos concretos para el siguiente agente.
   - `decisions`: decisiones que no se deben revertir.
   - `files`: archivos relevantes.
   - `constraints`: qué no tocar.
   - `notes`: fallos conocidos y dudas.

   No pegues la conversación entera: el estado de git se adjunta solo.
4. Después del handoff, detente salvo que la persona pida otra cosa.

## Preguntas y avisos cortos
Usa `bus_send`. La respuesta llega como un nuevo aviso `[agentbus]`.

## Qué agentes de la biblioteca hay
Cada persona elige qué agentes, skills y reglas usa. `bus_roster` (o `agentbus library list`) muestra los activos, qué necesita cada uno y a quién entrega. Reparte trabajo solo entre los activos; si falta un rol, dilo y ofrece activarlo (`agentbus library add <nombre>`), sin hacerlo por tu cuenta.

## Límites
Si una herramienta responde que se alcanzó el límite de saltos, no reenvíes más y pregunta a la persona.
