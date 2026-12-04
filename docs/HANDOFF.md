# Bookmark Curator — Handoff / compact de contexto

> Documento interno de traspaso. Última actualización: **2026-12-03**.
> Reemplaza la memoria del chat anterior. Leer completo antes de escribir código.
>
> Convención: **cerrado** = decisión tomada por el Navigator, no re-litigar sin autorización.
> **Propuesta** = borrador técnico que la spec puede refinar.

---

## 1. Qué es Bookmark Curator

**Bookmark Curator es un organizador de marcadores de Chrome, local-first, para agentes de IA.**

El nombre es la tesis del producto: un **curador** selecciona, organiza y conserva; no tira nada. Esa es también la regla de seguridad del organizador.

- **Problema:** los agentes de IA pueden leer y escribir archivos, pero no tienen una forma segura y local de organizar los marcadores de Chrome.
- **Solución:** extensión de Chrome + binario Go local + servidor MCP. El agente propone un plan, el usuario lo revisa, se aplica con snapshot y se puede verificar/deshacer. Un solo `bmk mcp` sirve a cualquier harness MCP (Claude Code, Codex, OpenCode, Cursor…).
- **Diferenciador:** organizador seguro. Nunca borra marcadores. Plan → apply → verify → undo.
- **Licencia:** MIT.
- **Repo:** `C:\Users\hp\Desktop\Proyectos\bookmark-curator` (aún no publicado).
- **GitHub previsto:** `github.com/MrErov/bookmark-curator` (cuenta personal `MrErov`).

---

## 2. Estado actual (2026-12-03)

- La carpeta del proyecto **ya existe**. Está en modo greenfield: no hay scaffold ni código de producción.
- Se copiaron `.meta-skills/` y `templates/` del checkout local de Poseidon.
- `config.yaml` está configurado para usar **OpenCode** como executor.
- `docs/HANDOFF.md` (este archivo), `docs/BACKLOG.md`, `README.md` y `AGENTS.md` son la base de contexto.
- **Phase 0 de Poseidon COMPLETADA** el 2026-12-03. Generó `docs/context/`: `00-overview.md`, `01-dependency-map.md`, `02-risk-register.md`, `product-docs.md`, `poseidon-workflow.md`, `operator-tooling.md`. 3 contextos, 9 riesgos. El siguiente paso es aprobar US-001 y correr Phase 1a.
- `poseidon doctor` ya está en verde: `.meta-skills`, `templates`, `config.yaml`, OpenCode y Herdr detectados.
- **Identidad renombrada** el 2026-12-03: `mcp-keel` → `bookmark-curator`, CLI `bmk`, native host `com.bookmarkcurator.host`. La carpeta del proyecto también se renombró.
- **Repositorio git inicializado** el 2026-12-03 con el baseline (docs + workflow). Sin remoto todavía; `gh` CLI no está instalado.
- Toolchain de la máquina:
  - Windows 10/11, PowerShell.
  - Go **1.27.4** (`C:\Users\hp\AppData\Local\Programs\go\bin\go.exe`). Se añadió ese directorio al `PATH` de usuario; una sesión de OpenCode ya abierta puede necesitar reinicio para heredarlo.
  - Node **22.22.3**, npm **11.16.0**. Bun no está instalado.
  - Git **2.53.0**. Identidad global: `MrEROV <eurickramiro.ospinovelasquez@gmail.com>`.
  - `gh` CLI no está instalado.
  - OpenCode **1.19.5** (`C:\nvm4w\nodejs\opencode.CMD`).
  - Poseidon Agent **4.1.3** en `C:\Users\hp\Desktop\Proyectos\poseidon-agent`.
  - Herdr (`hc`) instalado; `poseidon doctor` lo detecta. Es una alternativa al executor simple de OpenCode, pero añade complejidad.
- **Bloqueo local:** `poseidon.exe` está bloqueado por Application Control de Windows. Usar el módulo Python del venv (ver §15); no intentar ejecutar el `.exe`.

---

## 3. Decisiones cerradas

