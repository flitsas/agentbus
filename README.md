# agentbus

Conecta **todos los clientes de IA de tu máquina**, sea cual sea el directorio en que estén (Claude Code, Codex, Cursor, Antigravity, o cualquiera que añadas), para que:

1. **Se pasen trabajo con contexto.** Un agente hace un *handoff* a otro y el otro continúa la tarea.
2. **Compartan una única biblioteca de skills y agentes.** Una skill escrita una vez está disponible en todos los clientes.

Cada persona del equipo lo instala con un comando y, a partir de ahí, **no tiene que ejecutar nada más**: sigue escribiendo `claude`, `codex` o `agy` como siempre.

```
 terminal 1 (~/proyecto-a)          terminal 2 (~)                  Cursor IDE
 $ claude                            $ codex                          (gráfico)
 ┌──────────────────┐ bus_handoff  ┌──────────────────┐            ┌────────────┐
 │ claude-1         │ ───────────► │ codex-1          │ ◄───────── │ cursor-1   │
 │ "pásale los      │              │ [agentbus] 1     │ bus_send   │ (pasivo)   │
 │  tests a codex"  │              │ mensaje → inbox  │            │            │
 └──────────────────┘              └──────────────────┘            └────────────┘
          \_____________ ~/.agentbus (buzones + biblioteca) _____________/
```

## Instalación en cada máquina

Cada persona del equipo lo hace **una sola vez** en cada equipo. Son unos cinco minutos.

### 1. Requisitos

- **Cuenta de GitHub con acceso a la organización `flitsas`**, en concreto a dos repos privados: https://github.com/flitsas/agentbus (el programa) y https://github.com/flitsas/flitai (la biblioteca del equipo). Si no los ves, pide acceso.
- **GitHub CLI (`gh`)**, con sesión iniciada:

  | Sistema | Instalar `gh` |
  |---|---|
  | Windows | `winget install --id GitHub.cli` (luego abre una terminal nueva) |
  | macOS | `brew install gh` |
  | Fedora | `sudo dnf install gh` |
  | Ubuntu / Debian | `sudo apt install gh` |

  ```bash
  gh auth login        # GitHub.com → HTTPS → iniciar sesión en el navegador
  gh auth status       # debe mostrar tu cuenta
  ```
- **git.** En Windows: `winget install --id Git.Git`. En macOS viene con `xcode-select --install`. En Linux, el paquete `git`.
- **Los clientes de IA que uses**: Claude Code, Codex, Cursor o Antigravity. Pueden instalarse antes o después de agentbus: los que aparezcan más tarde se conectan solos.
- **Para el MCP de Azure DevOps**: Node.js 20 o superior y Azure CLI con la sesión iniciada (`az login`).

### 2. Instalar

**Linux y macOS**
```bash
# Busca el GitHub CLI de verdad (puede haber otro programa llamado "gh" antes en el PATH)
for g in "$(command -v gh)" /usr/bin/gh /usr/local/bin/gh /opt/homebrew/bin/gh /home/linuxbrew/.linuxbrew/bin/gh; do
  [ -x "$g" ] && "$g" --version 2>/dev/null | grep -q '^gh version' && break
done
"$g" release download --repo flitsas/agentbus --pattern install.sh -O - | sh
```
Si tu `gh` está en otra ruta, usa esa ruta en el último comando y fíjala para el instalador con `AGENTBUS_GH=/ruta/a/gh` delante del `| sh` (por ejemplo: `... -O - | AGENTBUS_GH=/ruta/a/gh sh`).

**Windows** (PowerShell normal, sin administrador)
```powershell
Set-ExecutionPolicy -Scope CurrentUser RemoteSigned    # una vez: permite cargar el perfil de PowerShell
gh release download --repo flitsas/agentbus --pattern install.ps1 --dir $env:TEMP --clobber
powershell -ExecutionPolicy Bypass -File "$env:TEMP\install.ps1"
```
Recomendado en Windows: activa el **Modo de desarrollador** (Configuración → Sistema → Para programadores) para que la biblioteca use enlaces simbólicos. Sin él también funciona, con junctions y copias.

El instalador también trae la **biblioteca del equipo** (`flitsas/flitai`) a `~/.flitAi` y la conecta a todos tus clientes. No hay que clonar nada a mano. Si ya tenías una biblioteca local con contenido propio, no la toca: `agentbus doctor` te lo indicará.

### 3. Comprobar

1. **Abre una terminal nueva**: la integración de shell solo se carga en las terminales que abras a partir de ahora.
2. Ejecuta `agentbus doctor`. Todo debería aparecer con ✓.
3. **Cierra y vuelve a abrir los clientes que ya tuvieras abiertos**, también los IDE (Cursor, Antigravity, VS Code con Claude), para que carguen el MCP y los hooks.

### 4. Probarlo

Abre dos clientes, por ejemplo `claude` en una terminal y `agy` en otra, y pídele a uno:

> "Envíale un saludo a agy-1 por agentbus."

`agentbus agents` muestra quién está conectado y con qué id. El otro agente responderá en unos segundos.

### Si algo falla

