# Arquitectura

```
navegador ── Vite/React (web/) ──/api──► API Go (Fiber v3, cmd/api)
                                          │  sesiones, permisos, vistas, export, agente SSE
                                          │
                               Postgres 16 ◄── worker (river, cmd/worker)
                     (datos, cola river,      │  clona (--depth 500, temp dir), analiza, mide
                      resultados, caché IA)   ▼
                                          pipeline de análisis (internal/analysis)
                                          IA: agy → LM Studio → Anthropic (internal/ai)
```

## Paquetes

| Paquete | Rol |
|---|---|
| `internal/analysis/inventory` | Etapa 1. Archivos, lenguajes, manifiestos, Dockerfiles, k8s, compose, `.proto`, CODEOWNERS. Ignora vendor, node_modules, binarios y archivos > 1 MB. |
| `internal/analysis/config` | Variables de entorno y URLs en compose/k8s/`.env.example`/`application.yml`/`appsettings.json`, para resolver a qué servicio apunta un cliente. |
| `internal/analysis/symbols` + `queries/<lang>/facts.scm` | tree-sitter (Go, Java, C#, Python, TS/TSX, JS). Funciones, llamadas, anotaciones, imports, enums y constantes. Parser propio de `.proto`. |
| `internal/analysis/repotype` | Etapa 2. Clasifica el repo: monorepo, servicio, frontend, librería o aplicación (ver abajo). |
| `internal/analysis/detect` | Etapa 3. Entradas (HTTP, gRPC, consumidores, crons) y salidas (HTTP, gRPC, produce, DB) con evidencia `archivo:línea`. |
| `internal/analysis/findings` | Hallazgos: `dual-write`, `consumer-no-dlq`, `no-timeout`, `contract-unversioned`, `no-codeowners`. |
| `internal/analysis/states` | Máquinas de estado a partir de enums de estado y asignaciones. Transición dominante o fuera de patrón, estados sin tests. |
| `internal/analysis/monorepo` | Paquetes, capas, dependencias declaradas e importadas, ciclos, huérfanos y violaciones de límites. |
| `internal/analysis/codemetrics`, `gitlog` | LOC, complejidad, duplicación, fan-in/out y salud. Churn, autores y bus factor (solo con historial git). |
| `internal/graph` | Etapa 4. Grafo del workspace: nodos repo/infra y aristas sync/async/dep. Une salidas con entradas por ruta, RPC, tópico o URL. |
| `internal/analysis/flows` | Un flujo por cada entrada (HTTP, gRPC, consumidor, cron), con su diagrama de secuencia: componentes internos si se queda en un repo, repos si cruza. Despacho por tipos declarados. Flujo crítico (el que cruza más repos). Casos de uso. |
| `internal/analysis/datamodel` | Modelo de datos del workspace: tablas y columnas (DDL y ORMs), relaciones, consultas y puntos sensibles. Vista «Datos», `GET /api/workspaces/:ws/data-model`, export `data` (Mermaid `erDiagram`/SVG) y tool `get_data_model`. |
| `internal/analysis/inspect` | Vistas «Seguridad» y «Calidad»: reglas estáticas por repo (Go, Java, C#, Python, JS/TS y configuración) sobre el texto con comentarios blanqueados, los hechos de tree-sitter, las entradas/salidas de `detect` y el modelo de datos. `GET /api/workspaces/:ws/security|quality`, `POST …/findings/fix` (IA), export `security|quality?format=md` y tools `get_security_findings`/`get_quality_findings`. Contrato: `docs/INSPECTIONS_CONTRACT.md`. |
| `internal/analysis/people` | Vista «Personas»: a quién preguntar por cada archivo y área (autoría de las líneas actuales con `git blame -w -M -C` de los 150 archivos principales + cambios recientes ponderados), actividad semanal y calendario, notas de intención (TODO/FIXME/NOTE/deprecated) con autor, CODEOWNERS como dueños declarados y PRs de GitHub (opcional, ≤ 30 llamadas de lectura). Sin emails. `GET /api/workspaces/:ws/people`, `…/people/file`, `…/people/line`, tool `who_knows` y sección del informe. Contrato: `docs/PEOPLE_CONTRACT.md`. |
| `internal/analysis/importance` | Teoría del sistema determinista: archivos clave, ruta de lectura, decisiones, conceptos y dueños. |
| `internal/analysis/pipeline` | Orquesta las etapas. `Prepare` por repo (paralelizable), `Finish` con el índice de protos del workspace y luego las etapas del workspace. Tests golden sobre `testdata/repos`. |
| `internal/metrics` | Salud de código y hotspots. DORA y flujo de PRs desde la API de GitHub. Cobertura desde un informe cargado, artefactos de Actions o el repo (`internal/analysis/coverage`). Estado de cada fuente (`BuildSources`). |
| `internal/github` | Cliente go-github, OAuth y clonado seguro. |
| `internal/jobs` | Job de river `analyze_workspace`: clona, analiza, mide y guarda en una sola transacción (fuentes de cada commit reemplazadas enteras, locks por repo en orden fijo; poda a `ANALYSIS_KEEP_RESULTS`). Un análisis activo por workspace (`StartAnalysis`, índice único parcial); latido cada 30 s y `ReapStale` cierra los de un proceso muerto; 3 intentos solo para fallas transitorias. Seed del demo. |
| `internal/ai` | Proveedores, agente (máx. 8 pasos, tools de solo lectura), citas, teoría IA y troubleshooting. |
| `internal/api` | Rutas HTTP, sesiones, CSRF, permisos por repo, exportación SVG/Mermaid. |
| `internal/report` | Informe exportable del workspace: un modelo de secciones y dos renderizadores (Markdown con Mermaid, HTML A4 autocontenido). `report/pdf` imprime el HTML con Chrome headless sin red. `GET /api/workspaces/:ws/report.md|html|pdf`. |
| `internal/store` | Migraciones goose, consultas sqlc, cifrado AES-GCM de tokens. |

## Heurística de tipo de repo (etapa 2)

Se aplica en orden y gana la primera regla que se cumple:

1. **Monorepo**: hay un archivo de workspace en la raíz (`pnpm-workspace.yaml`, `turbo.json`, `nx.json`, `lerna.json`, `go.work`, `workspaces` en `package.json`, Maven/Gradle multi-módulo, `.sln` con varios proyectos).
2. **Monorepo**: hay manifiestos en 3 o más subdirectorios de primer o segundo nivel.
3. **Servicio**: expone entradas de backend (rutas HTTP, servicios gRPC, consumidores o crons), sin contar las rutas de Next.js.
4. **Frontend**: usa React, Vue, Angular o Next.js y no expone entradas de backend.
5. **Librería**: tiene `.proto` y menos de 50 líneas de otro código (repo de contratos).
6. **Librería**: no tiene entradas ni descriptores de despliegue (Dockerfile, k8s, compose).
7. **Aplicación**: el resto (desplegable sin entradas detectadas).

El motivo de la clasificación se guarda junto al tipo (`reason`).

## Modelo de datos inferido (vista «Datos»)

Contrato JSON: `docs/DATA_MODEL_CONTRACT.md`. Todo es parseo estático del texto; cada tabla, columna, relación, consulta y punto sensible lleva evidencia `repo/ruta:línea`.

**Por repo** (`datamodel.Repo`):
- **DDL**: `CREATE TABLE` (tipos, `NOT NULL`, `PRIMARY KEY` en línea o de tabla, `UNIQUE`, `REFERENCES` en línea, `CONSTRAINT … FOREIGN KEY … REFERENCES`) y `ALTER TABLE … ADD [COLUMN]` / `ADD CONSTRAINT … FOREIGN KEY` / `ADD PRIMARY KEY`, en cualquier `.sql` (Flyway, goose, `schema.sql`…) y en strings de Go/Python/JS/Java/C# que contienen DDL. Los comentarios se ignoran.
- **ORMs**: JPA/Hibernate (`@Entity`, `@Table`, `@Column`, `@Id`, `@ManyToOne`/`@OneToOne` + `@JoinColumn`, `@ManyToMany` + `@JoinTable`; nombres por defecto en snake_case como Spring), EF Core (`DbSet<T>`, `[Table]`, `ToTable`, `[Key]`, `Id`/`<Tipo>Id`, navegaciones con `<Nav>Id` o `[ForeignKey]`, `HasOne…HasForeignKey`, `[Required]`, tipos `?`), GORM (tags `gorm`, `gorm.Model`, `TableName()`, plural snake_case, `<Campo>ID`/`foreignKey:`, `many2many:`), Prisma (`@id`, `@unique`, `@map`/`@@map`, `@relation(fields, references)`, `provider`), SQLAlchemy (`__tablename__`, `Column`/`mapped_column`, `ForeignKey`, `Table(...)` y `op.create_table` de Alembic), TypeORM (`@Entity`, columnas, `@ManyToOne`/`@OneToOne` + `@JoinColumn`) y Django (`models.Model`, `ForeignKey`/`OneToOneField`, `db_table`).
- **Consultas**: cada salida DB de `detect` (con `Tables`, `Access` y ahora `SQL`) es una consulta con operación, sabor (raw, jdbc, jpa, ef…), función y cita. Se omiten `connect`/`begin`/`commit` sin SQL (no son consultas).

**Workspace** (`datamodel.Build`): el id de tabla es `<tipo de base>:<nombre en minúsculas>`. El tipo sale de las aristas SQL de la topología, de las salidas DB, de la infraestructura declarada o de la configuración del ORM (`UseNpgsql`, `provider`, driver de GORM); si no se sabe, `db`. La misma tabla en varios repos se une: DDL primero (sus tipos ganan), luego ORMs. Lectores y escritores salen de las consultas. Una tabla vista solo en consultas tiene fuente `sql` y toma columnas de las listas de `INSERT INTO t (…)`.

**Relaciones y confianza**:
- `fk` · alta: FK explícita en DDL, Prisma o `ForeignKey` de SQLAlchemy.
- `orm` · alta: navegación ORM con columna explícita (`@JoinColumn(name)`, `<Nav>Id` existente, `foreignKey:`); · media: columna por convención (shadow property de EF, `<campo>_id` de JPA).
- `inferred` · baja: columna `<x>_id` sin FK y una tabla `x` o `xs` en la misma base con columna `id` (p. ej. `Payments.InvoiceId → invoices.id`, referencia lógica entre servicios).
- Cardinalidad: el lado de la columna FK es N:1 (1:1 si la columna es única o es `@OneToOne`).

**Puntos sensibles**: columnas por nombre (`pii-column` medio: email, teléfono, dirección, DNI/CUIT/SSN/tax_id, nacimiento, nombre y apellido, IP; financieros como `pii-column`, alto para tarjeta/CVV y medio para últimos 4 dígitos, IBAN/CBU o salario; secretos y credenciales: `plaintext-secret` alto si el nombre no indica hash o cifrado, `secret-column` medio si lo indica), `sql-concat` alto (SQL armado con `+`, f-string, `%`, `.format`, `fmt.Sprintf`, template literal o `$"…"` con valores no constantes, en la llamada o en la asignación de la variable; los placeholders `$1`, `?`, `:x`, `@p`, `{0}` están bien), `shared-write` medio (un punto por repo que escribe una tabla que otro repo también escribe), `unbounded-write` alto, `select-star` bajo y `no-pk` medio (tabla DDL sin PK). La API filtra todo a los repos que el usuario puede ver.

## Inspección de seguridad y calidad

Contrato JSON: `docs/INSPECTIONS_CONTRACT.md`. Cada repo se inspecciona por separado y los resultados se unen; el id de un hallazgo es `sec:<repo>:<regla>:<ruta>:<línea>` (o `qual:…`), estable mientras el commit no cambie. Se omiten tests, `SampleDirs` (testdata, examples, demo…), vendor y archivos generados.

**Cómo se analiza**: los comentarios se blanquean conservando offsets (las líneas son exactas), las llamadas se encuentran con expresiones regulares y sus argumentos se separan respetando paréntesis y strings. Un argumento es «constante» si es un literal sin interpolación, un número o una CONSTANTE. Los datos de la petición se siguen **dentro de una función**: lecturas como `r.URL.Query()`, `req.body`, `request.args`, `@RequestParam`/`@PathVariable`, `@Param`/`@Query` de Nest y los parámetros de los handlers de FastAPI/Flask y de las acciones de ASP.NET, más las variables asignadas a partir de ellas. No hay seguimiento entre funciones. La entrada pública que alcanza un hallazgo (`entry`) sale del handler o de quien lo llama por nombre (hasta 3 niveles).

**Seguridad** (categoría · reglas):
- `injection`: `sql-injection` (los `sql-concat` de «Datos»; confianza alta si un handler llega a la consulta), `command-injection` (`exec.Command("sh","-c",…)`, `Runtime.exec`/`ProcessBuilder`, `subprocess(shell=True)`, `os.system`, `child_process.exec`, `Process.Start`), `code-eval` (`eval`, `new Function`, `exec` de Python).
- `ssrf` (URL de un cliente HTTP armada con la petición; alto si el destino entero viene del usuario, medio si solo la ruta) y `path` · `path-traversal` (rutas de archivo desde la petición sin `Clean`/`basename`/control de prefijo en la función).
- `xss`, `secrets` (`hardcoded-secret` por forma de clave, `hardcoded-password` por nombre; se ignoran placeholders, `${…}`, nombres de variables de entorno y claves con `EXAMPLE`; los snippets salen con «redactado»), `crypto`, `transport` (`tls-verify-disabled`, `plaintext-transport`), `auth`, `config`, `exposure` y `deserialization`.

**Autenticación de cada entrada**: anotaciones del handler o su clase (`[Authorize]`, `@PreAuthorize`, `@UseGuards`, `login_required`…; `[AllowAnonymous]` la anula), `Depends(auth…)` en la firma, middleware en la línea de registro (`r.With(auth)`, `router.post('/x', requireAuth, h)`, `.RequireAuthorization()`), middleware global (`r.Use(Auth)` de un router, `app.use(passport…)`, `FallbackPolicy`, `anyRequest().authenticated()`, `APP_GUARD`). Las excepciones del middleware (`HasPrefix(r.URL.Path, "/auth/")`) y `permitAll` dejan la ruta sin autenticación. Un `Use` de chi/gin no cubre rutas de un `http.ServeMux`. El tipo (`jwt`, `api-key`, `oauth`, `session`) sale del texto de la señal o, si no dice nada, del repo. gRPC sin interceptores visibles queda «—» (desconocido). Las rutas de health, métricas, login y callbacks no se reportan.

**Calidad**: `error-handling`, `resource`, `concurrency`, `performance` (N+1 directo por salidas DB de `detect` dentro de bucles, o indirecto por llamadas a funciones que consultan la base; los bucles de consumo infinitos no cuentan), `bug`, `smell` y `maintainability` (`high-complexity` reusa el hallazgo `complexity` de Métricas, con la misma evidencia).

**Límites**: es análisis sintáctico; puede haber falsos positivos (por eso `confidence`) y falsos negativos (datos que pasan por otras funciones, frameworks no reconocidos, autenticación configurada fuera del código). No se reporta duplicación por bloque (codemetrics solo expone el porcentaje) ni `SELECT *` (vive en «Datos»).

**Arreglo con IA** (`POST /api/workspaces/:ws/findings/fix`): el prompt lleva el hallazgo (regla, descripción, ataque, CWE, arreglo genérico), ±40 líneas del archivo analizado con números y secretos redactados, y ±5 líneas de hasta 3 evidencias relacionadas; nunca el repo completo. Se pide JSON con esquema (agy, LM Studio o Anthropic en modo JSON). Las citas se validan contra el análisis; las líneas `-` del parche deben existir cerca de la evidencia, si no la sugerencia queda `verified: false` con una nota en `risks`. Se cachea en `ai_cache` por versión del analizador, id del hallazgo y commit. Sin proveedor devuelve 503.

## Modelo de seguridad

- **Nunca se ejecuta código del repo analizado.** No hay builds, scripts, instalación de dependencias ni tests. El análisis es solo lectura de texto.
- **Clonado** con `git clone --depth 500 --single-branch --no-tags --no-checkout --no-recurse-submodules --template=` y luego `git checkout`. Todo git corre por `internal/gitexec`:
  - `-c` que anulan cualquier config: `core.hooksPath=/dev/null`, `core.fsmonitor=false`, `core.symlinks=false`, filtros LFS vacíos, `protocol.allow=never` salvo https, `credential.helper=`, `diff.external=`, `log.showSignature=false`…;
  - entorno mínimo (no hereda `APP_SECRET_KEY`, `DATABASE_URL` ni `GIT_*`): `HOME` propio, `GIT_CONFIG_NOSYSTEM=1`, `GIT_CONFIG_GLOBAL=/dev/null`, `GIT_ALLOW_PROTOCOL=https`, `GIT_TERMINAL_PROMPT=0`, `GIT_LFS_SKIP_SMUDGE=1`;
  - solo `https://github.com/<owner>/<repo>(.git)`, después de `--`; la rama se valida;
  - antes del checkout se lista el árbol (`ls-tree -l`) y se rechaza si supera `ANALYSIS_MAX_CLONE_MB` o `ANALYSIS_MAX_FILES` (una zip bomb no llega a escribirse); un vigilante corta la descarga si `.git` crece de más;
  - timeout por repo (`ANALYSIS_REPO_TIMEOUT`) que mata el grupo de procesos de git, y límite de tamaño previo (`ANALYSIS_MAX_REPO_MB`);
  - tiempo máximo por workspace de las dos etapas que crecen con la cantidad de repos: lectura de la API de GitHub (`ANALYSIS_GITHUB_TIME`, 6 min) y `git blame` (`ANALYSIS_PEOPLE_TIME`, 8 min); al agotarse, el análisis queda parcial y lo dice
  - TypeScript/JavaScript con el compilador (`tools/tsindex`, opcional: requiere Node): a qué declaración va cada llamada; solo lee el repo, no abre `node_modules` ni sigue enlaces, y desde Node 24 corre sin permiso de escritura, de procesos ni de lectura fuera del repo. Sin él, las llamadas se siguen por nombres y el análisis lo avisa
  - feed privado de NuGet (`NUGET_PRIVATE_FEED`, opcional): los paquetes cuyo id empieza por `NUGET_PRIVATE_PREFIXES` se piden solo a ese feed y nunca a nuget.org; las credenciales (`NUGET_PRIVATE_USER`/`NUGET_PRIVATE_TOKEN`) van solo a su host, por https, y no se registran. Es una configuración de toda la instalación, no por workspace
  - un directorio 0700 por job bajo `$ANALYSIS_TMP_DIR/repoatlas-jobs`, que se borra al terminar (también con pánico); al arrancar, el worker y la API en modo inline borran los que quedaron de un proceso caído.
- **Lectura del checkout** (`inventory`): solo archivos regulares (ni symlinks, ni FIFOs, ni dispositivos), por `os.Root`, hasta 512 KB, sin NUL; UTF-8 inválido se reemplaza; nombres no UTF-8 o con caracteres de control, más de 48 niveles o más de 100 000 archivos se omiten; los minificados, con líneas de más de 16 KB o anidados más de 512 niveles se cuentan pero no se parsean. Cada archivo tiene 5 s de parseo y el repo un presupuesto total; lo omitido marca la etapa como «parcial», no falla el análisis.
- **Token de GitHub**:
  - se guarda cifrado con AES-256-GCM (formato `ra2:`, clave derivada de `APP_SECRET_KEY` con HKDF-SHA256, nonce aleatorio, AAD atada al `github_id` del dueño); `api rotate-key` lo re-cifra tras cambiar la clave (`APP_SECRET_KEY_PREVIOUS` abre los anteriores);
  - lo descifra el worker (clonar, métricas, Personas) y la API solo para sincronizar la lista de repos; nunca va en los argumentos de un job de river;
  - viaja a git por variables `GIT_CONFIG_*` (cabecera `Authorization`), nunca en la URL, en argumentos ni en `.git/config`;
  - se redacta de cualquier error (`analyses.error`, etapas, `river_job.errors`) y el logger (`redact.NewTextLogger`) oculta tokens, cookies y valores con forma de secreto.
- **Secretos de los repos analizados** (`internal/redact`, un único helper): se enmascaran en todo prompt a la IA (el proveedor activo siempre va envuelto), en `ai_cache`, en las vistas JSON y exportaciones, en el informe y en los logs. `GET /api/files` los enmascara por defecto (`?reveal=1` los muestra). `agy` corre sin las variables secretas de la API.
- **Visibilidad**: todas las vistas de un workspace leen por `Server.visibleResult`, que quita los repos que el usuario ya no ve (revocados en GitHub) y recalcula las vistas que cruzan repos.
- **Sesión**:
  - cookie `ra_session` HttpOnly, SameSite=Lax y Secure cuando `WEB_URL` o `API_URL` son https; id de 32 bytes aleatorios; en la base se guarda su SHA-256; vence a los 30 días;
  - cada login rota la sesión (borra la anterior) y el logout la borra en el servidor;
  - el enlace de `repoatlas login` (`/api/auth/ticket`) es de un solo uso, vence a los 15 minutos y se canjea por una sesión nueva;
  - el login de desarrollo (`POST /api/auth/dev`, con `GITHUB_TOKEN` o el usuario demo) exige `DEV_LOGIN`, activo por defecto solo con `APP_ENV=development`; la imagen Docker usa `APP_ENV=production`;
  - fuera de desarrollo `APP_SECRET_KEY` es obligatoria (≥ 32 caracteres, distinta de los valores de ejemplo) y el arranque falla si no;
  - los usuarios de GitHub se identifican por `github_id`, no por login;
  - las peticiones mutantes exigen la cabecera `X-Requested-With: repoatlas` (CSRF); no hay CORS (la web y la API comparten origen a través del proxy);
  - OAuth: `state` de 32 bytes en cookie, de un solo uso; `next` solo acepta rutas internas;
  - workspaces: solo el dueño (o todos, si es el de demo); cualquier otro slug responde 404 igual que uno inexistente; los repos se resuelven por id o nombre solo entre los visibles para el usuario; `GET /api/files` lee solo de `repo_files`;
  - cabeceras: CSP `default-src 'none'; frame-ancestors 'none'`, `nosniff`, `X-Frame-Options: DENY`, `Referrer-Policy: no-referrer`, `Cache-Control: no-store`; los errores internos se registran y responden «error interno»;
  - límites: cuerpo 1 MiB, pregunta del agente 4000 caracteres, 50 repos por análisis, 5000 líneas por archivo, 2 streams del agente por usuario y límites de frecuencia por usuario en análisis, IA, sincronización y login (ver `docs/HARDENING.md`, sesión 1).
- **IA**:
  - nunca recibe repos completos, solo resúmenes del grafo y fragmentos pedidos con tools (`read_file` máx. 200 líneas);
  - `git_history` no expone emails;
  - el proceso agy se ejecuta en un directorio vacío con `--sandbox`, todas sus tools denegadas (`--settings` con `permissions.deny`), entorno mínimo, grupo de procesos que se mata al vencer el tiempo, salida ≤ 8 MiB y como máximo 2 a la vez; el puente (`api ai-bridge`) rechaza navegadores (`Origin`, `Host` ajeno, cuerpo que no sea JSON) y acepta `AGY_BRIDGE_TOKEN`;
  - todo contenido del repo va delimitado y marcado como dato no confiable (sobre `<<<DATOS … <<<FIN_DATOS>>>` para resultados de tools, bloques de código cuyo cerco no se puede cerrar desde adentro, política en todo system prompt); presupuestos por pregunta (4 tools por turno, 16 por pregunta, 80 KB de resultados, historial de 12 turnos y 24 KB) y 300 KB por prompt de una sola vez;
  - «verificado» es una sola regla: al menos una cita a archivo válida y ninguna inválida (agente, FAQ de la teoría, arreglo).

## Datos

- `repo_results(repo_id, commit_sha)` guarda el `RepoResult` completo. Un repo sin cambios no se reanaliza.
- `workspace_results` guarda el `WorkspaceData`: topología, flujos, casos de uso, teoría, salud, modelo de datos (`data_model`), inspecciones (`security`, `quality`) y datos crudos de entrega. Los resultados anteriores sin modelo de datos o sin inspecciones devuelven listas vacías (y puntaje `null`). Las vistas leen siempre el último resultado completo, así que un reanálisis en curso no rompe lo visible.
- `repo_files` guarda los archivos analizados (para el visor de citas y `read_file`).
- `ai_cache` cachea respuestas por hash de la versión del analizador, la versión de los prompts (`ai.PromptVersion`), la pregunta normalizada, el contexto, los SHAs de los repos visibles y la lista de repos visibles; el arreglo con IA suma el repo@sha de cada repo cuya evidencia relacionada entró al prompt.

## Agente

Bucle de hasta 8 pasos. Las tools son de solo lectura:
- `query_graph`, `find_symbol`, `get_references`, `read_file`;
- `git_history`, `get_metrics`, `get_flow`, `get_state_machine`, `get_monorepo`, `get_data_model`;
- `get_security_findings` y `get_quality_findings` (filtros `repo`, `severity`, `category`; cada línea con su cita);
- `who_knows` (archivo, área, endpoint, función o tabla): quién conoce esa parte, dueños declarados y quién trajo la línea que la declara, como «a quién preguntar»;
- `highlight_nodes`, que colorea los nodos en el mapa (también tablas del modelo de datos por id, p. ej. `postgres:invoices`).

Eventos SSE: `status`, `step`, `highlight`, `delta`, `done` y `error`. Las citas se validan contra el análisis y la respuesta queda `verified` o «no verificado». `make eval-ai` corre 19 preguntas sobre el demo. Para aprobar una pregunta deben cumplirse 2 de 3 criterios: cita un archivo esperado, menciona términos esperados y está verificada.