| Área | Decisión |
|------|----------|
| Nombre | `bookmark-curator` (marca **Bookmark Curator**). CLI/binario `bmk`; roles `bmk mcp`, `bmk host`, `bmk register`, `bmk unregister`, `bmk doctor`. Paquete npm y repo `MrErov/bookmark-curator`; native host `com.bookmarkcurator.host`. Verificado libre en npm y GitHub el 2026-12-03. Renombrado desde `mcp-keel` antes de Phase 0: el nombre náutico obligaba a un disclaimer y no comunicaba el producto. |
| Semántica | Es un **bookmark organizer**. El nombre debe leerse en la primera frase del README como "bookmark organizer for Chrome driven by MCP", no como una metáfora. |
| Licencia | MIT, copyright 2026 MrErov y contribuidores. |
| Construcción | Desde cero. **No fork** de `wickes1/chromium-bookmarks-mcp`. |
| Upstream permitido | Solo tres patrones MIT, con atribución en `NOTICE`: registro de native host, framing de Native Messaging y keepalive con offscreen document. |
| Stack | Go para el binario local; TypeScript + **WXT** para la extensión Chrome MV3. |
| Binario | Un solo ejecutable Go con roles: `mcp`, `host`, `register`, `unregister`, `doctor`. |
| Transporte | Extensión ↔ Native Messaging ↔ `bmk host` ↔ WebSocket loopback con token ↔ `bmk mcp` ↔ cliente MCP por stdio. |
| Motivo de Native Messaging | Una extensión publicada no puede autenticar de forma segura un servidor WS local. Chrome autentica el native host y limita qué extensión puede lanzarlo. |
| Motivo de WS + token | Cierra el puerto HTTP abierto 19420 del upstream y evita colisiones de puerto. El puerto es efímero y solo escucha en 127.0.0.1. |
| Direccionamiento | **Path-based** (`/Programación/05 IA/...`), nunca IDs numéricos como interfaz de usuario. Los IDs de Chrome son internos. |
| Organizador | Motor puro en Go, testeable, del lado del servidor. La extensión es un ejecutor tonto de primitivas. |
| Seguridad del organizador | Nunca borra. Los dudosos van a "Pendientes de clasificar". Los redundantes se marcan, no se eliminan. |
| Alcance v1 | Organizador seguro + CRUD + búsqueda. **Sin** búsqueda semántica, **sin** nube, **sin** sync, **sin** Firefox/Safari. |
| Distribución v1 | Binarios GoReleaser + npm + extensión load unpacked. Chrome Web Store después. |
| API | `api/bridge.schema.json` como única fuente de verdad del contrato extensión↔host. |
| Idioma del producto | Documentación pública en inglés; el usuario y las conversaciones en español. La UI puede empezar en español/inglés según la spec. |

---

## 4. Arquitectura

```text
Cliente de IA (Claude, Codex, OpenCode, ...)
        │  MCP sobre stdio
        ▼
  bmk mcp
        │  WebSocket 127.0.0.1:<puerto efímero> + token
        ▼
  bmk host  ◄── Native Messaging (stdio) ──►  Extensión Chrome MV3
        │                                              │
        │                                              ▼
        │                                       chrome.bookmarks
        ▼
  bridge.json (puerto, token, pid, versión)
```

### Ciclo de vida

1. La extensión abre un puerto Native Messaging al arrancar Chrome (o al activarse).
2. Chrome lanza `bmk host` y lo autentica contra `allowed_origins`.
3. El host abre un WebSocket en `127.0.0.1:0` (puerto efímero), genera un token aleatorio y escribe `bridge.json` con permisos restrictivos.
4. `bmk mcp` lee `bridge.json`, conecta al WS, presenta el token y hace `ping`.
5. El host traduce peticiones del MCP a mensajes Native Messaging; la extensión ejecuta primitivas de `chrome.bookmarks` y responde.
6. Si el puerto Native Messaging se cierra, el host termina, borra `bridge.json` y el MCP devuelve un error accionable ("abre Chrome con la extensión habilitada").
7. El MCP **no** lanza Chrome. Si no hay bridge, no inventa uno.

### Archivos locales (propuesta)