| Síntoma | Solución |
|---|---|
| `release not found`, `HTTP 404` o `Could not resolve to a Repository` | Tu cuenta de `gh` no tiene acceso al repo. Revisa `gh auth status` y pide acceso a la organización. |
| `agentbus: command not found` | Abre una terminal nueva. En Linux y macOS, comprueba que `~/.local/bin` esté en el `PATH`. |
| Windows: "la ejecución de scripts está deshabilitada" | Ejecuta `Set-ExecutionPolicy -Scope CurrentUser RemoteSigned` y abre una terminal nueva. |
| Hay otro programa llamado `gh` antes en el `PATH` (`ModuleNotFoundError`, `from git import Repo`...) | Ese `gh` no es el GitHub CLI. El comando de instalación de arriba lo detecta y usa el de verdad (`/usr/bin/gh`, Homebrew...); si está en otra ruta, fíjala con `AGENTBUS_GH=/ruta/a/gh`. agentbus lo encuentra solo al actualizarse. |
| `doctor` dice que la biblioteca "no es el repo del equipo" | Tenías una biblioteca local con contenido propio. `agentbus library clone` la aparta a `~/.flitAi.local-<fecha>` y trae la del equipo. |
| `doctor` muestra un error en la actualización de la biblioteca | Normalmente son commits o cambios tuyos sin subir en `~/.flitAi`. Súbelos con un PR o descártalos, y ejecuta `agentbus library sync`. |
| Un mensaje tarda en llegar | `agentbus trace <agente>` muestra por qué se retuvo. |
| Algo no se ve en un cliente | `agentbus doctor` indica qué falta y cómo arreglarlo. |

Para desactivarlo en una sola terminal: `AGENTBUS_DISABLE=1`. Para quitarlo del todo: `agentbus uninstall`.

### Qué hace el instalador

1. Descarga el binario de tu plataforma y **verifica su SHA-256**.
2. Lo pone en el `PATH`: `~/.local/bin` en Linux y macOS, `%LOCALAPPDATA%\agentbus\bin` en Windows.
3. Ejecuta `agentbus install`.

`agentbus install` configura de forma **global** (a nivel de usuario) cada cliente que detecte:

| | Qué hace |
|---|---|
| **MCP** | Registra el servidor `agentbus` en la configuración de usuario de cada cliente. |
| **Hooks** | Avisan al bus de cuándo el agente termina un turno, para entregarle mensajes solo cuando es seguro. |
| **Shell** | Añade funciones `claude`, `codex`, `cursor-agent`, `agy`… en bash, zsh, fish y PowerShell. Si la sesión es interactiva se conectan al bus; si no (`claude -p`, `codex exec`, scripts), lanzan el cliente tal cual. |
| **Biblioteca** | Enlaza skills, agentes, comandos y reglas, y registra los MCP de la biblioteca en todos los clientes. |

**Todo se mantiene solo.** No hace falta volver a ejecutar `install` cuando aparece algo nuevo:

