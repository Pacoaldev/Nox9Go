<div align="center">

<img src="assets/branding/NOX9GO_logo.svg" alt="NOX9GO" width="320"/>

# NOX9GO

### Un gateway de IA ligero, escrito en Go, para no interrumpir tu flujo de desarrollo

[![Go](https://img.shields.io/badge/Go-1.27-00ADD8?logo=go&logoColor=white)](https://go.dev)
[![Svelte](https://img.shields.io/badge/Dashboard-Svelte%205-FF3E00?logo=svelte&logoColor=white)](https://svelte.dev)
[![Runtime](https://img.shields.io/badge/Runtime-Single%20binary-4C1D3D)](#instalacion)
[![Providers](https://img.shields.io/badge/Providers-178-6E56CF)](#proveedores)
[![License](https://img.shields.io/badge/License-MIT-8B5CF6)](LICENSE)
[![Gentle-ai](https://img.shields.io/github/v/release/Gentleman-Programming/gentle-ai?label=Gentle-ai&logo=data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAABUAAAAcCAYAAACOGPReAAAAAXNSR0IArs4c6QAAAARnQU1BAACxjwv8YQUAAAAJcEhZcwAADsMAAA7DAcdvqGQAAAWkSURBVEhLrZZZbFRVGMdPZ%2bnc2Zc7M%2ffOnZk7d6Z3OvveTmfrTGcYu1uKZbO0BUGBQqAsCmjBIWGLYi1GEWvdCImJIBhfjEtMNCaaGHnixWjE6JM%2b%2bWBMFAJ%2fMyUQOxKB4C85L%2bd83%2b%2bck%2fOdk0PIHdhBeE9j330xTWfHT7dP%2fDEbXf7VifCyZ18ODaw%2b1lJI1cfeJC7DckKUjTn%2fyTF9tvJqx8RffYkudHvTWOnNY6UjjkkhfXVrtPvrA20jv8z4ll4cJ1q6Mfe2zBjSsZOxkW8fTnWj4ghjM5%2fHXrYT2%2bk0xrh2xFkRLk7AxtQgTniH3mnM%2fxcnPAPH93mr10ejJbisTkz6KqgyQexmO7HbmMMWaxbb2Ry2cnnEGC8OxYbxvFC98IQ%2bkmx0kVUKRph1979xJDsKD%2btCVozCYbSijwuhohEwZo5jkzGJrYYUHqDceNrTgyLtxWhLFntCAzjhHTzb6CQzzuq5t3IbkIqloVCqEGfccGhpDNM%2bRCkbtrJ5TNlLmOAyWEvH0af1YJiJoGhtRUgM42h06S8zuqBpkfQZS3Hv4%2fFBxKIpUM0UVFI5sjoeEYrBiK0NAR2PhNqJoJbDkDmCMWsc65xtUMop%2bHxhbPZXcJqtBhZJzzt623e0VtCezMKsM0FKCCJqDnaVBYKGQdkgYhUdwR62iEl7ARssSTBEDplKhUowgwO%2bnktfOjKLS2yi2dM36ey41hloQ8QfhZJIYNAawautECkzMgY3EowXAYcXdsYJs1wLLZEg6PRhOtKP%2fVx2tu6pESJZENZKJdlj%2blD5IJeb3tmS%2f7UvWUDCE4JaTkEtVYCVamCgLWgRvBAFL8y0FZRUjoiRR587CZfahC2O7JV5ayG6aKX72Y5ATR0NX%2fAvoV9K9qxbH82h1x1HXs9DLVOAolSwGC0w6IywKLQoqF2Iax1QEAkcFideT47jRWd1aqMmZSZzqZT8LFkhrYtBSNPNSQ6L6e8DMg2CejvKrB8Zk2th5YomGVopCwwSBZQSGTgzt1BSp3xLz%2byxpx276PY15OyKG8KbPK4KspOEN77b8VD%2fc94iBKkK9fmclB55nRO6Jjn0pBkcZUDY6sEGdwHHxd73HiRq5pakps5aa7Z84foL3yk%2bahsLn%2fEODbztHhpAsNZ8bsmartdCfReHTAKUEiksEgqCVIOC3o7ljtDlTXz6s5fE%2fqM1YlNtMyTGn6Bz2gXpU6aMfY%2b7NNfrjv9Y4PzXylY%2fRrgE1tgSl44GHuj4MDlUnrQGzmX1tt8tEgViFP3D8UBp%2fNP4SO50sMr%2fY5NkShvxTZmS6251pGziN1YtDQ9lgV1Bg1PS6KV9OOjtWlsfTxgtR4IS3ZWTzR2Bfl3r3qOu4qvzHcMLxf6ku9i5yxRfsVOXMdXbLekjocwEp7egpHZj0tQOu0QDTZMCJT3%2f57lAb%2bLRWHtcoDSX12rEDW%2f7VnP1nL2%2b8voeT%2bzrZY7EJ%2fssCRHArYNe4KfRfcYqG%2fjdJNOCk%2brQ1mRFlXDgJTos0fEHAEhjZu5qxeZaRgiRZM3Cx1vsnSiZWrGKCXXts7Z5thFRsUha5ylH6ZUs7YFfxUIvVYNv0qCTMIg26c98MbiRLztbLtXj5loePFVWecBI9cgZXb%2f%2btnTK0OhaxGxqoGu1kJjPOcTzOcZ9fKVO2L9bET4yHcgWh13%2b90FKsnWa0PW4nEWXTsQk2zaPUk3WWJp3ZD7cG32I93%2bwjPEdfNggljoU5kvdVvHzaU%2f55JuuHqEx%2fq7A3Jw8Z%2bGvlaXMqcO2TPL6zi%2bVl4VRV2PcPXEkUYlGtczPgxJ20wVSDJwleb5GYvEVJNjcGHvXdOtcF9MS02ftxNgzTRIu8XanfC%2fk5MyheJPx%2fHYiDq4nvhvX8H4Y07e6K0pu8zHi%2fX9%2bKfVncEzR6l5PWBdI7cZrfpf8DeRY4wJrYaUrAAAAAElFTkSuQmCC)](https://github.com/Gentleman-Programming/gentle-ai)

[![GitHub All Releases](https://img.shields.io/github/downloads/Pacoaldev/Nox9Go/total?style=flat-square&color=blue)](https://github.com/Pacoaldev/Nox9Go/releases)
[![GitHub Stars](https://img.shields.io/github/stars/Pacoaldev/Nox9Go?style=flat-square)](https://github.com/Pacoaldev/Nox9Go/stargazers)
[![GitHub Forks](https://img.shields.io/github/forks/Pacoaldev/Nox9Go?style=flat-square)](https://github.com/Pacoaldev/Nox9Go/network/members)
[![GitHub issues](https://img.shields.io/github/issues/Pacoaldev/Nox9Go?style=flat-square)](https://github.com/Pacoaldev/Nox9Go/issues)
[![GitHub pull requests](https://img.shields.io/github/issues-pr/Pacoaldev/Nox9Go?style=flat-square)](https://github.com/Pacoaldev/Nox9Go/pulls)

[![GitHub Release](https://img.shields.io/github/v/release/Pacoaldev/Nox9Go?style=flat-square)](https://github.com/Pacoaldev/Nox9Go/releases)


**NOX9GO** expone un único endpoint compatible con OpenAI y Anthropic para que tus herramientas de código puedan usar múltiples proveedores de IA, cuotas, claves y modelos sin cambiar de configuración.

Incluye compresión de contexto, failover automático, panel embebido, seguimiento de cuotas y uso (no en todos los proveedores), y soporte para texto, imágenes, voz, embeddings y búsqueda web.

[Empezar](#empezar) · [Arquitectura](#arquitectura) · [Proveedores](#proveedores) · [Funciones](#funciones) · [CLI](#cli) · [Preguntas](#preguntas-frecuentes)

</div>

---

## Sobre NOX9GO

NOX9GO es un gateway propio, publicado en [Pacoaldev/Nox9Go](https://github.com/Pacoaldev/Nox9Go): binario Go autónomo con panel Svelte 5 embebido. **Nació a partir de** [9Router](https://github.com/decolua/9router); el crédito de ese origen está en la licencia MIT (`LICENSE`), pero el desarrollo, las releases y las funciones actuales (Telegram, actualizador propio, etc.) son de este proyecto.

Mantiene compatibilidad con el formato de API y la base de datos SQLite del diseño original cuando conviene, sin depender de Node.js en ejecución: observabilidad ampliada, más estrategias de enrutado y empaquetado multiplataforma.

> Repositorio público. Las releases se publican como tags en GitHub.

---

## Empezar

### Requisitos

- Go 1.27
- Bun 1.4.x (se pin a 1.4.4 en `web/bun.lock`; otro major rechaza el lockfile y lo reescribe), solo para compilar el dashboard
- Un puerto libre, por defecto `20130`
- GNU Make 3.82 o superior (`make` lee `VERSION` con `$(file <VERSION)`, que en versiones anteriores se expande vacío)

### Compilar y arrancar

```bash
git clone https://github.com/Pacoaldev/Nox9Go.git
cd Nox9Go

make web-build
make build

./nox9go start
```

Abre el panel:

```text
http://localhost:20130
```

La contraseña inicial se genera **aleatoriamente en el primer arranque** (24 caracteres) y se imprime **una sola vez** en la salida del gateway. El primer login con ella obliga a cambiarla (`403 mustChangePassword`). Si no la ves, busca en el log del gateway o configúrala tú con `INITIAL_PASSWORD`:

```text
INITIAL_PASSWORD=mipassword
```

### Conectar una herramienta

Configura tu CLI o IDE para usar el endpoint local:

```text
Base URL: http://localhost:20130/v1
API Key:  La que generes en Dashboard → API Keys
```

Ejemplo para Claude Code:

```bash
export ANTHROPIC_BASE_URL="http://localhost:20130"
export ANTHROPIC_API_KEY="<tu-api-key>"
```

Ejemplo para Cursor:

```text
Override OpenAI Base URL: http://localhost:20130/v1
OpenAI API Key: <tu-api-key>
```

---

## Arquitectura

NOX9GO actúa como una capa intermedia entre tus herramientas de desarrollo y los proveedores de IA.

```text
┌────────────────────────────┐
│  Claude Code · Codex       │
│  Cursor · Cline · OpenCode │
└─────────────┬──────────────┘
              │
              ▼
┌──────────────────────────────────────────┐
│                NOX9GO                    │
│                                          │
│  • Endpoint unificado                    │
│  • Traducción de formatos                │
│  • Compresión RTK                        │
│  • Enrutado por combos                   │
│  • Control de cuotas y failover          │
│  • Panel y métricas embebidos            │
└─────────────┬────────────────────────────┘
              │
              ▼
┌──────────────────────────────────────────┐
│  Proveedores de IA                       │
│  Suscripciones · APIs · modelos gratis   │
└──────────────────────────────────────────┘
```

En lugar de apuntar cada herramienta a un proveedor distinto, todas apuntan a NOX9GO. El gateway decide a qué modelo o proveedor enviar cada petición según disponibilidad, cuota, coste y estrategia configurada.

---

## Funciones

### Ahorro de contexto

| Función | Descripción |
|---|---|
| **RTK** | Comprime salidas de herramientas como `git diff`, `grep`, `ls` o `tree`, y también blobs base64, diffs con lockfiles, logs de servidor de desarrollo, `npm ls`, informes de cobertura, `kubectl logs` y hexdumps, antes de enviarlas al modelo. Activado por defecto. |
| **Prompt personalizado** | Añade un system prompt propio con prefijo, sufijo y pares de ejemplo usuario/asistente (few-shot) a la petición. |
| **Headroom** | Detiene la generación cuando la respuesta supera el umbral de tokens configurado. |
| **Caveman** | Reduce la verbosidad de las respuestas conservando el contenido técnico. |
| **Ponytail** | Favorece código mínimo, directo y orientado a YAGNI. |
| **ADHD** | Prioriza respuestas orientadas a la siguiente acción. |
| **Injection guard** | Detecta intentos de prompt injection en la salida de herramientas. Activado por defecto. |

RTK está pensado para reducir el consumo de tokens en contextos con mucha salida de terminal, sin romper la petición si un filtro falla.

### Enrutado inteligente

Los **combos** agrupan varios modelos o proveedores bajo un mismo nombre.

| Estrategia | Comportamiento |
|---|---|
| `fallback` | Prueba los modelos en orden hasta que uno responde |
| `round-robin` | Reparte las peticiones entre los modelos del combo |
| `sticky` | Mantiene el turno en el modelo que ya lo atiende y rota cada N peticiones |
| `capacity` | Elige la entrada con más capacidad disponible |
| `fusion` | Combina respuestas de varias entradas |
| `cache-optimized` | Prioriza el modelo que ya cacheó el mismo prefijo de prompt |
| `lkgp` | Elige el proveedor con menos uso en la última hora |
| `quota-weighted` | Sortea las entradas ponderando la cuota restante |
| `reset-aware` | Ordena las entradas por presión de ventana antes del reinicio de cuota |
| `auto-score` | Puntúa cada entrada por salud, cuota, coste, latencia y caché |

La **rotación de cuentas** del mismo proveedor es independiente de la estrategia del combo y acepta `none`, `round-robin`, `random` y `sticky` (esta última mantiene temporalmente a un cliente en la misma cuenta). También puedes asociar pools de proxy a una conexión concreta o a varias a la vez.

### Observabilidad

- Registro en vivo por SSE con filtros por nivel y búsqueda.
- Inspector de peticiones y respuestas.
- Métricas de tokens, coste estimado, caché y compresión.
- Análisis por modelo, proveedor y periodo personalizado.
- Detección de peticiones bloqueadas o lentas.

### Más allá del chat

El mismo gateway puede enrutar:

- Generación de imágenes
- Vídeo
- Texto a voz
- Voz a texto
- Embeddings
- Búsqueda web
- Lectura de páginas

### Panel en el teléfono
El dashboard incluye una vista **Phone panel** (`/dashboard/panel`) pensada para un teléfono viejo apoyado en el escritorio: estado del gateway y de la base, conexiones con problemas, consumo del día y peticiones en vuelo, todo en una columna y sin barras de escritorio.

Para usarla, la PC y el teléfono tienen que estar en la misma red:

1. En la PC, abre `http://127.0.0.1:20130/dashboard/panel`, pulsa **Pair this phone** y copia el token (se muestra una sola vez).
2. En el teléfono, abre `http://<IP-de-la-PC>:20130/login`, pega el token en **Pair with a device token** y pulsa **Pair device**.
3. Añade la página a la pantalla de inicio: el dashboard ya publica un manifest `standalone`, así que abre a pantalla completa.

El token es **de solo lectura**: lee el panel y nada más. No puede crear, editar ni borrar conexiones, claves, combos o ajustes, y no alcanza las rutas administrativas (`403` cuando el token es válido, `401` cuando no lo es). Se guarda hasheado en la base de datos, se revalida en cada petición —por eso revocar tiene efecto inmediato— y se administra desde el mismo panel. La contraseña del dashboard no viaja nunca al teléfono, y la cookie de sesión y el token del CLI conservan exactamente el alcance que tenían.

En Windows el puerto tiene que estar permitido en el firewall para el perfil privado:

```powershell
netsh advfirewall firewall add rule name="NOX9GO gateway 20130" dir=in action=allow protocol=TCP localport=20130 profile=private
```

### Panel en PhoneBox

[PhoneBox](https://github.com/ersinkoc/phonebox) convierte un teléfono viejo en el panel del escritorio: control deck, sesiones de Claude Code/Codex, cuotas, GitHub. Lo que no sabe es qué está pasando en el gateway, así que el repo trae el puente y la tarjeta. **El panel no es una función del gateway: sin PhoneBox instalado no se ve nada.** El gateway corre solo, sin mirar si hay un teléfono del otro lado.

<img src="assets/screenshots/16PhoneBox-gateway.png" alt="Tarjeta de NOX9GO en PhoneBox: requests del día, tokens de entrada y salida, estado de la base y del túnel, y el combo activo con cada miembro y su latencia" width="480"/>

<details>
<summary>Más capturas del panel (6)</summary>
<table>
  <tr>
    <td align="center"><b>Control deck</b><br><img src="assets/screenshots/12PhoneBox-home.png" alt="Control deck de PhoneBox con reloj, clima, media y uso de CPU, GPU, RAM y red" width="440"/></td>
    <td align="center"><b>Sesiones y GitHub</b><br><img src="assets/screenshots/13PhoneBox-sessions.png" alt="Sesiones de agentes y pull requests de GitHub en PhoneBox" width="440"/></td>
  </tr>
  <tr>
    <td align="center"><b>CPU, GPU, memoria y red</b><br><img src="assets/screenshots/14PhoneBox-comp.png" alt="Detalle de CPU, GPU, memoria y red en PhoneBox" width="440"/></td>
    <td align="center"><b>Accesos directos</b><br><img src="assets/screenshots/15PhoneBox-dock.png" alt="Accesos directos del teléfono: terminal, archivos, VS Code, navegador y controles del sistema" width="440"/></td>
  </tr>
  <tr>
    <td align="center"><b>Ruteo del combo</b><br><img src="assets/screenshots/17PhoneBox-routing.png" alt="Topología de ruteo del combo MinionsELITE en PhoneBox: el combo en el centro con sus seis miembros y la latencia de cada uno, y arriba los requests y tokens del día, lo que está en vuelo y el estado de la base" width="440"/></td>
    <td align="center"><b>Bottleneck y fallback</b><br><img src="assets/screenshots/18PhoneBox-watcher.png" alt="Watcher de cuello de botella: el paso más lento del combo con su latencia, el ranking de miembros por latencia relativa con su estado, y el reparto entre errores, conexiones deshabilitadas y sanas" width="440"/></td>
  </tr>
</table>
</details>

#### Qué hay que tener instalado

| Pieza | Dónde | Para qué | Cómo se comprueba |
| :--- | :--- | :--- | :--- |
| PhoneBox | en la PC | el agente recibe los datos y sirve la página al teléfono | `Invoke-WebRequest http://127.0.0.1:8765/api/push -UseBasicParsing` responde 200 |
| App de PhoneBox | en el teléfono | dibuja los widgets, emparejada al agente de la PC | el teléfono abre la página del agente |
| `bun` 1.4.x | en la PC | corre el puente | `bun --version` |
| NOX9GO corriendo | en la PC | el puente lee su API | `/api/health` responde 200 |

El agente escucha en `127.0.0.1:8765`: es de la PC, no se expone a la red. Si no está, el puente no puede empujar nada y el panel queda vacío — por eso `start-nox9go.ps1` avisa y no lo arranca cuando el agente no contesta.

#### 1. Emparejar un teléfono

En **Panel → Phone panel**, creá un token de dispositivo y copialo. Ese token es la credencial del puente: lee sólo estado, alertas, conexiones, combos y cuota, nunca una clave de proveedor. Si preferís no emparejar nada, el puente también acepta `NOX9GO_CLI_TOKEN`.

#### 2. Correr el puente

```powershell
$env:NOX9GO_DEVICE_TOKEN = "n9d_..."
bun scripts/phonebox-push.mjs
```

Con `NOX9GO_DEVICE_TOKEN` en el entorno (o `NOX9GO_CLI_TOKEN`), `scripts/start-nox9go.ps1` lo arranca solo con el gateway: sin ventana, con el log en `%LOCALAPPDATA%\nox9go-phonebox.log`, y sin duplicarlo si ya está corriendo. Si falta el token, si bun no está en el PATH o si el agente de PhoneBox no responde, lo dice en pantalla en vez de fallar en silencio.

#### 3. La tarjeta (recomendado)

En PhoneBox agregá un widget **Custom HTML**, pegá el contenido completo de `scripts/phonebox-widget/nox9go-panel.html` y dale **12 × 4** celdas con el tirador de la esquina. Dibuja todo de una vez: estado y túnel, `753 REQUESTS TODAY`, tokens in/out, el combo en uso con sus miembros y la latencia de cada uno, los avisos y las conexiones que necesitan atención. Se adapta a lo que mida: si lo achicás, esconde secciones enteras en vez de recortar etiquetas a la mitad; en 4 × 2 quedan el número, los tokens y las alertas.

El botón **Import** de PhoneBox sirve para páginas exportadas por PhoneBox (su formato interno), no para diseño propio: para esto se usa el widget, no la importación.

#### O cinco valores sueltos

Si preferís cinco cajas separadas, poné un widget **Pushed value** por clave:

| Clave | Qué muestra |
| :--- | :--- |
| `nox9go.health` | gateway, base de datos y túnel |
| `nox9go.today` | peticiones y tokens desde medianoche |
| `nox9go.requests` | peticiones en vuelo ahora, y el último proveedor que falló |
| `nox9go.flow` | el combo en uso, sus miembros y la latencia de cada uno |
| `nox9go.connections` | las conexiones que necesitan atención |

La tarjeta usa además `nox9go.panel`, que trae lo mismo ya armado para el widget Custom HTML.

#### Avisos de la campanita

El puente también lee `GET /api/dashboard/alerts` y manda un `POST /api/notify` a PhoneBox por cada alerta nueva: un error o un lock de un proveedor llega al teléfono como toast con vibración, con el modelo y el código de estado. Cada alerta se avisa una sola vez (`timestamp` forma parte de su identidad), las que ya estaban abiertas cuando el puente arranca no se avisan —un gateway con 126 conexiones en error despertaría el teléfono en cada reinicio— y `NOTIFY_ALERTS=0` apaga los avisos sin apagar el panel. Para comprobar que llegan: `bun scripts/phonebox-push.mjs --notify-test`.

#### Ajustes

| Variable | Por defecto | Para qué |
| :--- | :--- | :--- |
| `NOX9GO_URL` | `http://127.0.0.1:20130` | base del dashboard |
| `PHONEBOX_URL` | `http://127.0.0.1:8765` | base del agente |
| `PUSH_INTERVAL` | `15` | segundos entre empujes de totales |
| `STALE_TTL` | `90` | segundos que un valor sobrevive sin refresco |
| `NOTIFY_ALERTS` | `1` | `0` apaga los avisos |

Los valores caducan solos: si el puente se cae, el panel muestra un hueco en vez de un número viejo que parece vivo. Las peticiones en vuelo llegan por el stream SSE, no por el sondeo, así que cambian en el momento.

### Canal de Telegram

Puedes manejar el gateway desde tu propio chat de Telegram: las sesiones conversan a través de `/v1/chat/completions` de esta misma instancia, así que el bot es un cliente del gateway que corre debajo, no una segunda implementación.

Se activa en **Panel → Canales**: pega el token del bot (se guarda cifrado, nunca en claro), escribe tu ID de Telegram en la lista de permitidos y guarda. El canal es **fail-closed**: sin token, sin lista de permitidos o desactivado, el bucle no arranca y nadie recibe respuesta. Un mensaje de un chat fuera de la lista se descarta en silencio.

#### Dos modos

| Modo | Qué hace el texto libre |
| :--- | :--- |
| **Chat** | Conversa: se envía al modelo de la sesión activa y la respuesta vuelve al chat. |
| **Agente** | Trabaja: el texto se registra como tarea de desarrollo y espera tu aprobación (o `Auto: ON`). |

Cada modo tiene su propio teclado fijo (dock), así que las acciones quedan a un toque sin tener que memorizar comandos:

- **Modo Chat:** nueva sesión · modelos · sesiones · estado del canal · cancelar turno · cerrar sesión · cambiar a Modo Agente.
- **Modo Agente:** tarea actual · estado de desarrollo · feature ODD · estado del canal · cancelar turno · ver sesiones · cambiar a Modo Chat.

Los selectores de modelos, sesiones y features ODD se abren como **paneles inline** que se editan en el sitio en vez de inundar el chat, y tocar una sesión la retoma (archiva la anterior y reactiva la elegida).

#### Comandos

| Comando | Para qué |
| :--- | :--- |
| `/start` | Ayuda + panel del modo actual (lo primero que hay que tocar). |
| `/panel` | Abre el panel de modo (chat o agente). |
| `/new` | Abre una sesión; archiva la anterior. |
| `/end` | Cierra y archiva la sesión. |
| `/sessions` | Lista las últimas sesiones. |
| `/model` | Lista los modelos que el gateway puede despachar de verdad. |
| `/model <id>` | Cambia el modelo de la sesión. |
| `/status` | Estado real del canal. |
| `/cancel` | Cancela el turno en vuelo. |
| `/pi <orden>` | Envía una orden a la sesión de desarrollo. |
| `/estado` | Avance del desarrollo: rama, commits, pendientes. |
| `/estado <feature>` | Avance de una feature ODD concreta. |
| `/help` | La ayuda, sin abrir panel. |

#### Del bot a la sesión de desarrollo

El bot no ejecuta nada por sí mismo: escribe la instrucción en una bandeja (`DEV_INBOX_PATH`, por defecto en el directorio de datos) que **la sesión de desarrollo drena y ejecuta**, y vuelve a contar el resultado por el feed de eventos. `Aprobar`, `Auto: ON` y `/pi` entregan la orden por esa misma vía, y el estado de la tarea sigue el resultado real: `running` se escribe solo cuando la orden fue aceptada, y un envío rechazado guarda el motivo y lo muestra en el panel en vez de fingir que el trabajo está en marcha.

> El panel **Tarea actual** informa estado, instrucción y motivo sin enviar nada. Una tarea que quedó en `running` porque el gateway se reinició se cierra como fallida al arrancar, con la causa a la vista: es preferible admitir que la orden se perdió antes que mostrar “Ejecutando” para siempre.

---

## Screenshots

<details>
<summary>Galería con las principales vistas del panel y la CLI (11 capturas)</summary>

<table>
  <tr>
    <td align="center"><b>1 · Endpoint & API Key</b><br><img src="assets/screenshots/1Endpoint & Key.png" alt="Endpoint & API Key" width="480"/></td>
    <td align="center"><b>2 · Proveedores (1/2)</b><br><img src="assets/screenshots/2Providers1.png" alt="Proveedores 1" width="480"/></td>
  </tr>
  <tr>
    <td align="center"><b>3 · Proveedores (2/2)</b><br><img src="assets/screenshots/3Providers2.png" alt="Proveedores 2" width="480"/></td>
    <td align="center"><b>4 · Combos</b><br><img src="assets/screenshots/4Combos.png" alt="Combos" width="480"/></td>
  </tr>
  <tr>
    <td align="center"><b>5 · Uso (1/2)</b><br><img src="assets/screenshots/5Usage.png" alt="Uso 1" width="480"/></td>
    <td align="center"><b>6 · Uso (2/2)</b><br><img src="assets/screenshots/6Usage2.png" alt="Uso 2" width="480"/></td>
  </tr>
  <tr>
    <td align="center"><b>7 · Seguimiento de cuotas</b><br><img src="assets/screenshots/7Quota_tracker.png" alt="Quota tracker" width="480"/></td>
    <td align="center"><b>8 · Ahorro de tokens</b><br><img src="assets/screenshots/8Token_saver.png" alt="Token saver" width="480"/></td>
  </tr>
  <tr>
    <td align="center"><b>9 · CLI & IDE</b><br><img src="assets/screenshots/9CLI & Ide.png" alt="CLI & IDE" width="480"/></td>
    <td align="center"><b>10 · Combo Flow</b><br><img src="assets/screenshots/10ComboFlow.png" alt="Combo Flow" width="480"/></td>
  </tr>
  <tr>
    <td align="center" colspan="2"><b>11 · Ajustes</b><br><img src="assets/screenshots/11Settings.png" alt="Settings" width="480"/></td>
  </tr>
</table>

</details>

## Proveedores

NOX9GO incluye un catálogo de 178 proveedores registrados —9 de ellos ocultos en los selectores pero totalmente enrutables— y permite añadir endpoints compatibles con OpenAI o Anthropic desde el panel. "Registrado" significa que el proveedor está en el catálogo con su endpoint, su método de autenticación y sus modelos; no que cada integración esté verificada contra el servicio en cada release. Los catálogos de modelos cambian más rápido de lo que se puede revisar, así que un proveedor puede dejar de responder aunque siga listado.

Antigravity está **retirado**: su proveedor está desactivado en el registro porque el servicio upstream está baneando las cuentas con las que se autentica, y NOX9GO no quiere ser la causa de que se pierda una cuenta. No aparece en ningún selector, no enruta peticiones, no acepta conexiones nuevas ni OAuth ni importación de modelos, y su tarjeta de MITM desapareció de la página de herramientas CLI: tampoco se interceptan ya los hosts `cloudcode-pa.googleapis.com` ni `daily-cloudcode-pa.googleapis.com`. El código del proveedor se conserva para poder reactivarlo quitando el flag `Disabled` de su entrada en el registro.

### Suscripciones y OAuth

Algunos de estos servicios exigen credenciales de cliente OAuth propias: si es el caso, el panel lo indica al conectar la cuenta y `.env.example` muestra las variables que acepta.

| Prefijo | Proveedor |
|---|---|
| `cc` | Claude Code |
| `cx` | OpenAI Codex |
| `gh` | GitHub Copilot |
| `cu` | Cursor IDE |
| `cl` | Cline |
| `xai` | xAI / Grok |
| `kimi` | Kimi |
| `windsurf` | Windsurf |
| `trae` | Trae |

### Opciones gratuitas

| Prefijo | Proveedor | Nota |
|---|---|---|
| `oc` | OpenCode Free | Sin autenticación |
| `kr` | Kiro AI | Cuota gratuita mensual limitada; el importe exacto lo fija el proveedor |
| `gc` | Gemini CLI | Nivel gratuito mediante OAuth |
| `mmf` | MiMo Code Free | Pool gratuito de código |
| `devin-cli` | Devin CLI | Permite usar parte de una suscripción existente |

### APIs y autoalojados

Entre otros: OpenAI, Anthropic, DeepSeek, Groq, Mistral, Together AI, Fireworks, Cerebras, OpenRouter, Azure OpenAI, AWS Bedrock, Vertex AI, Ollama local, Ollama Cloud, ComfyUI, SD Web UI y proveedores de búsqueda como Brave, Tavily, Exa, Serper o Firecrawl.

Los identificadores de modelo usan el formato:

```text
<prefijo>/<modelo>
```

Por ejemplo:

```text
kr/claude-sonnet-4.5
oc/gpt-5
glm/glm-4.6
```

---

## CLI

| Comando | Descripción |
|---|---|
| `nox9go` | Con una terminal abre el selector de interfaz; sin terminal arranca el gateway en primer plano |
| `nox9go start` | Arranca en segundo plano |
| `nox9go stop` | Detiene el proceso en segundo plano |
| `nox9go restart` | Reinicia el gateway |
| `nox9go status` | Muestra estado, PID, panel y logs |
| `nox9go status --json` | Devuelve el estado en JSON para scripts |
| `nox9go logs -n 100` | Muestra las últimas 100 líneas de log |
| `nox9go version` | Muestra versión, sistema y arquitectura |
| `nox9go update` | Comprueba e instala actualizaciones del gateway |
| `nox9go service install` | Registra el arranque automático |
| `nox9go service uninstall` | Elimina el arranque automático |
| `nox9go service start` / `stop` / `restart` | Arranca, detiene o reinicia el servicio registrado |
| `nox9go service status` | Consulta el servicio registrado |
| `nox9go mitm enable` / `disable` / `status` | Activa, desactiva o consulta el proxy MITM (redirección DNS y TLS en `:443`) |

Los modos de ahorro de contexto y las actualizaciones automáticas son **flags globales**, no subcomandos. Van antes del subcomando (`nox9go --caveman start`) y cada uno tiene su variable de entorno equivalente:

| Flag | Efecto |
|---|---|
| `--rtk` / `--rtk=false` | Activa o desactiva RTK (activo por defecto) |
| `--caveman` | Activa el estilo Caveman |
| `--ponytail` | Activa el estilo Ponytail |
| `--adhd` | Activa el estilo ADHD |
| `--auto-update` | Permite actualizaciones automáticas |
| `--no-injection-guard` | Desactiva la protección contra prompt injection |
| `--background`, `-d` | Equivale a `nox9go start` |

### Arranque automático

```bash
nox9go service install
nox9go service start
nox9go service status
```

El comando detecta el mecanismo nativo disponible:

- systemd
- launchd
- OpenRC
- runit
- cron
- Tarea programada de Windows

---

## Configuración

La configuración en ejecución se realiza mediante variables de entorno.

| Variable | Valor por defecto | Descripción |
|---|---|---|
| `PORT` | `20130` | Puerto HTTP del gateway |
| `HOST` | Localhost | Interfaz de escucha |
| `DATA_DIR` | `%APPDATA%\nox9go` (Windows) / `~/.nox9go` (resto) | Directorio de datos |
| `DB_PATH` | `DATA_DIR/db/data.sqlite` | Ruta de la base SQLite |
| `RTK_ENABLED` | `true` | Activa o desactiva RTK |
| `CAVEMAN_ENABLED` | `false` | Activa el estilo Caveman |
| `PONYTAIL_ENABLED` | `false` | Activa el estilo Ponytail |
| `ADHD_ENABLED` | `false` | Activa el estilo ADHD |
| `INJECTION_GUARD_DISABLED` | `false` | Desactiva la protección contra prompt injection |
| `AUTO_UPDATE` | `false` | Permite actualizaciones automáticas |
| `INITIAL_PASSWORD` | aleatoria en primer arranque | Contraseña del panel; si se genera, se imprime una vez y obliga a cambiarla |
| `JWT_SECRET` | aleatoria y persistida en el data dir | Secreto de firma de la sesiones del panel; úsalo para fijar tu propio valor |
| `MINIMAX_CODE_SIGN_SECRET` | valor embebido | Opcional. Secreto de firma de la API de cuenta de MiniMax Code; el valor por defecto es el que publica el cliente oficial. Configúralo solo si MiniMax lo rota |
| `ALLOW_INSECURE_TLS` | `false` | Escape hatch intencional: omite la verificación TLS (no usar en producción) |
| `ANTIGRAVITY_OAUTH_CLIENT_SECRET` | ya no se usa | Proveedor Antigravity retirado: no se aceptan OAuth ni conexiones nuevas de ese proveedor |
| `GEMINI_CLI_OAUTH_CLIENT_SECRET` | **requerido** | Secreto OAuth de Gemini CLI |
| `XAI_OAUTH_CLIENT_SECRET` | **requerido** | Secreto OAuth de xAI / Grok |
| `CODEX_OAUTH_CLIENT_SECRET` | **requerido** | Secreto OAuth de OpenAI Codex |
| `GITHUB_OAUTH_CLIENT_SECRET` | **requerido** | Secreto OAuth de GitHub Copilot |
| `IFLOW_OAUTH_CLIENT_SECRET` | **requerido** | Secreto OAuth de iFlow |
| `KIMI_CODING_OAUTH_CLIENT_SECRET` | **requerido** | Secreto OAuth de Kimi |
| `QWEN_OAUTH_CLIENT_SECRET` | **requerido** | Secreto OAuth de Qwen |
| `QODER_OAUTH_CLIENT_SECRET` | **requerido** | Secreto OAuth de Qoder |

---

## Base de datos compartida

NOX9GO usa el mismo esquema SQLite que 9Router, así que puede trabajar directamente sobre el directorio de datos de una instalación existente.

Cuando no defines `DATA_DIR`, la detección es automática y sigue este orden:

1. `DATA_DIR` del entorno
2. `DATA_DIR` del archivo `.env` (el del directorio actual o el que está junto al binario)
3. `%APPDATA%\nox9go` en Windows (`~/.nox9go` en el resto), si ya contiene una base
4. `%APPDATA%\9router` en Windows (`~/.9router` en el resto), si ya contiene una base
5. `%APPDATA%\nox9go` / `~/.nox9go` en caso contrario

Dentro del directorio elegido, el archivo se resuelve en este orden: `db/data.sqlite`, `data.sqlite`, `nox9go.db`, `9router.db`. El nombre que verás en una instalación de 9Router es `db/data.sqlite`.

Para forzar una ruta concreta:

```bash
export DATA_DIR="/ruta/compartida/con/9router"
./nox9go start
```

Al compartir `DATA_DIR` ambos proyectos leen y escriben lo mismo:

- Proveedores
- Conexiones
- API keys
- Combos
- Historial de uso

No requiere importación, pero comparten esquema y no hay migración: antes de apuntar aquí una instalación existente, haz una copia de la base de datos y de la configuración. Ambas versiones deben usar un esquema compatible — un 9Router más reciente puede haber añadido columnas que esta versión no conoce, y al revés. Si el esquema no coincide, restaura la copia.

---

## Compilación cruzada

Puedes generar binarios estáticos para varias plataformas:

```bash
make cross
```

Objetivos disponibles:

| Sistema | Arquitectura |
|---|---|
| Linux | amd64 |
| Linux | arm64 |
| macOS | amd64 |
| macOS | arm64 |
| Windows | amd64 |

La compilación usa `CGO_ENABLED=0`, por lo que el resultado es un binario autónomo sin dependencias externas.

---

## Dos ejecutables

El proyecto publica dos binarios con funciones distintas:

| Binario | Qué hace | Dónde |
|---|---|---|
| `nox9go` | El gateway: el servidor compatible con OpenAI y Anthropic, la CLI y el panel embebido. Es el que se ejecuta en todas las plataformas. | Linux, macOS, Windows |
| `nox9go-tray` | Un icono en la bandeja del sistema de Windows que arranca y para el gateway, y abre el panel. No sirve peticiones por sí mismo: habla con `nox9go`. | Solo Windows |

`make build` produce el primero y `make tray` el segundo. En Windows puedes usar `scripts/start-nox9go.ps1` para arrancar gateway y bandeja juntos y abrir el panel, o `scripts/build-nox9go.ps1` para un menú que detiene, compila el frontend y los binarios con la `VERSION` embebida, y arranca — sin escribir los cuatro comandos a mano; en Linux y macOS no hay bandeja y el gateway se gestiona con `nox9go start` / `status` / `stop` o con `nox9go service install`.

---

### Herramientas adicionales

- **Túneles:** expone el gateway temporalmente mediante Cloudflare quick tunnel o Tailscale. Se gestiona desde el panel (`GET /api/tunnel/status`, `POST /api/tunnel/enable`, `POST /api/tunnel/disable`, más `GET /api/tunnel/tailscale-check` y `POST /api/tunnel/tailscale-enable` / `tailscale-disable`) y guarda el estado en el directorio de datos; no tiene comando de CLI propio.
- **CliToolsView / adaptador Pi:** conecta herramientas de línea de comandos al mismo catálogo de proveedores, cuentas y combos del panel.

---

## Preguntas frecuentes

### ¿NOX9GO cobra algo?

No. Es software que ejecutas en tu propia máquina. Los posibles costes dependen exclusivamente de los proveedores que configures.

### ¿El coste mostrado en el panel es una factura?

No. El panel calcula un coste estimado equivalente al uso de APIs de pago. Sirve para comparar ahorro, no para facturar.

### ¿RTK altera la respuesta del modelo?

RTK comprime la salida de herramientas antes de enviarla al modelo. Si el filtro falla o el resultado sería mayor que el original, se conserva el texto sin modificar.

### ¿Puedo usarlo sin pagar nada?

Sí. Puedes configurar proveedores gratuitos como OpenCode Free, Kiro AI o Gemini CLI y crear un combo con failover entre ellos.

### ¿Necesito Node.js para ejecutarlo?

No. Node.js y Bun solo son necesarios para compilar el dashboard desde el código fuente. El binario final es autónomo.

---

## Cómo accede a los proveedores (léelo antes de usar los proveedores "web")

NOX9GO habla con cada proveedor por su API oficial siempre que exista una. Pero algunos de los proveedores que ofrece funcionan de otra forma, y conviene saberlo antes de conectarlos y no descubrirlo después:

- **Reutiliza sesiones de navegador.** Para los proveedores que no tienen API pública (por ejemplo `perplexity-web`, `deepseek-web`, `gemini-web`, `chatgpt-web`, `grok-web`, `muse-web` y `uc-web`), el gateway puede leer la cookie de sesión de Chrome o Firefox en tu equipo para enviar las peticiones como lo haría el navegador. Eso significa que el proceso puede leer y descifrar el almacén de cookies de tu perfil.
- **Imita al cliente oficial.** En varios de estos casos el gateway se presenta ante el servicio con la identidad y la huella de red del cliente o CLI oficial (cabeceras de versión, huella TLS, marcas específicas de cada servicio). Es intencionado: es lo que hace que el servicio acepte la petición.
- **Esto puede incumplir los términos del servicio.** Muchos proveedores prohíben expresamente el acceso automatizado fuera de su API, o hacerlo con un cliente que no es el suyo. Usado contra un servicio de pago sin autorización, puede además contravenir normas sobre acceso no autorizado en tu jurisdicción.

Por eso:

- Úsalo con **tu propia cuenta**, en un equipo del que eres responsable.
- No lo uses para revender acceso, para compartir una cuenta de suscripción con terceros ni para eludir un límite de plan.
- Los proveedores con API oficial no tienen ninguna de estas características y son la opción recomendada para cualquier uso que no sea personal.
- Esta sección no es una autorización ni un consejo legal: cada usuario decide qué conecta y asume las consecuencias, como se detalla en el aviso legal de abajo.

---

## Aviso legal / Disclaimer

NOX9GO es un proyecto de software experimental desarrollado para fines de **investigación, interoperabilidad técnica y uso personal privado**.

- El software se proporciona "tal cual" (*as-is*), bajo licencia MIT, sin garantías explícitas ni implícitas de disponibilidad, rendimiento o idoneidad para un fin específico.
- Cada usuario u operador es el único responsable de asegurar que el uso del software cumpla con los Términos y Condiciones de Servicio (ToS), políticas de uso aceptable y límites contractuales de las APIs y proveedores de terceros con los que decida conectarse.
- Los desarrolladores y colaboradores de NOX9GO no asumen ninguna responsabilidad por el mal uso, suspensión de cuentas, cargos de facturación o cualquier otra consecuencia derivada del uso de servicios de terceros a través de este gateway.

---

## Enlaces

- Proyecto original: [9Router](https://github.com/decolua/9router)
- Mantenedor: [Pacoaldev](https://github.com/Pacoaldev)
- Panel local: <http://localhost:20130>

<div align="center">

**NOX9GO** · Un gateway, muchas rutas, menos interrupciones.

</div>

---

<p align="center">
  <a href="https://github.com/Gentleman-Programming/gentle-ai">
    <img width="220" src="https://raw.githubusercontent.com/Gentleman-Programming/gentle-ai/main/docs/assets/brand/built-with-gentle-ai.png" alt="Built with Gentle-AI" />
  </a>
</p>