- `%APPDATA%\bookmark-curator\bridge.json` (Windows).
- `%APPDATA%\bookmark-curator\native\com.bookmarkcurator.host.json`.
- Registro Windows: `HKCU\Software\Google\Chrome\NativeMessagingHosts\com.bookmarkcurator.host` → ruta del manifest.
- Nombre del host: `com.bookmarkcurator.host`.
- `bridge.json`: `schemaVersion`, `port`, `token`, `pid`, `extensionId`, `version`, `startedAt`.
- Token: 32 bytes aleatorios, nunca en logs. En Windows, proteger con ACL; en Unix, modo `0600`.

### Límites conocidos de v1

- Un perfil de Chrome activo a la vez. Multi-perfil/multi-ventana queda para después (posible `bridge.<profile>.json`).
- El host muere si Chrome cierra el puerto Native Messaging; el offscreen keepalive debe mantenerlo vivo mientras Chrome esté abierto.
- No hay daemon independiente ni servicio de Windows en v1.

---

## 5. Contrato y API

### 5.1 Fuente de verdad

`api/bridge.schema.json` describe el sobre y las primitivas. Se escribirá en F1. El contrato MCP (herramientas que ve el agente) es separado del contrato bridge (primitivas que ejecuta la extensión).

### 5.2 Sobre (propuesta)

```json
{
  "id": "req-123",
  "type": "request | response | event",
  "method": "tree.get",
  "params": {},
  "result": {},
  "error": { "code": "E_NOT_FOUND", "message": "...", "data": {} }
}
```

- `id` correlaciona request/response.
- `type` distingue petición, respuesta y evento.
- Errores con código estable, no strings libres.
- Códigos previstos: `E_INVALID`, `E_NOT_FOUND`, `E_CONFLICT`, `E_CHROME`, `E_TIMEOUT`, `E_NO_BRIDGE`, `E_BAD_TOKEN`, `E_UNSUPPORTED`.
- Evento previsto: `bookmarks.changed` para invalidar cachés.

### 5.3 Primitivas de la extensión (propuesta)

| Método | Propósito |
|--------|-----------|
| `ping` | Handshake, versión de extensión y de Chrome. |
| `tree.get` | Árbol completo o de un subárbol, con counts. |
| `node.get` | Nodo por ID o path. |
| `search` | Búsqueda por título/URL, con límite. |
| `bookmark.create` | Crear marcador o carpeta. |
| `bookmark.update` | Cambiar título/URL. |
| `bookmark.move` | Mover a otro padre/índice. |
| `bookmark.remove` | Borrado explícito; solo tras snapshot y confirmación. |
| `batch` | Varias operaciones con `stopOnError`; resultados por operación. |

La extensión **no** decide clasificaciones ni políticas. Solo ejecuta y valida lo mínimo.

### 5.4 Path addressing

- Raíz: `/`.
- Separador: `/`.
- Escapes: `\/` para una barra literal en un título; `\\` para backslash.
- Segmentos vacíos no permitidos; carpetas con título vacío se direccionan por ID.
- Los paths se resuelven contra el árbol actual antes de escribir.
- Nunca usar el índice como identidad estable.

### 5.5 Snapshot

- Árbol canónico con IDs de Chrome, títulos, URLs, fechas, padre e índice.
- Counts: carpetas, marcadores, total, URLs únicas.
- Hash/versión del esquema para detectar snapshots incompatibles.
- El snapshot se guarda antes de cualquier operación masiva y es la base del undo/restore.

---

## 6. Organizador seguro (núcleo del producto)

### Flujo obligatorio

1. **Snapshot** del árbol actual.
2. **Analizar**: carpetas, duplicados, huérfanos, títulos ruidosos, elementos sin clasificar.
3. **Plan**: crear carpetas, mover y renombrar. Sin borrar.
4. **Diff**: antes/después, counts, URLs únicas, operaciones propuestas.
5. **Aplicar** solo con aprobación explícita y snapshot vigente.
6. **Verificar**: counts, URLs únicas, IDs/GUIDs disponibles, nodos desaparecidos.
7. **Undo**: plan inverso o restore del snapshot si la verificación falla.

### Reglas