| Qué cambia | Qué hace agentbus |
|---|---|
| Instalas otro cliente soportado (Codex, Cursor, Antigravity…) | Lo conecta: MCP de agentbus, hooks, skills, agentes, reglas y MCP de la biblioteca |
| El equipo define un cliente nuevo en `<biblioteca>/clients/<id>.json` | Lo mismo, y además crea su función de shell, que se aplica en las terminales nuevas |
| El equipo cambia la biblioteca (un merge en `flitsas/flitai`) | La trae sola en segundo plano (cada 4 horas) y la propaga a todos los clientes |
| Cambias algo en tu copia de la biblioteca | Lo propaga a todos los clientes |
| Un proyecto tiene carpeta `.flitai/` | Enlaza sus agentes, skills, comandos y reglas en los clientes que abras ahí (ver [Carpeta .flitai de cada proyecto](#carpeta-flitai-de-cada-proyecto)) |
| Sale una versión nueva de agentbus | La instala sola, en segundo plano (se comprueba cada 15 minutos) |
| Se acumulan mensajes | Borra los leídos con más de 30 días y los agentes ya cerrados (una vez al día) |

Se comprueba cada vez que abres un cliente desde la terminal y cada vez que arranca una sesión de cualquier cliente ya conectado, también en los IDE, porque todos lanzan `agentbus mcp`. En ese segundo caso lo hace en segundo plano y como mucho cada 30 segundos.

Los clientes que descartaste con `install --clients` no se tocan. Las configuraciones se escriben de forma atómica, así que un cliente nunca lee un archivo a medias.

**Actualización automática:** al abrir un cliente, agentbus comprueba en segundo plano si hay un release más nuevo (cada 15 minutos, y solo pide la etiqueta, así que es una llamada ligera). Si lo hay, lo descarga, verifica su suma SHA-256, reemplaza el binario y vuelve a aplicar la instalación. Nunca baja de versión ni retrasa al cliente que se está abriendo. El resultado queda en `~/.agentbus/update.log` y en `agentbus doctor`. En repos privados usa la sesión de `gh` de cada persona.

Cada cuánto se comprueba se elige con `agentbus autoupdate` (menú interactivo) o directamente: `agentbus autoupdate 30m` (15m, 30m, 1h, 3h, 6h, 24h o cualquier duración) y `agentbus autoupdate off` para actualizar solo a mano. La elección se guarda en `~/.agentbus/config.json` y las variables `AGENTBUS_UPDATE_INTERVAL` y `AGENTBUS_NO_AUTOUPDATE=1` tienen prioridad sobre ella. Con la actualización desactivada no se instala nada, pero se sigue comprobando y `agentbus doctor` avisa cuando hay una versión nueva, para actualizar con `agentbus update`.

Mantenimiento:
- `agentbus update` actualiza ya al último release.
- `agentbus autoupdate` elige cada cuánto se actualiza solo (15m–24h, u `off`).
- `agentbus clean [--days 30]` borra ya los mensajes leídos con más de esos días y los agentes cerrados (`--days 0`: todos los leídos; `--all`: también los pendientes sin leer).
- `agentbus doctor` revisa que todo esté en orden.
- `agentbus uninstall` deshace la instalación. Tus skills y agentes quedan como copias reales en cada cliente.
- Para desactivarlo solo en una terminal: `AGENTBUS_DISABLE=1`.

## Uso

Abre tus clientes en las terminales y carpetas que quieras y pídeles cosas como:

> "Haz un handoff a codex-1 para que escriba los tests e2e de lo que acabamos de hacer."
>
> "Pregúntale a cursor-1 si ya terminó el componente de login."

La skill `agentbus` y el servidor MCP le enseñan al agente cómo hacerlo. Cuando el destinatario está libre, recibe un aviso `[agentbus] ...`, lee su bandeja (`bus_inbox`) y continúa con la tarea.

```bash
agentbus agents                        # quién está conectado (id, cliente, estado, carpeta)
agentbus send codex-1 "revisa el PR"   # escribir a un agente como persona
agentbus inbox codex-1 | agentbus log codex-1
AGENTBUS_NAME=front claude             # elegir el id en lugar de claude-N
```

**Herramientas MCP que ve cada IA:**
- `bus_list_agents`
- `bus_handoff` (objetivo, hecho, siguiente, decisiones, archivos, restricciones y estado de git)
- `bus_send`
- `bus_inbox`
- `bus_history`
- `bus_whoami`

### Cómo recibe los mensajes cada cliente

| Modo | Cuándo | Cómo |
|---|---|---|
| **Envuelto con hooks** | Abierto desde la terminal: Claude Code, Codex, Cursor CLI (`agent`, `cursor-agent`), Antigravity CLI (`agy`) | Escribe el aviso en su entrada cuando un hook confirma que el turno terminó. Nunca escribe sobre un diálogo de permisos ni sobre lo que estés tecleando. |
| **Pasivo** | Abierto sin agentbus: Claude Code en otra terminal o en el IDE, Cursor IDE, Antigravity IDE, o un cliente lanzado sin la función de shell | Se registra solo con sus hooks. Si está **parado en una terminal**, un vigilante escribe el aviso en ella por ti (solo cuando un hook confirma que está libre y el cliente sigue en primer plano; se desactiva con `AGENTBUS_NO_TTY_INJECT=1`). Si no, el aviso entra al empezar tu siguiente mensaje, o al terminar el turno en curso (el agente sigue una vez para leerlo). Y si está parado en un IDE gráfico, agentbus muestra una **notificación del sistema** para que le escribas "revisa el bus". |
| **Solo aviso** | Clientes sin hooks | Cambia el título de la terminal y suena la campana. Pídele "revisa el bus" o usa `--delivery heuristic`. |

En la terminal, el aviso se escribe 1-2 segundos después de llegar si el agente está libre. Cuenta como libre también tras un comando local (`/ide`, `/model`), una línea vacía o una interrupción con Esc, que no lanzan hooks: pasados 4 segundos sin actividad. Antigravity CLI no lanza ningún hook al abrirse: si la carpeta es de confianza para él, se da por libre a los 3 segundos; si no, tras su primer turno. Mover el ratón sobre la terminal no cuenta como actividad.

Si un mensaje tarda, `agentbus trace <agente>` muestra sus cambios de estado y por qué se retuvo.

Un agente parado en un **IDE gráfico** no se puede despertar desde fuera: ningún IDE permite escribir en su chat. Por eso la notificación (`notify-send` en Linux, Centro de notificaciones en macOS, aviso de Windows). Para quitarla: `AGENTBUS_NO_DESKTOP=1`. En cambio, un cliente parado **en una terminal** sí se puede despertar: el vigilante (`agentbus watch`, se lanza solo) escribe el aviso en su terminal como si lo hubieras tecleado. Nunca escribe si el cliente está ocupado, esperando un permiso o en segundo plano, ni repite un aviso que ya dio un hook; en Windows no hay terminal escribible (ConPTY), así que ahí sigue la notificación.

**Límite anti-bucles:** una cadena agente→agente puede tener como mucho 8 saltos (`AGENTBUS_MAX_HOPS`). Cuando una persona escribe, la cuenta vuelve a cero.

**Identidad:** cada agente se identifica por el árbol de procesos, así que funciona aunque varios compartan carpeta. Por ejemplo, tres clientes abiertos en `~`.

## Biblioteca compartida de skills y agentes

```
~/.flitAi/                      (Windows: %USERPROFILE%\.flitAi · configurable, ver "Dónde guardarla")
├── skills/<nombre>/SKILL.md    estándar Agent Skills → se ENLAZA en cada cliente
│   └── scripts/…               scripts que usa esa skill
├── agents/<nombre>.md          subagentes → se ENLAZAN (Claude, Cursor) o se GENERA agent.json (Antigravity)
├── commands/<nombre>.md        comandos /nombre → Claude, Cursor, Codex (prompts) y Antigravity (workflows)
├── rules/*.md                  reglas globales → bloque en ~/.claude/CLAUDE.md, ~/.codex/AGENTS.md y ~/.gemini/GEMINI.md
├── scripts/                    ejecutables → se añaden al PATH de tu terminal
├── mcp/<nombre>.json           servidores MCP → se registran en todos los clientes (ver "Servidores MCP globales")
└── clients/*.json              definiciones de clientes del equipo
```

- **Reglas:** se insertan como un bloque marcado dentro de cada archivo de instrucciones globales. Lo que tú hayas escrito en esos archivos no se toca, y el bloque se regenera al sincronizar. Cursor guarda sus reglas de usuario en su configuración interna, no en un archivo, así que no las recibe: usa skills o los `AGENTS.md` del proyecto.
- **Scripts:** en Linux y macOS se marcan como ejecutables automáticamente. El cambio del `PATH` se aplica en las terminales nuevas.

### La biblioteca del equipo: `flitsas/flitai`

La biblioteca de cada máquina es un clon del repo del equipo. agentbus lo gestiona solo:

- **Al instalar**, lo clona en `~/.flitAi` si tu biblioteca está vacía (solo con la estructura que crea agentbus). Si tiene contenido tuyo, no la toca y `agentbus doctor` te avisa. En máquinas ya instaladas, lo hace la primera vez que abres un cliente después de actualizarse.
- **Cada 4 horas**, al abrir un cliente, trae los cambios en segundo plano (`git pull --ff-only`) y los enlaza en todos los clientes. Lo que se mergea en el repo llega a todo el equipo el mismo día. Para tenerlo ya: `agentbus library sync`.
- **Nunca mezcla ni descarta nada tuyo.** Si tienes commits o cambios locales que impiden el pull, no hace nada y lo indica en `agentbus doctor`. El resultado de la última comprobación queda en `~/.agentbus/library.log`.
- **Usa la sesión de `gh` de cada persona**, igual que las actualizaciones de agentbus. No hace falta configurar claves SSH ni tocar la configuración de git.

Para proponer un cambio (una skill, un agente, una regla...), trabaja en `~/.flitAi` como en cualquier repo: crea una rama, haz commit, `git push` y abre un PR (si `git push` te pide usuario y contraseña, ejecuta una vez `gh auth setup-git`). Mientras estés en tu rama, tus clientes usan su contenido y agentbus trae los cambios de esa rama. Al terminar, vuelve a `main`.

Variables: `AGENTBUS_NO_LIBRARY_UPDATE=1` desactiva el clonado y la actualización automáticos. `AGENTBUS_LIBRARY_REPO=org/repo` usa otro repo en esta máquina (`none`: ninguno).

### Dónde guardarla

Por defecto (en los binarios del equipo) la biblioteca está en `~/.flitAi`; compilado sin `LIBRARY` usa `~/.agentbus/library`. En cualquier caso puedes ponerla donde quieras, con una ruta distinta en cada sistema operativo:

```bash
agentbus library path                              # ver dónde está y de dónde sale la ruta
agentbus library path ~/IA/biblioteca              # moverla en ESTA máquina (mueve el contenido y re-enlaza)
agentbus library path 'C:\IA\biblioteca' --os windows   # solo guardar la ruta para Windows
agentbus library path ~/Documents/IA --os darwin   # ...o para macOS
agentbus library path ~/IA --os default            # para cualquier sistema sin ruta propia
```

La ruta se guarda en `~/.agentbus/config.json`. Si compartes ese archivo, por ejemplo en tus dotfiles, cada sistema usa la suya:

```json
{ "library": { "linux": "~/IA/biblioteca", "darwin": "~/Documents/IA", "windows": "C:\\IA\\biblioteca" } }
```

Prioridad: la variable `AGENTBUS_LIBRARY`, luego `config.json` y por último la ruta por defecto. En una instalación nueva se puede elegir directamente con `agentbus install --library ~/IA/biblioteca`, o con `AGENTBUS_LIBRARY=...` delante del instalador. Si la ruta destino ya tiene contenido (por ejemplo, un repo clonado), se usa tal cual y la biblioteca anterior no se toca.

### Comandos

```bash
agentbus library                      # estado: qué hay y en qué clientes está expuesto
agentbus library import claude        # pasa a la biblioteca las skills/agentes que ya tenías en Claude
agentbus library import agy           # ...o en Antigravity (agent.json → Markdown)
agentbus library clone                # usar la biblioteca del equipo (el instalador ya lo hace si la tuya está vacía)
agentbus library clone otra-org/otro-repo   # ...o cualquier otro repo (org/repo de GitHub o URL git)
agentbus library sync                 # traer ya los cambios del repo y volver a enlazar
agentbus library list                 # qué hay, qué tienes activo y sus relaciones
agentbus library select               # elegir qué usas tú (ver "Elegir qué usas")
```

Cómo se comporta:
- **Las skills son portables tal cual**, porque todos los clientes usan `SKILL.md`, así que se enlazan.
- **Los agentes no son portables:** cada cliente usa su propio formato. La biblioteca guarda un solo Markdown y agentbus lo enlaza donde el formato coincide (Claude, Cursor) y lo traduce donde no (Antigravity). Las herramientas de Claude (`Read`, `Grep`, `Bash`…) se traducen a las de Antigravity, o puedes fijarlas con `antigravity-tools:`.
- **Nunca sobrescribe archivos tuyos.** Si un nombre ya existe en un cliente, lo reporta como conflicto y te sugiere `library import`.
- **`import` guarda los originales** en `~/.agentbus/backup/`.
- **En Windows** usa enlaces simbólicos si está activo el Modo de desarrollador; si no, *junctions* para las skills y copias para los agentes, que se actualizan solas.
- Cada vez que abres un cliente, la biblioteca se vuelve a sincronizar, así que lo que añadas aparece sin ejecutar nada.

### Elegir qué usas

Por defecto se enlaza **toda** la biblioteca. Cada persona puede quedarse con una parte. Lo más cómodo es el menú:

```bash
agentbus library select
```

1. **Elige para qué la usas:** todo, una preselección del equipo (Desarrollo, Diseño…) o empezar de cero. Si ya tenías una selección propia, aparece la primera.
2. **Ajusta la lista**, que ya sale marcada, y guarda con Enter. Debajo se ve para qué sirve cada elemento, de quién depende y quién depende de él.

| Tecla | Qué hace |
|---|---|
| ↑ ↓ | moverse (también Re Pág, Av Pág, Inicio y Fin) |
| Espacio | marcar o desmarcar |
| Enter | elegir en el primer paso; guardar en el segundo |
| `f` | activar el elemento y el resto de su flujo |
| `a` | marcar todo, o nada si ya lo estaba |
| Esc | volver al primer paso sin perder lo marcado; desde ahí, salir |
| `q` | salir sin guardar |

También se puede hacer sin menú, por preselección, categoría o nombre, o combinándolos:

```bash
agentbus library select --preset diseno             # una preselección del equipo
agentbus library select --preset desarrollo --except tarhos
agentbus library add --preset diseno                # añadirla a lo que ya tienes (remove --preset la quita)
agentbus library select desarrollo adiris anna      # solo la categoría desarrollo, y además adiris y anna
agentbus library select desarrollo --except albert  # una categoría menos algo
agentbus library select --except devops             # todo menos una categoría
agentbus library select --all                       # volver a todo
agentbus library add adiris [--flow]                # activar algo más (--flow: con el resto de su flujo)
agentbus library remove tarhos                      # desactivar algo
agentbus library flow [adiris]                      # añadir el resto del flujo de adiris (o de todo lo activo)
agentbus library deps jiwoon                        # de quién depende y quién depende de él
agentbus library list [diseno] [--active]           # la biblioteca con lo activo marcado
```

- **Es personal.** Se guarda en `roster`, dentro de `~/.agentbus/config.json`; no cambia el repo de la biblioteca ni lo que usan los demás:
  ```json
  { "roster": { "presets": ["desarrollo"], "include": ["agent:jason"], "exclude": ["agent:albert"] } }
  ```
- **Se aplica al momento** en todos los clientes: enlaza lo elegido y quita lo demás (nunca de la biblioteca). Las sesiones ya abiertas pueden no verlo hasta que las reinicies.
- **Las preselecciones y las categorías siguen vivas:** si el equipo añade algo a una que elegiste, te llega. Quitar una categoría desactiva lo suyo, salvo las reglas que comparte con otras categorías que sigues usando.
- **Avisa, no obliga.** Al elegir, muestra lo que falta: lo imprescindible (`adiris` sin la skill `diseno-interfaces`) y los cortes del flujo (`adiris` sin `jiwoon`). Siempre guarda lo que pediste. Lo que una preselección deja fuera del flujo es a propósito y no se avisa.
- **`flow` avanza un paso** en cada sentido (a quién entrega y quién le entrega) más lo imprescindible de todos ellos. No activa el equipo entero por la cadena; repítelo para seguir.
- **Si un nombre coincide** con una categoría o con otro tipo, concreta: `agent:x`, `skill:x`, `command:x`, `rule:x` o `category:x`.
- **Los agentes de IA lo ven** con la herramienta `bus_roster` o con `agentbus library list`, para repartir trabajo solo entre los activos.
- **Codex** no recibe agentes de la biblioteca: para él solo cuentan skills, comandos y reglas. Los scripts, los servidores MCP y las carpetas `.flitai` de los proyectos quedan fuera de la selección, y la skill `agentbus` siempre está activa.

**Preselecciones.** Reúnen todo lo que hace falta para un tipo de trabajo. Las define el equipo en `presets.json`, en la raíz de la biblioteca, y salen en el menú en ese orden:

```json
[
  {
    "name": "diseno",
    "title": "Diseño",
    "description": "Marca, piezas gráficas y maquetas de interfaz, sin programar",
    "categories": ["diseno"],
    "include": ["agent:anna"],
    "exclude": ["agent:caleb"]
  }
]
```

Una preselección suele abarcar varias categorías, aunque se llame como una de ellas: `select desarrollo` es solo la categoría y `select --preset desarrollo`, la preselección. Si `presets.json` no se puede leer o ya no contiene la que elegiste, se enlaza todo y se avisa, para que nadie se quede sin sus agentes.

Las categorías y las relaciones se escriben en el frontmatter de cada agente, skill, comando o regla. Las tres claves son opcionales y admiten uno o varios valores:

```markdown
---
name: adiris
description: Define la experiencia y dirección visual...
category: [diseno, desarrollo]
needs: [diseno-interfaces]
next: [jiwoon]
---
```

| Clave | Significado |
|---|---|
| `category` | Grupos a los que pertenece. No distingue mayúsculas ni tildes |
| `needs` | Lo imprescindible para que haga su propio trabajo |
| `next` | A quién entrega: el siguiente del flujo |

Cada relación se escribe una sola vez y agentbus calcula la inversa: con `next: [jiwoon]` en `adiris`, `deps jiwoon` ya dice que recibe de `adiris`.

La identidad de un elemento es su `name` (sin él, el nombre del archivo), no su ruta. La biblioteca puede agrupar archivos en subcarpetas (`agents/diseno/adiris.md`, `skills/ui/<nombre>/SKILL.md`): se publican planos, porque no todos los clientes recorren subcarpetas. Si dos elementos del mismo tipo comparten nombre, se usa el menos anidado y se avisa.

## Carpeta .flitai de cada proyecto

La biblioteca es para lo que sirve en cualquier proyecto. Lo propio de un proyecto (agentes que conocen su dominio, reglas de negocio, comandos y skills) va **en el repo del proyecto**, en una carpeta `.flitai/` con el mismo formato que la biblioteca. Se escribe una sola vez y la usan todos los clientes:

```
<proyecto>/.flitai/
├── skills/<nombre>/SKILL.md    skills del proyecto
├── agents/<nombre>.md          subagentes (frontmatter name, description, tools)
├── commands/<nombre>.md        comandos /nombre
└── rules/<nombre>.md           reglas del proyecto
```

```bash
agentbus project init     # crea .flitai/ en la raíz del repo, con un README
agentbus project          # estado: qué hay enlazado en cada cliente
agentbus project sync     # enlazar ya (también se hace solo)
```

Cómo funciona:
- **Se sube con el repo** como cualquier otro cambio, así que quien clona el proyecto lo recibe.
- **Al abrir un cliente en el proyecto o en una subcarpeta**, agentbus pone cada elemento en la carpeta de proyecto de cada cliente:

  | Cliente | Skills | Agentes | Comandos | Reglas |
  |---|---|---|---|---|
  | Claude Code | `.claude/skills` | `.claude/agents` | `.claude/commands` | `.claude/rules` |
  | Cursor (IDE y CLI) | `.agents/skills` | `.cursor/agents` | `.cursor/commands` | `.cursor/rules/*.mdc` |
  | Antigravity (IDE y `agy`) | `.agents/skills` | `.agents/agents` | `.agents/workflows` | `.agents/rules` |
  | Codex | `.agents/skills` | — | — | — |

  Skills, agentes y comandos se enlazan. Las reglas, y los agentes de Antigravity, se generan con el formato que espera cada cliente.
- **No ensucia el repo.** Lo generado se apunta en `.git/info/exclude` (no se toca `.gitignore`), así que `git status` solo muestra `.flitai/`. Funciona también en worktrees.
- **Nunca pisa archivos del proyecto.** Si ya existe, por ejemplo, un `.claude/agents/<nombre>.md` propio con el mismo nombre, lo deja y lo indica en `agentbus project` y en `agentbus doctor`.
- **Reglas:** sin frontmatter se aplican siempre. Con `globs`, solo al trabajar con esos archivos:
  ```markdown
  ---
  description: Cálculo de precios
  globs: src/billing/**, src/prices/**
  ---
  Los precios se calculan siempre en PricingService.
  ```
- **Codex** solo recibe las skills: no tiene reglas por carpeta (usa `AGENTS.md`) y sus agentes usan otro formato. Lo que deba ver Codex va en el `AGENTS.md` del repo.
- **Confianza:** Claude Code y el CLI de Cursor solo cargan lo de un proyecto si confías en su carpeta. La primera vez que los abres ahí te lo preguntan.
- **En los IDE**, si abres un proyecto por primera vez y algo de `.flitai/` no aparece, recarga la ventana: los enlaces se crean al arrancar la sesión.

`AGENTS.md` y `CLAUDE.md` siguen siendo el sitio para las instrucciones generales del repo. `.flitai/` es para lo que cada cliente guarda en su propia carpeta.

## Servidores MCP globales

Cada servidor MCP se define **una sola vez** en `<biblioteca>/mcp/<nombre>.json`, y agentbus lo registra en la configuración de usuario de todos los clientes instalados: `claude mcp add-json --scope user`, `~/.cursor/mcp.json`, `config.toml` de Codex y `~/.gemini/config/mcp_config.json`. Queda disponible en cualquier proyecto.

```json
// ~/.flitAi/mcp/azure-devops.json
{
  "description": "Azure DevOps (oficial de Microsoft). Usa la sesión de az login de cada persona.",
  "command": "npx",
  "args": ["-y", "@azure-devops/mcp@2.11.1", "MiOrganizacion", "-a", "azcli",
           "-d", "core", "work", "work-items", "repositories", "pipelines", "wiki"],
  "requires": ["node", "az"]
}
```

| Campo | Para qué |
|---|---|
| `command`, `args`, `env` | servidor local (stdio). Admiten `${env:NOMBRE}`, `${env:NOMBRE\|por defecto}` y `${secret:NOMBRE}` |
| `url`, `headers` | servidor remoto (HTTP). Se registra tal cual y cada cliente hace su propio login (OAuth). No admite `${...}` |
| `clients` | solo estos clientes, p. ej. `["claude", "cursor"]` (por defecto, todos) |
| `requires` | programas que necesita; `agentbus doctor` avisa si faltan |
| `disabled` | `true` para quitarlo de todos los clientes sin borrar el archivo |
| `description` | para las personas |

Cómo funciona:
- **Los servidores locales se registran como `agentbus mcp-exec <nombre>`.** Al arrancar, agentbus lee la definición, resuelve variables y secretos y lanza el servidor real. Ventajas:
  - Los tokens nunca quedan escritos en la configuración de ningún cliente.
  - Un cambio de versión en la biblioteca llega a todos los clientes sin tocar nada más.
  - `npx`, `node` y similares se encuentran aunque la app gráfica no herede el `PATH`: busca también en Homebrew, Volta, fnm, etc.
- **Fija las versiones** (`@2.11.1`, no `@latest`) para que todo el equipo use exactamente la misma.
- **Solo toca los servidores que gestiona.** Si ya tienes uno con el mismo nombre configurado a mano, lo reporta como conflicto y no lo pisa. `agentbus doctor` también avisa de servidores duplicados con otro nombre y de los configurados por proyecto, que en Claude Code tienen prioridad sobre el global.
- **Borrar el archivo de la biblioteca lo quita de todos los clientes**, salvo que alguien haya modificado la entrada a mano. Un archivo con errores no borra nada: sus entradas se quedan como estaban hasta que se corrija.
- **Pocos servidores globales.** Cada servidor añade todas sus herramientas a cada conversación, y con demasiadas el modelo elige peor. Por ejemplo, Azure DevOps con 6 dominios tiene 34 herramientas, unos 18.000 tokens. Limítalas con las opciones del servidor (`-d` en Azure DevOps).

### Secretos (tokens personales)

```bash
agentbus secrets set GITHUB_TOKEN     # pide el valor sin mostrarlo (o lo lee de la entrada estándar)
agentbus secrets list                 # solo nombres
agentbus secrets rm GITHUB_TOKEN
```

En la definición se usa `"env": {"GITHUB_PERSONAL_ACCESS_TOKEN": "${secret:GITHUB_TOKEN}"}`. Cada persona guarda el suyo y el repositorio del equipo nunca lo contiene. Los secretos van al almacén del sistema: Llavero en macOS, Administrador de credenciales en Windows, Secret Service (GNOME Keyring o KWallet) en Linux. Si no hay ninguno disponible, como en servidores sin escritorio o WSL, se guardan en `~/.agentbus/secrets.json` con permisos 0600. `AGENTBUS_SECRETS=file` fuerza ese archivo.

Para un servidor remoto que necesita un token en una cabecera, defínelo como local con un puente: `"command": "npx", "args": ["-y", "mcp-remote", "https://…", "--header", "Authorization: Bearer ${secret:X}"]`.

## Añadir un cliente nuevo (sin recompilar)

Cada cliente es un JSON. Los incluidos son `claude`, `codex`, `cursor`, `agy` y `antigravity`, y están en [`internal/clients/builtin/`](internal/clients/builtin/). Para añadir otro, o corregir uno, deja un archivo en:
- `~/.agentbus/clients/<id>.json` (personal), o
- `<biblioteca>/clients/<id>.json` (para todo el equipo, vía la biblioteca git).

Un archivo con el mismo `id` que uno incluido lo reemplaza. Hay un ejemplo en [`examples/clients/gemini.json`](examples/clients/gemini.json).

```jsonc
{
  "id": "gemini",                       // id corto: agentes gemini-1, gemini-2...
  "name": "Gemini CLI",
  "commands": ["gemini"],               // binarios; con wrap=true se crea la función de shell
  "detect": ["~/.gemini/settings.json"],// se considera instalado si existe alguna ruta o comando
  "wrap": true,                          // conectar al bus al abrirlo desde la terminal
  "passthrough": {                       // usos no interactivos: se lanzan sin tocar
    "flags": ["-p", "--prompt", "--version"],
    "subcommands": ["mcp"]
  },
  "delivery": "notify",                  // hooks | heuristic | notify
  "mcp": {"format": "json", "path": "~/.gemini/settings.json"},
  "hooks": null,                         // ver formatos abajo
  "skills": ["~/.gemini/skills"],
  "agents": [{"dir": "~/.gemini/agents", "format": "markdown"}]
}
```

Rutas: `~` y `{env:VAR|valor por defecto}`, por ejemplo `{env:CODEX_HOME|~/.codex}`.

| Campo | Formatos disponibles |
|---|---|
| `mcp.format` | `json`: objeto `mcpServers` en `path`. Son configurables `key`, `url_key` (`url` o `serverUrl`) y `typed` (añade `"type"`). · `codex-toml` · `command`: comandos `add` y `remove` del propio cliente (`{name}`, `{json}`), más `path`, el JSON donde leer lo configurado; `projects_key` indica dónde guarda los servidores por proyecto |
| `hooks` | Uno o una lista (un cliente con varios motores, como Cursor IDE y CLI). `format`: `claude` (settings.json estilo Claude Code) · `cursor` (hooks.json) · `antigravity` (`~/.gemini/config/hooks.json`) · `codex-notify` (`notify` de Codex). `events` asocia cada evento a `idle`, `busy`, `waiting`, `notification` o `end`. |
| `identify` | Reconoce al cliente cuando ejecuta hooks de otro: `env` (variables), `payload` (campos del JSON) o `payload_contains` (campo → texto). Con `"only": true`, los hooks que no lo identifican se ignoran (para clientes que comparten archivo de hooks). |
| `permissions` | `{"path": ..., "allow": [...]}`: reglas que se añaden a `permissions.allow` de ese JSON para que use las herramientas de agentbus sin pedir permiso. |
| `start_idle` | Para clientes que no lanzan ningún hook al abrirse: `{"trusted_path": ..., "trusted_key": ...}`, el JSON y la clave con su lista de carpetas de confianza. En esas carpetas se da por libre tras 3 segundos en silencio. |
| `agents[].format` | `markdown` (se enlaza) · `antigravity` (se genera `agent.json`) |

Si un cliente nuevo usa un formato de configuración que aún no existe, eso sí requiere código: un caso más en `internal/setup/install.go` o `internal/library/agents.go`. Para MCP, el formato `command` suele bastar.

## Pasar trabajo a otra persona (vía git)

```bash
agentbus handoff export <id-mensaje> -o docs/handoffs/orders.md && git add ... && git push
# en la otra máquina:
agentbus handoff import docs/handoffs/orders.md --to claude-1
```

## Publicar una versión (mantenedores)

```bash
make test
git tag v0.5.1 && git push origin v0.5.1   # GitHub Actions + GoReleaser publican el release
```

Las máquinas del equipo se actualizan solas en menos de un día. Para hacerlo ya: `agentbus update`.

El release incluye:
- `agentbus_<os>_<arch>[.exe]` para Linux, macOS y Windows, en amd64 y arm64.
- `checksums.txt`.
- `install.sh` e `install.ps1`.

Además, el CI ejecuta los tests en los tres sistemas en cada PR. Para un mirror interno, define `AGENTBUS_DOWNLOAD_URL` en el instalador.

## Estructura

```
main.go, roster.go            CLI (roster.go: qué usa cada persona de la biblioteca)
internal/clients/             definiciones declarativas de clientes (+ builtin/*.json embebidos)
internal/bus/                 buzones en archivos, registro, estado, saltos, identidad
internal/runner/              envoltorio PTY/ConPTY, detección de inactividad e inyección
internal/mcpserver/           servidor MCP (stdio)
internal/setup/               install/uninstall, shell, hooks, doctor, update, vigilante de terminal
internal/library/             biblioteca: catálogo, selección personal, enlaces, traducción de agentes, import, git
internal/mcplib/              servidores MCP de la biblioteca: registro en clientes, mcp-exec, doctor
internal/mcpcfg/              leer y escribir entradas MCP en cada formato de cliente
internal/cfgfile/             edición de JSON y TOML con copia de seguridad
internal/secrets/             secretos en el almacén del sistema
internal/proc/                árbol de procesos (Linux, macOS, Windows)
scripts/install.{sh,ps1}      instaladores
```

## Pendiente de verificar con los clientes reales

- **Antigravity IDE:** que lea los hooks de `~/.gemini/config/hooks.json`, como `agy` (comprobado), y qué permiso pide la primera vez que usa `bus_inbox` (elige "permitir siempre").
- **Antigravity en Windows:** cómo ejecuta los hooks (cmd o PowerShell). Se escribe la ruta nativa del binario.
- **Codex:** los servidores MCP remotos se escriben con `url` y `[mcp_servers.<nombre>.http_headers]`. Falta comprobarlo con una versión real de Codex.
- **Windows:** `agentbus mcp-exec` lanza el servidor como proceso hijo, porque Windows no tiene `exec`. Falta comprobar que se cierra bien cuando el cliente se cierra.
- **Hooks de Cursor CLI y `notify` de Codex:** dependen de la versión. Si no se disparan, el agente queda en modo aviso; compruébalo con `agentbus agents`.
- **Codex:** que lea skills desde `~/.codex/skills` y, en los proyectos, desde `.agents/skills`.
- **Carpeta `.flitai` en los IDE:** comprobado con Claude Code, `agy` y el CLI de Cursor. Falta comprobar en Cursor IDE y Antigravity IDE que carguen sus carpetas de proyecto (`.cursor/`, `.agents/`).