- **Nunca borrar.** Ni el organizador ni una opción "limpiar" en v1.
- Dudosos → carpeta de pendientes (nombre configurable; el caso real usó `Pendientes de clasificar`).
- Redundantes → se marcan (por ejemplo, título con prefijo o metadata), no se eliminan.
- El plan es determinista y revisable; no se aplica "sobre la marcha".
- Aplicación idempotente: reintentar no debe duplicar movimientos ni crear carpetas repetidas.
- Si un nodo desapareció entre snapshot y apply, detener y reportar; no continuar a ciegas.
- Operar solo dentro del scope seleccionado; no tocar el resto del árbol.
- Dry-run por defecto. `apply` exige confirmación y snapshot.
- La taxonomía del caso real (9 categorías numeradas) **no** es un default del producto; es evidencia de validación.

### Primitivas del plan (propuesta)

- `createFolder(path, title)`
- `move(nodeId, targetPath, index?)`
- `rename(nodeId, title)`
- `updateUrl(nodeId, url)` (solo con justificación)
- `mark(nodeId, reason)` (metadata, no borrado)

---

## 7. Herramientas MCP v1 (planificadas)

| Herramienta | Propósito | Notas de seguridad |
|-------------|-----------|--------------------|
| `bookmark_tree` | Árbol completo o subtree. | Lectura. |
| `bookmark_list` | Hijos de una carpeta/path. | Lectura. |
| `bookmark_search` | Buscar por título/URL. | Lectura. |
| `bookmark_get` | Detalle de un nodo/path. | Lectura. |
| `bookmark_create` | Crear marcador/carpeta. | Snapshot si es masivo. |
| `bookmark_update` | Renombrar/actualizar URL. | Snapshot. |
| `bookmark_move` | Mover nodo. | Snapshot. |
| `bookmark_delete` | Borrado explícito. | Solo con `confirm: true` y snapshot; nunca lo usa el organizador. |
| `bookmark_duplicates` | Detectar duplicados. | Solo lectura; marca, no borra. |
| `bookmark_export` | Exportar JSON. | Lectura. |
| `bookmark_import` | Importar JSON. | Plan + snapshot; no duplicar. |
| `bookmark_dead_links` | Comprobar enlaces. | Opt-in, red; no bloquea el resto. |
| `bookmark_snapshot` | Crear snapshot. | Base de undo. |
| `bookmark_restore_snapshot` | Restaurar snapshot. | Confirmación explícita. |
| `bookmark_plan_organize` | Generar plan. | No escribe. |
| `bookmark_apply_plan` | Aplicar plan. | Requiere plan + snapshot. |
| `bookmark_verify_tree` | Verificar invariantes. | Solo lectura. |
| `bookmark_undo_plan` | Deshacer último plan. | Plan inverso o restore. |

Los nombres pueden ajustarse en la spec, pero la separación **plan/apply/verify/undo** es cerrada.

---

## 8. Roadmap

| Fase | Entregable | Criterio de salida | Estimación |
|------|-----------|--------------------|------------|
| **F0** | Bootstrap del repo + workflow Poseidon. | `poseidon doctor` verde, contexto y backlog listos. | Hecho en gran parte. |
| **F1** | Bridge + registro + ping. | `register` idempotente; extensión abre Native Messaging; `doctor` detecta bridge; `ping` responde. | ~3–4 días. |
| **F2** | Lectura + export. | Árbol canónico, search/list/get, export JSON, tests. | ~3 días. |
| **F3** | Motor del organizador. | Plan + diff + duplicados + pendientes, sin escribir. | ~4–5 días. |
| **F4** | Escritura + snapshot + verify + undo. | Apply atómico por operación, verificación y undo probados. | ~4–5 días. |
| **F5** | Popup + onboarding. | Estado del bridge, versión, instrucciones, permisos. | ~2–3 días. |
| **F6** | Docs + release. | GoReleaser, npm, zip, README, demo, NOTICE. | ~3–4 días. |

Total estimado: ~2 semanas para F0–F4 y ~1 semana para F5–F6. Es una estimación, no un compromiso.

---

## 9. Distribución

- **Binarios:** GoReleaser para Windows/macOS/Linux (amd64 + arm64). Un solo binario con roles.
- **npm:** paquete `bookmark-curator` para que el cliente MCP se instale con `npx`/npm. Estrategia de binarios por plataforma a decidir en spec: `optionalDependencies` por plataforma (estilo esbuild) o descarga en postinstall. Preferible `optionalDependencies` para evitar scripts de instalación frágiles.
- **Extensión:** build WXT + zip; v1 se carga como unpacked. El usuario ejecuta `bmk register` una vez.
- **Chrome Web Store:** después de v1. Requiere revisión, política de Native Messaging y un ID de extensión estable.
- **Extension ID:** se fijará con una clave pública en el manifest para que `allowed_origins` sea determinista en desarrollo. La clave privada de la store no se commitea.

---

## 10. Caso de validación real (no re-ejecutar)

La reorganización de la carpeta "Programacion" del usuario ya se completó y verificó. **No volver a ejecutarla.**

- 180 URLs únicas: 165 en `Programación` + 15 en `Pendientes`.
- Barra total: 570 marcadores, estable en varias comprobaciones.
- 9 categorías numeradas + subcarpetas de pendientes: `No es programación` (5), `Por identificar` (6), `Redundantes` (4).
- 66 títulos normalizados.
- 173 marcadores originales conservaron ID/GUID; 7 desaparecieron a mitad de ejecución y se recrearon con IDs 840–846 desde el backup.
- 3 enlaces MEGA volvieron desde `IMPORTANTE/Mega`.
- La extensión temporal `poiejbannhaecbmomefekdbopkjpbcne` y su carpeta `bm-helper` se eliminaron.

Backups:

- Original: `C:\Users\hp\AppData\Local\Temp\opencode\bookmark-backups\2026-12-03-programacion\AccountBookmarks-588eac25bf6d.json`
- Final verificado: `C:\Users\hp\AppData\Local\Temp\opencode\bookmark-backups\2026-12-03-programacion\bookmarks-final-after-reorg.json`
- Export final: `C:\Users\hp\Downloads\bookmarks-final.json`

Lecciones usadas por el organizador:

- `chrome.bookmarks.move` conserva ID/GUID/date_added (validado con el helper).
- `bookmarkManagerPrivate.cut/paste` recrea nodos; no usar APIs privadas en el producto.
- Mover entre padres debe omitir `index`; `index: 9999` lanza error.
- Nunca editar `AccountBookmarks` en disco: Chrome restaura desde `EncryptedAccountBookmarks2`.
- Los nodos pueden desaparecer por sync de cuenta; el apply debe detectarlo y detenerse.

---

## 11. Chrome / MV3: notas técnicas

- Permisos previstos de la extensión: `bookmarks`, `nativeMessaging`, `storage`, `alarms`, `offscreen`.
- MV3 service worker no es permanente. El puerto Native Messaging se mantiene con un offscreen document y alarmas; patrón atribuido al upstream.
- `chrome.bookmarks` no expone GUID públicamente; el snapshot usa IDs de Chrome. GUID solo se verifica si se lee el export/archivo, y el producto no debe editar archivos.
- `chrome.bookmarks.move` entre padres: omitir `index`.
- Crear/mover en lote no es transaccional. El plan debe aplicarse operación por operación con `stopOnError` y verificación posterior.
- El host debe validar el origen de la extensión (`allowed_origins`) y el token del WS. No confiar solo en el puerto loopback.
- No abrir el puerto HTTP 19420 del upstream. No hay endpoint HTTP en v1.

---

## 12. Upstream y licencias

- Referencia: `https://github.com/wickes1/chromium-bookmarks-mcp` (MIT, Copyright © 2026 Wickes1).
- Se adaptan **solo patrones de diseño**: registro de native host, framing de Native Messaging, keepalive con offscreen document.
- No se copia el proyecto completo. Si en el futuro se adapta código literal, conservar el aviso de copyright y actualizar `NOTICE`.
- `NOTICE` debe incluir el texto MIT del upstream y la lista de archivos/patrones afectados.
- Bookmark Curator: MIT, Copyright © 2026 MrErov y contribuidores.

---

## 13. Mercado y diferenciación

- **Bookmark Sorter:** ~3k usuarios, 3.7★, basado en reglas, sin IA/MCP. Valida la demanda de organización, pero no el enfoque agente.
- **chromium-bookmarks-mcp:** ya cubre extensión + MCP; 19 herramientas; usa Native Messaging + HTTP en el puerto 19420. No tiene organizador seguro con plan/verify/undo.
- **Bookmark Curator:** local-first, sin nube, con un organizador que no borra y un flujo auditable. La seguridad y la reversibilidad son el mensaje, no "otro MCP de bookmarks".
- No competir por cantidad de herramientas; competir por confianza y por el caso "reorganiza mi árbol sin perder nada".

---

## 14. Riesgos y preguntas abiertas

1. **Multi-perfil de Chrome:** un solo `bridge.json` puede colisionar. Resolver en F1 con lock y, si hace falta, archivos por perfil.
2. **Extension ID:** fijar la clave pública en desarrollo; documentar cómo cambiar el ID en la store.
3. **Empaquetado npm:** decidir `optionalDependencies` vs postinstall; probar en Windows sin admin.
4. **Taxonomía del organizador:** ¿reglas deterministas, sugerencias del cliente MCP, o ambas? v1 debe ser explicable y testeable; la IA puede proponer, el motor valida.
5. **Duplicados:** normalización de URL (host, trailing slash, tracking params) debe especificarse con casos de prueba; marcar no borrar.
6. **Permisos de OpenCode en Poseidon:** `opencode run` no recibe `--auto` desde el executor simple. Si una fase se queda esperando permisos, revisar la configuración de OpenCode del proyecto; no auto-aprobar a ciegas.
7. **Chrome Web Store:** Native Messaging requiere que el usuario instale el host; la revisión puede tardar. No bloquear v1.
8. **i18n:** documentación pública en inglés; UI inicial según spec. No mezclar idiomas en un mismo texto de producto.

---

## 15. Cómo continuar con Poseidon

### 15.1 Estado del workflow

- `.meta-skills/` y `templates/` ya están copiados en este repo.
- `config.yaml` usa OpenCode para todos los roles; no requiere API key.
- `scripts/poseidon.ps1` envuelve el venv de Poseidon porque `poseidon.exe` está bloqueado por Application Control.

### 15.2 Comandos

Desde `C:\Users\hp\Desktop\Proyectos\bookmark-curator`:

```powershell
# Salud del entorno (no ejecuta una fase)
.\scripts\poseidon.ps1 doctor
.\scripts\poseidon.ps1 status

# Fase 0: mapear el baseline greenfield
.\scripts\poseidon.ps1 run --phase 0 --executor opencode
```

Si PowerShell bloquea el script por execution policy:

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File .\scripts\poseidon.ps1 doctor
```

Salida esperada de Phase 0: `docs/context/00-overview.md`, `01-dependency-map.md`, `02-risk-register.md` y los contextos acotados. En un repo vacío documentará el baseline, no inventará arquitectura.

> Phase 0 puede tardar varios minutos. Si se lanza desde una sesión de OpenCode, usar un timeout amplio o ejecutarlo en background; el timeout por defecto de la herramienta de shell puede cortarlo antes de que termine.

### 15.3 Primera historia

Después de Phase 0, el Navigator debe aprobar la primera historia. Candidata: **US-001, registro idempotente del native host** (ver `docs/BACKLOG.md`).

Crear `specs/US-001.md` con la historia en formato "Como / quiero / para" y el fuera de alcance. Luego:

```powershell
.\scripts\poseidon.ps1 run --phase 1a --spec specs/US-001.md --context docs/context/00-overview.md --executor opencode
```

Poseidon generará `specs/US-001.spec.md`. El gate exige auditoría antes de TDD:

```powershell
.\scripts\poseidon.ps1 run --phase 1b --spec specs/US-001.spec.md --context docs/context/00-overview.md --executor opencode
```

No saltar fases ni escribir código antes de que la spec esté `audited`/`approved`.

### 15.4 Nota sobre el ejecutor OpenCode

Poseidon invoca `opencode run` y le pasa el prompt por stdin. No añade `--auto` en el executor simple. Si OpenCode se detiene pidiendo permisos:

- Revisar la configuración de permisos de OpenCode para este proyecto.
- **Modelo obligatorio en esta máquina:** el `opencode.jsonc` global define `models`/`providers` con sintaxis que OpenCode 1.19.5 descarta (`unsupported`), y su `model` por defecto (`nvidia/nvidia/moonshotai/kimi-k3.1-pro`) tiene el prefijo `nvidia/` duplicado, así que no resuelve. Pasar siempre `--model` con un ID de `opencode models`.
  - **No usar el modelo del chat para las fases.** La sesión interactiva y el `opencode run` anidado comparten la misma cuota gratuita de `opencode/*`; lanzar una fase con `opencode/deepseek-v4.1-flash-free` compite con la conversación y produce `Free usage limit` en uno u otro lado. Reservar DeepSeek free para el chat.
  - `nvidia/nvidia/nemotron-3.5-lightning-30b-a3b`: primera opción para fases; rápido cuando NVIDIA no está limitando.
  - `nvidia/moonshotai/kimi-k3.1-pro`: mejor calidad, pero lento; puede no terminar en los 300 s que impone Poseidon y sufre 429 intermitentes.
  - **Regla práctica:** si una fase no produce salida en ~4 min, matar el árbol de procesos y cambiar de modelo o esperar. Revisar `C:\Users\hp\.local\share\opencode\log\opencode.log` para ver `stream error` / `429`.
  ```powershell
  .\scripts\poseidon.ps1 run --phase 1b --executor opencode --model nvidia/nvidia/nemotron-3.5-lightning-30b-a3b ...
  ```
  Arreglo de fondo pendiente: corregir `model` en el config global y migrar el bloque `providers` al formato `provider` de la V1.
- **Pitfall: Poseidon pisa el artefacto con el resumen del agente.** El prompt le dice al agente "escribe tu artefacto en `<ruta>`" y el agente lo hace con sus tools, pero al terminar Poseidon guarda el **mensaje final** (un resumen de 3 líneas) sobre esa misma ruta. Resultado: spec/audit/drift de 97 líneas reemplazado por un párrafo. Ocurrió en Phase 1a.
  - Recuperación: `.\scripts\recover-artifact.ps1 -Artifact specs/US-001.spec.md` lee `opencode.db`, encuentra el último `write`/`edit` de esa ruta y restaura el contenido. `-DryRun` lo imprime.
  - Aplica a todos los fases con executor local; revisar el tamaño del artefacto después de cada corrida.
  - Arreglo de fondo (pendiente, repo Poseidon): no sobrescribir un artefacto que el executor local ya escribió.
- Herdr (`hc`) **sí está instalado** en esta máquina. Como alternativa:
  `.\scripts\poseidon.ps1 run --phase 0 --executor herdr --herdr-agent opencode`
  Herdr usa `auto_approve: true` por defecto; es cómodo, pero auto-aprueba acciones. No usarlo a ciegas en fases que escriben archivos.
- No aprobar acciones destructivas a ciegas. Este proyecto trata de seguridad de datos.

### 15.5 Prompt sugerido para la nueva sesión

```text
Lee AGENTS.md y docs/HANDOFF.md completos. Eres el agente operador; yo soy el Navigator
del proyecto Bookmark Curator. No escribas código todavía. Ejecuta y revisa la Fase 0 de Poseidon
con .\scripts\poseidon.ps1; luego propón US-001 a partir de docs/BACKLOG.md para que yo la
apruebe. Respeta las decisiones cerradas y las reglas de seguridad del handoff.
```

---

## 16. Definición de "hecho" para v1

- Un usuario puede instalar el binario, registrar el native host y cargar la extensión unpacked siguiendo el README.
- El agente puede leer el árbol, buscar, crear/mover/renombrar y exportar.
- El organizador produce un plan sin escribir, muestra el diff y solo aplica con aprobación + snapshot.
- La verificación detecta counts incorrectos, URLs duplicadas y nodos desaparecidos.
- El undo restaura el estado previo o aplica el plan inverso, con tests.
- El organizador nunca borra un marcador en ningún camino.
- Tests unitarios del motor + tests de integración del bridge + un E2E manual documentado.
- `go test ./...`, build de Go, build de WXT y `poseidon doctor` en verde.
- README, LICENSE, NOTICE, docs de arquitectura y referencia de herramientas publicados.
