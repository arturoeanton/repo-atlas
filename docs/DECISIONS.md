# Decisiones

Decisiones tomadas durante la implementación del MVP cuando el spec era ambiguo o había que elegir. Cada una indica su impacto.

## Servidor HTTP: Fiber v3 en lugar de chi

El spec fija `chi` sobre `net/http`. El usuario propuso usar **Fiber v3** (`github.com/gofiber/fiber/v3` v3.8.0) antes de que existiera código del servidor, así que la API usa Fiber. Consecuencias:
- SSE del agente con `c.SendStreamWriter` (escritura con flush por evento).
- Tests de la API con `app.Test(httptest.NewRequest(...))`.
- Fiber corre sobre fasthttp: los handlers no deben retener `fiber.Ctx` ni sus strings fuera del handler (se copian cuando hace falta).

## Proveedores de IA: agy → LM Studio → Anthropic

Instrucción del usuario: la IA del MVP es **agy** (Antigravity CLI, suscripción de Google Gemini) primero, **LM Studio** segundo y **Anthropic** como tercera opción.
- `AI_PROVIDER=auto` elige el primero que responde a un chequeo barato. El estado se cachea: 5 min si hay proveedor y 30 s si no. Un chequeo exitoso de agy se recuerda 10 min, porque `agy models` tarda unos 3 s.
- **agy** se ejecuta como `agy -p … --output-format json --sandbox --disable-slash-commands --effort low` en un directorio temporal vacío, sin acceso al repo. No tiene tool-calling nativo por CLI, así que el agente usa un **protocolo JSON** (`{"action":"tool"|"answer"}`) validado en Go. `AGY_EFFORT=low` evita respuestas de más de un minuto.
- **docker**: agy está autenticado en el host y no dentro del contenedor. `make ai-bridge` levanta un puente HTTP en `127.0.0.1:8765` y los contenedores lo usan vía `AGY_BRIDGE_URL=http://host.docker.internal:8765`. El puente solo ejecuta `agy` con el prompt recibido, nunca comandos arbitrarios.
- **LM Studio** usa la API compatible con OpenAI y tools nativas. Si el modelo no soporta tools, recurre al mismo protocolo JSON. Por defecto toma el primer modelo cargado (`/api/v0/models`). Los bloques `<think>` se eliminan.
- **Anthropic** usa el SDK oficial con tools nativas. Modelo por defecto `claude-sonnet-5-5`.
- Sin proveedor, el resto de la app funciona igual. La teoría usa la frase de reglas y el troubleshooting usa hipótesis de reglas.

## Citas y verificación

Las respuestas citan `[repo/ruta:línea]` o `[node:repo:x]`. Una cita solo cuenta si el archivo y la línea existen en el análisis guardado, o si el nodo existe. Una respuesta sin citas válidas se marca **«no verificado»**. Es un control mecánico: confirma que la cita existe, no que el razonamiento sea correcto.

## Contratos .proto con parser propio

tree-sitter no trae gramática de protobuf en los bindings usados, así que `internal/analysis/symbols/proto.go` es un parser ligero de `package`, `service`/`rpc`, `message` y campos con número. Alcanza para el contrato entre repos (qué servicio expone qué RPC y quién lo importa). No resuelve `oneof` anidados complejos ni opciones personalizadas.

## SCIP desactivado

`ANALYSIS_ENABLE_BUILD_INDEXERS=false` por defecto, y en el MVP no hay indexadores SCIP integrados. Ejecutarlos implica compilar el repo analizado, y eso choca con la regla «nunca ejecutar código del repo». La resolución de llamadas y referencias es sintáctica (tree-sitter más heurísticas de nombres) y cada arista lleva su `confidence`.

## Salud del código (0–100)

Se parte de 100 y se resta:
- complejidad media > 8: −15 (> 6: −8);
- duplicación > 10 %: −12 (> 5 %: −6);
- bus factor 1 con ≥ 20 commits: −8;
- cada hallazgo alto: −8, medio: −4, bajo: −1; pero cada regla resta como mucho 3 veces la penalidad de su peor hallazgo (25 llamadas sin timeout son un problema, no 25), y los hallazgos bajos juntos restan como mucho 10. Es el mismo criterio que el puntaje de Seguridad y Calidad.

Umbrales en rojo en la tabla de métricas: complejidad > 8, duplicación > 8 %, cobertura < 60 %, bus factor ≤ 1. Es una fórmula simple y explicable, no un estándar de la industria. `why` lista cada penalización aplicada.

## Datos que no se inventan

- **Cobertura**: informe cargado por el dueño del workspace, artefacto de Actions o informe dentro del repo, en ese orden (lcov, Cobertura, JaCoCo, perfil de Go, Istanbul, JSON). Si no hay ninguno, «—» con el motivo. Cada cifra dice de dónde sale.
- **Dependencias desactualizadas**: consultar registros (npm, Maven, NuGet, PyPI, Go proxy) sale del alcance del MVP, así que se muestra «—».
- **DORA**: hacen falta ≥ 3 muestras en el período. Si no hay, la tarjeta dice «sin datos suficientes» y explica el motivo. Fuentes en orden: Deployments, Releases, workflow runs que coincidan con `METRICS_DEPLOY_WORKFLOW_REGEX`. Los incidentes son issues con la etiqueta `METRICS_INCIDENT_LABEL`.
- **Hotspots, churn y bus factor**: requieren historial git. Los repos de `testdata` no son repos git propios: el demo se analiza sobre un historial sintético (ver «Personas»). Un repo local sin `.git` muestra «—» y su `commit_sha` es `content-<hash>` del contenido.

## Workspaces

- Seleccionar solo repos de demo usa el workspace `acme`.
- En otros casos el slug es el owner común de los repos seleccionados o, si son de varios owners, el login del usuario.
- Reanalizar conserva el resultado anterior visible hasta que termina el nuevo.

## Análisis inline o con worker

`docker compose` usa el worker de river (cola en Postgres). `make dev` usa `ANALYSIS_INLINE=true`, que ejecuta el análisis en una goroutine de la API, para no tener que levantar dos procesos. El código del análisis es el mismo en ambos casos.

## Exportación PNG en el cliente

El servidor genera SVG y Mermaid. El PNG se rasteriza en el navegador desde el SVG, para no meter Chrome ni librerías nativas en la imagen del API.

## Teoría del sistema

- La parte determinista (archivos clave, ruta de lectura, decisiones, conceptos, dueños) siempre está disponible.
- La parte IA (frase, FAQ, nombres de flujos y casos de uso) se genera al terminar un análisis si hay proveedor, o bajo demanda con «Generar con IA». Se cachea por los SHAs de los repos, sin depender del usuario.
- Todas las referencias de la IA se validan contra el análisis. Las que no existen se descartan.

## Agente en la vista Teoría

La vista Teoría no tiene panel lateral (el mock no lo muestra). La caja «Pregúntale al código» abre Topología con la pregunta precargada en `?ask=`.

## Monorepos: detección de workspaces

- Todo es parseo estático en Go: nunca se ejecuta mvn, gradle, npm, dotnet ni go del repo analizado.
- Globs de workspaces JS (pnpm-workspace.yaml, `workspaces` de package.json como array u objeto `{packages}`, lerna.json): un directorio es miembro si coincide con algún include y con ningún `!exclude`. `**` vale cero o más segmentos en cualquier posición.
- Maven: pom.xml se lee con `encoding/xml` y solo hijos directos, así el `artifactId` del `<parent>` y los de `<dependencyManagement>`/plugins no se confunden con el módulo o sus dependencias. Los `<modules>` (y los de perfiles) se recorren recursivamente; los agregadores `packaging=pom` no son paquetes.
- .sln: las rutas de proyectos se unen al directorio de la solución y se normalizan las barras invertidas. Se soporta `.slnx` (XML). Las aristas declaradas de .NET salen de `<ProjectReference>` resuelto por ruta, no por nombre.
- go.work: se parsean `use` en forma simple y de bloque, se ignoran `go`/`toolchain`, y `replace X => ./dir` (en go.work o go.mod) hace que el módulo X sea alias del paquete de ese directorio.
- Gradle: `include` de settings.gradle(.kts) (`:a:b` → `a/b`, con `projectDir` si se reasigna) y `project(":x")`/`projects.x` de cada build.gradle como dependencias declaradas. Nx: `project.json` (projectType, implicitDependencies, sourceRoot).
- Java/Kotlin y C#: los imports son paquetes/namespaces, no artefactos. La arista importada se infiere con un índice de los `package`/`namespace` declarados en las fuentes de cada módulo (para C# además RootNamespace/AssemblyName/nombre del proyecto como prefijo de respaldo). Un import de un paquete que declara el propio módulo es local.
- JS/TS: la entrada pública de un paquete sale de `exports` → `module` → `main` → `types`, mapeando `dist/`/`lib/`/`build/` a `src/` cuando el archivo compilado no existe. Si hay `exports`, un subpath no exportado es violación de frontera; si no hay, se mantiene la heurística `src/`, `lib/`, `internal`. Los alias de `compilerOptions.paths` (siguiendo `extends`) y los imports relativos se resuelven a archivo; un import relativo que cruza a otro paquete es violación. `@/`, `~/` y `#` sin alias declarado se consideran locales.
- `Package.kind` (opcional): `app`, `library` o `test` (csproj Web/Worker u OutputType Exe, package.json con next/start/bin o Vite sin entrada de librería, Go con `package main`, Maven war o plugin de Spring Boot, Gradle `application`/Spring Boot, Nx projectType). Las capas no cambian; solo se usa para no marcar apps ni tests como huérfanos.
- Algunos manifiestos (`.slnx`, `project.json`, `tsconfig*.json`) no están en las fuentes del inventario: la etapa los lee del checkout (`Input.Dir`), solo archivos regulares dentro del repo.

## Detección: prefijos, SQL y protocolos

- Los hechos de cada llamada guardan `pos` (byte de inicio + 1), `scope` (la llamada que recibe como argumento el closure que la contiene) y `assign` (la variable a la que se asigna su resultado); los imports guardan los nombres que ligan. Con eso la composición de prefijos se hace sin ejecutar nada: grupos (`api := r.Group("/v1")`, `app.MapGroup`, encadenados `app.MapGroup("/a").MapGet`), closures de chi `r.Route`, montajes (`r.Mount`, `app.use('/p', router)`, `include_router(prefix=)`, `register_blueprint(url_prefix=)`) resolviendo el destino a variable local, módulo `require`/`import` relativo, módulo Python o función del repo, y `routes.Register(api)` cuando se pasa un grupo con prefijo. Todo se une con `joinPrefix`, que normaliza barras.
- Flask: `register_blueprint(url_prefix=)` reemplaza el `url_prefix` del Blueprint (como en Flask); FastAPI suma el prefijo de `include_router` al del `APIRouter`. Nest: `setGlobalPrefix` solo aplica a los controladores bajo el directorio de la app que lo llama (monorepos con varias apps); `@Controller({ path })` también se lee.
- Tablas SQL: se leen de los literales pasados a la llamada (constantes resueltas incluidas) o, si están envueltos (`text("…")`) o recortados, de los literales escritos entre los paréntesis de la llamada en el fuente. Solo cuenta como SQL un texto que empieza por una sentencia; `UPDATE` exige `SET` y las lecturas (`FROM`/`JOIN`) exigen `SELECT`; los nombres de CTE no son tablas. Sin SQL se usan convenciones de ORM: Prisma `prisma.x.op`, GORM `.Table("x")`, EF `DbSet<T> Prop` (con `[Table]` si existe), Spring Data (tipo del campo → `extends JpaRepository<Entidad,…>` → `@Table(name)`). `Outbound.Access` (read|write) tiene prioridad sobre el nombre del método en la regla de doble escritura.
- En el grafo, la arista SQL lista «lee/escribe tabla» en `routes` y nombra hasta tres tablas en la etiqueta; el paso del flujo muestra `SQL · método · tablas`.
- Mensajería con compuerta de imports: send/publish/subscribe genéricos solo cuentan si el archivo importa un cliente de broker (imports + `require('x')`), y el broker sale de esos imports (antes todo era Kafka). Nuevos: RabbitMQ amqplib (`sendToQueue`, `publish` con exchange vacío → routing key) y amqp091 (`Publish[WithContext]`, `Consume`), NATS (`Publish`, `PublishAsync`, `Subscribe`, `QueueSubscribe`), Redis (`publish`/`subscribe`, `XADD`/`XReadGroup`), MassTransit (`Publish<T>`/`Publish(new T)` e `IConsumer<T>`; el tópico es el tipo del mensaje y el transporte sale de las dependencias, RabbitMQ por defecto), Celery (`@shared_task`/`@app.task` como consumidor; `.delay`/`.apply_async` solo sobre tareas conocidas y `send_task`) y BullMQ (`new Worker('q')`, `queue.add` sobre un `new Queue('q')`). `send_message`/`SendMessageAsync` exigen import de SQS/boto3 o Service Bus.
- El orden de la regla de doble escritura en findings ahora es determinista (antes dependía del orden de un map y el golden fallaba de forma intermitente).

## Lecciones del primer repo real (go-r2-ide)

Analizar un repo real y políglota (Go + React + demos en Python, .NET y TS) destapó tres errores que el demo sintético no mostraba:
- **«Frontend» se decidía por repo.** Bastaba un React en cualquier carpeta para descartar todas las rutas de router, incluidas las de Go/Fiber. Ahora se decide por archivo: solo se ignora el JS/TS de navegador, el que no importa ni hace `require` de express/fastify/koa/hono/@nestjs.
- **Un router llamado `api` se confundía con un cliente HTTP.** `api.Get("/x", s.handler)` es una ruta si el último argumento es una función del repo o un closure `func` de Go.
- **Código de ejemplo como producto.** Los directorios `testdata`, `fixtures`, `examples`, `samples` y `demo(s)` no se analizan, y las rutas o llamadas registradas en archivos de test tampoco.
- **Ruido de complejidad.** Se reportan solo las 10 funciones más complejas por repo (≥ 15). Con cientos de hallazgos «bajo» la salud caía a 0 y tapaba los hallazgos importantes.

## Modelo de datos inferido

- **Sin conexión a la base.** El modelo sale solo del código: DDL en `.sql` y en strings, y mapeos ORM. No se leen esquemas reales ni se ejecutan migraciones. Por eso una tabla puede tener columnas incompletas (solo las que el código declara).
- **Parseo de texto, no tree-sitter**, para DDL, Prisma, tags de GORM y cuerpos de clases ORM: los hechos de tree-sitter no traen campos ni sus anotaciones. Los comentarios se blanquean antes conservando offsets, así las líneas de la evidencia son exactas.
- **Reutiliza `detect`**: las tablas de cada consulta y su acceso salen de las salidas DB que ya resuelve `detect` (literales, constantes, Spring Data → entidad → `@Table`, `DbSet`, Prisma). `detect` ahora guarda el texto SQL en `Outbound.SQL` y exporta `CallText`; del literal pasado a la llamada solo se toma el primer argumento (antes se mezclaban las claves del diccionario de parámetros).
- **Una tabla por `<tipo de base>:<nombre>`.** Dos servicios con bases distintas del mismo motor comparten id si la tabla se llama igual. Es lo que muestra el contrato; distinguir instancias exigiría resolver cadenas de conexión con certeza.
- **No se inventan relaciones.** Una navegación ORM hacia una clase que no es entidad mapeada no crea FK. Las inferidas por nombre (`x_id` → `x`/`xs` con `id`) se marcan `inferred` con confianza baja y se dibujan punteadas.
- **Sensibles por nombre de columna.** Es una heurística: `password` se marca en texto plano y `password_hash` no. Los datos de tarjeta usan la regla `pii-column` con `sensitive: financial`, para no agregar reglas fuera del contrato. Las columnas FK no se marcan (son referencias, no el dato).
- **`sql-concat`** mira la llamada y, si el SQL es una variable, sus asignaciones en las 40 líneas anteriores. Concatenar solo constantes conocidas no cuenta.
- **No son consultas**: `connect`, `begin`, `commit` y `rollback` sin SQL. `SaveChanges` de EF sí, aunque no se sepa la tabla.
- **Demo**: `invoices-core` tiene una migración Flyway coherente con la entidad `Invoice`; `billing-service` guarda los últimos 4 dígitos de la tarjeta y el email del pagador, y marca facturas como pagadas con SQL directo (escritura compartida de `invoices`); `ml-scoring` tiene una consulta armada con f-string.

## Modelo de datos en repos reales

- **El motor se decide por archivo.** Primero por el driver que importa el archivo (`modernc.org/sqlite`, `go-sql-driver/mysql`, `pgx`, `Npgsql`…), después por el directorio si hay un único driver y, al final, por el repo. Un repo puede tener su propio SQLite y además consultar MySQL o Postgres (caso real: un IDE con inspector de bases).
- **Los catálogos del motor no son tablas del modelo.** No se cuentan `information_schema.*`, `pg_*`, `sqlite_master`/`sqlite_schema`, `sys.*`, `mysql.*` ni `performance_schema.*`.
- **`UPDATE`/`DELETE` sin `WHERE` dentro de una transacción (`tx.Exec…`) baja a «medio».** Suele ser intencional, por ejemplo para limpiar un flag antes de marcar uno, pero conviene confirmarlo.


## Modelo de datos: más fuentes, NoSQL y compleción por IA

- **El snapshot de EF gana.** `*ModelSnapshot.cs` (o, si no hay, el `*.Designer.cs` más nuevo) describe la base real con nombres en strings: tablas, columnas (`HasColumnName`, `HasColumnType`), PK, índices únicos y FK (`HasOne(…).HasForeignKey(…)`, `fk`/alta). Sus entidades se registran antes que las clases con `DbSet`, que solo completan las que falten.
- **XML con parser real.** Hibernate `*.hbm.xml` (fuente `jpa`) y changelogs de Liquibase XML/YAML (fuente `ddl`) se leen con `encoding/xml` y `yaml.v3`, que dan las líneas. El inventario guarda esos XML como fuentes.
- **NoSQL como entidades del ER.** Colecciones (MongoDB, Couchbase), buckets/keyspaces, tablas de DynamoDB e índices de Elasticsearch son tablas con `kind`; sus nombres salen de literales o constantes. Un bucket elegido en tiempo de ejecución se llama `{bucket}`: se muestra que existe sin inventar su nombre. Las claves de Redis no son cajas del ER sino patrones (`session:*`) en una lista aparte, con estructura y TTL.
- **Cobertura antes que IA.** Cada análisis cuenta los archivos con señales de definición de datos (ORM, `CREATE TABLE`, esquemas) y cuáles produjeron tablas. Si quedan huecos o tablas solo vistas en consultas, `needs_ai`. Las señales «de registro» (`DbSet<>`, `AutoMigrate`) no son hueco si el repo ya tiene tablas ORM.
- **La IA completa, no reemplaza.** Recibe solo los archivos sin cubrir (≤ 12, ≤ 2000 líneas) y cada ítem se verifica contra el código guardado (línea ± 3 debe nombrarlo); lo que no se verifica se descarta y se cuenta. El porcentaje es ítems IA / ítems (tablas + columnas + relaciones) del modelo visible.
## Modelo de datos: corpus de exactitud (sesión 6)

- **Corpus escrito a mano.** 12 repos chicos al estilo de proyectos públicos con su modelo esperado escrito leyendo el código; `TestCorpusAccuracy` exige P/R ≥ 0,95 por repo. Detalle y métricas en `docs/HARDENING.md`.
- **Las migraciones terminan en su último estado.** `DROP`/`RENAME` se aplican en orden; las secciones y archivos de rollback (`-- +goose Down`, `*.down.sql`, `U<n>__`) no son esquema.
- **Herencia y embebidos como los crea el ORM**: JPA según `@Inheritance` (SINGLE_TABLE por defecto), Django con bases abstractas y multi-tabla, EF `OwnsOne` como `<Nav>_<Prop>`.
- **PII: el metadato no es el dato.** `email_template`, `phone_verified`, `address_city` no se marcan; `name` solo tampoco (puede ser un producto), `full_name` sí. `password_hash` es `secret-column` (medio), nunca texto plano.
- **La IA solo puede citar lo que vio**, como identificador fuera de comentarios, y nunca una línea que le habla al modelo.

## Seguridad y calidad: inspección estática

- **Solo lectura de texto.** Las reglas leen el código con comentarios blanqueados, los hechos de tree-sitter y lo que ya resolvió `detect`. No se ejecuta nada del repo: ni linters, ni SAST externos, ni tests.
- **Reusar antes que duplicar.** `sql-injection` son los `sql-concat` del modelo de datos (mismo detector, misma evidencia); `high-complexity` es el hallazgo `complexity` de Métricas; `SELECT *` se queda solo en «Datos»; las salidas DB de `detect` alimentan N+1.
- **Confianza explícita.** Alta cuando el patrón es inequívoco (`InsecureSkipVerify: true`, `pickle.loads`), media para la mayoría y baja cuando la regla adivina (SSRF solo en la ruta, goroutines sin señal de fin, N+1 indirecto). El seguimiento de datos de la petición es intra-función; la entrada que alcanza un hallazgo se busca por nombre de función hasta 3 niveles.
- **Puntaje 0–100** (por vista, sobre los repos visibles): se parte de 100 y se resta 8 por hallazgo alto, 4 por medio y 1 por bajo (la mitad con confianza baja). Cada regla resta como máximo 3 veces la penalización de su peor hallazgo (25 copias del mismo patrón son un problema, no 25) y la suma de los bajos tiene un tope de −20. Sin código analizable el puntaje es `null` (sesión 7).
- **Autenticación por router** (sesión 7): la auth de una ruta se resuelve por el router donde se registra (grupos, closures de chi, funciones de montaje), no por cualquier `Use` del repo; lo declarado público a propósito (`permitAll`, prefijos exentos) queda en la superficie de ataque pero no es hallazgo; la auth que no se puede determinar se llama «sin determinar».
- **Alcance sube la severidad** (sesión 7): un hallazgo medio de inyección/SSRF/rutas/XSS/deserialización alcanzable desde una ruta sin autenticación pasa a alto.
- **Topes**: como mucho 25 hallazgos por regla y repo (los peores primero) y 20 TODO/FIXME por repo.
- **Qué se excluye**: tests, `SampleDirs`, vendor, código generado (`Code generated … DO NOT EDIT`, `@generated`, `.pb.`, `_pb2.py`, `.g.cs`), prints en CLIs (`cmd/`, `scripts/`, `package main`, argparse/cobra), rutas de health/métricas/login/callback en la regla de autenticación y bucles de consumo infinitos en N+1.
- **Secretos**: nunca se devuelve el valor. La superficie de ataque solo dice dónde y qué tipo; los snippets de cualquier hallazgo (y el contexto enviado a la IA) pasan por un redactor. Las claves que contienen `EXAMPLE` (como la de la documentación de AWS, `AKIAIOSFODNN7EXAMPLE`) son placeholders; por eso la clave falsa del demo (`billing-service/appsettings.json`) no la lleva, aunque es inventada.
- **El arreglo de IA nunca se aplica.** Es una sugerencia que el usuario copia; RepoAtlas no escribe en los repos. Si las líneas que el parche quita no existen cerca de la evidencia, la sugerencia queda «no verificada».
- **Go 1.22 `HandleFunc("POST /x", h)`**: `detect` ahora reconoce el método en el patrón de `net/http` (lo necesitaba la ruta de administración del demo).
- **Demo**: `api-gateway` tiene `POST /admin/reindex` en un `ServeMux` interno sin `middleware.Auth` (además arma la URL con la query y no cierra la respuesta); `ml-scoring` agrega `POST /models/reload`, que abre una ruta del usuario y la lee con `yaml.load`, y un `except: pass`; `billing-service` acepta cualquier certificado del banco sandbox, usa MD5 para la huella de tarjeta y tiene una clave AWS falsa en `appsettings.json`; `web-portal` pinta notas con `dangerouslySetInnerHTML`.

## Seguridad de la API (sesión de endurecimiento 1)

- **Scopes de OAuth**: se piden `repo` y `read:org`. GitHub no tiene un scope de solo lectura para repos privados: `repo` es el mínimo que permite clonarlos. Quien solo analice repos públicos puede entrar con un token *fine-grained* de solo lectura (`Contents: read`, `Metadata: read`, `Pull requests: read`, `Actions: read`) por `POST /api/auth/token`. RepoAtlas nunca escribe en GitHub.
- **Límites de frecuencia en memoria**: un token bucket por usuario y por proceso de la API (por IP antes del login). No se comparte entre réplicas; con más de una réplica hay que poner el límite en el proxy. La IP es la del socket (no se confía en `X-Forwarded-For`), así que detrás del proxy de Vite el límite de login es global.
- **El usuario demo** no tiene identidad de GitHub. Una cuenta de GitHub llamada `demo` no lo hereda: la fila existente se renombra (`demo~<id>`) antes de crear la nueva.

## Secretos (sesión de endurecimiento 2)

- **Visor de archivos: enmascarado por defecto.** El archivo es del propio repo del usuario, así que verlo no es una fuga; pero las citas se abren en demos y con la pantalla compartida. `GET /api/files` devuelve los valores con forma de secreto como «redactado» y cuántas líneas ocultó (`masked`); `?reveal=1` (botón «Mostrar») devuelve el archivo tal cual. La redacción se hace sobre el archivo entero, así que el cuerpo de una clave privada queda oculto aunque el rango empiece en el medio.
- **Un solo helper de redacción** (`internal/redact`) para prompts, `ai_cache`, vistas, informe y logs; las formas son las mismas que reporta la inspección de seguridad.
- **Redacción en la frontera del proveedor de IA** y no en cada prompt: `Selector.Get` envuelve al proveedor, así que un prompt nuevo queda cubierto sin acordarse.
- **AAD con `github_id`**: es inmutable y se conoce antes de crear la fila del usuario; con el id interno habría que cifrar después del upsert.
- **Vistas tras una revocación: se recalculan**, no se filtran nodo por nodo: un flujo, un archivo clave o una arista que dependen de un repo oculto no tienen un filtro obvio, y recalcular da lo mismo que un análisis de solo los repos visibles.

## Nombre del workspace al analizar

- **Un solo repo** genera su propio workspace: slug `owner-repo` y nombre visible `owner/repo`. Antes el slug era el dueño (`arturoeanton`), así que «Analizar» abría el workspace del dueño y mostraba el primer repo.
- **Varios repos del mismo dueño** van al workspace `owner`. Si los dueños son distintos, al workspace con el login del usuario. La selección define el workspace: reanalizar con otra selección reemplaza los repos que tenía.
- **El listado de repos** enlaza al workspace de un solo repo cuando existe.
- **`UpsertWorkspace`** ya no renombra un workspace de otro usuario cuando el slug coincide. Antes el `ON CONFLICT` actualizaba el nombre sin importar el dueño.

## Informe exportable (PDF y Markdown)

- **Un modelo, dos renderizadores.** `internal/report` arma el informe (secciones de bloques: tablas, estadísticas, diagramas, gráficos, hallazgos) desde el análisis guardado, ya filtrado por los repos visibles del usuario. `Markdown` lo escribe en GFM con Mermaid; `HTML` lo escribe como una página A4 autocontenida. El PDF es ese mismo HTML impreso por Chrome: no hay una tercera maqueta que mantener.
- **Reutiliza los exportadores.** Topología, secuencias, estados y ER salen de `SVG`/`Mermaid` de `internal/api/export*.go` (inyectados con la interfaz `report.Diagrammer`, sin ciclo de paquetes). Los gráficos (severidad, lenguajes por repo, entradas por repo, hotspots) son SVG deterministas propios, sin JS, con los tokens de la app.
- **Nada se inventa.** Sección sin datos: una línea «sin datos suficientes». Valor faltante: «—». Resultados guardados antes de Seguridad/Calidad dicen que hay que reanalizar. El modelo de datos incluye la completitud por IA si está en caché, marcada «IA» por tabla, columna y relación.
- **Secretos.** Los hallazgos de la categoría `secrets` nunca llevan código; el resto de los snippets vuelve a pasar por `inspect.RedactText`. El texto SQL de las consultas no entra en el informe (puede contener literales). La superficie de ataque solo da tipo y ubicación.
- **Tamaño.** Detalle completo para el flujo crítico y los 15 más amplios, hasta 120 hallazgos alto/medio con ficha y el resto en tabla, 400 entradas por repo, 60 tablas (ER hasta 40). Cada recorte dice cuántos elementos quedaron fuera; la vista web muestra todo.
- **PDF con chromedp, sin red.** Chrome arranca con `--headless=new`, `--disable-gpu`, `--host-resolver-rules="MAP * ~NOTFOUND"` y `--no-proxy-server`; el HTML se inyecta en `about:blank` con `Page.setDocumentContent` (nunca se carga una URL), toda petición que intente la página falla por intercepción `Fetch` y el HTML lleva una CSP `default-src 'none'`. Un render a la vez (semáforo), 60 s de tope, HTML ≤ 24 MiB y PDF ≤ 100 MiB. El contenido del informe nunca se registra en logs.
- **Encabezado y numeración por CSS.** Se usan las cajas de margen de `@page` (Chrome ≥ 131) en vez de `displayHeaderFooter`: permiten ocultarlas en la portada y usar la tipografía del informe, y funcionan igual con «Imprimir → Guardar como PDF» del HTML. Si el HTML no las tuviera, el renderizador cae a las plantillas de Chrome.
- **Chrome.** `CHROME_PATH` o autodetección (Chrome de macOS, `chromium`, `google-chrome`, `chromium-browser`). Sin Chrome, `report.pdf` responde 503 `{error:"pdf_unavailable", message}` y la UI sugiere imprimir el HTML. La imagen Docker instala `chromium` y `fonts-inter` de Debian bookworm (≈ +300 MB). En el contenedor el usuario no es root y el seccomp por defecto bloquea los namespaces del sandbox de Chrome, así que la imagen define `CHROME_NO_SANDBOX=true` (`--no-sandbox`); fuera de Docker el sandbox queda activo. Es aceptable porque la página es HTML propio, sin JS de terceros y sin red.
- Esto cambia la decisión «Exportación PNG en el cliente» solo para el informe: el PNG de cada vista sigue rasterizándose en el navegador.

## Secuencia: un flujo por endpoint

**Endpoints detectados (parseo estático, nunca se ejecuta el repo).**
- **Go**:
  - patrones de net/http 1.22 (`"GET /x/{id}"`);
  - gorilla/mux con `.Methods(...)` (una entrada por verbo) y `PathPrefix().Subrouter()`;
  - httprouter (`router.Handle("POST", "/x", h)`);
  - chi, gin, echo y fiber con grupos.
- **Go con `go/parser`** (solo parseo):
  - un router recibido como parámetro, de una función o de un closure asignado, toma el prefijo de cada sitio de llamada: una entrada por sitio;
  - las rutas armadas con un campo de la variable de un `range` se vuelven `{}` con confianza media, o las rutas concretas si un JSON del repo declara `"endpoint": "/X"`;
  - el handler de una fábrica (`Create(rt.Endpoint)`) o de un envoltorio (`http.HandlerFunc(x)`) es esa función.
- **Spring**:
  - varias rutas y verbos (`{"/a","/b"}`, `method = {POST, PUT}`) generan el producto cartesiano;
  - `@RequestMapping` sin método es `ANY`;
  - WebFlux (`route(GET("/x"), h::m)` y el builder `route().GET(...)`);
  - JAX-RS/Quarkus (`@Path` + `@GET`, `@ApplicationPath`) y Micronaut (`@Controller` + `@Get`).
- **ASP.NET**:
  - tokens `[controller]` y `[action]`, `[Route]` de método, plantillas que empiezan con `/` o `~/` e ignoran la ruta de la clase, y `[AcceptVerbs]`;
  - rutas convencionales (confianza media) para controladores sin atributo de ruta: MVC (`/ctrl/accion`, `Index` es `/ctrl`, GET salvo verbo explícito) y Web API 2 (`/api/ctrl`, verbo por prefijo del nombre);
  - WCF `[OperationContract]` y ASMX `[WebMethod]` como método `SOAP`, con el handler en la implementación.
- **Node**:
  - Fastify y Hapi con `route({method, url|path, handler})`;
  - Koa con `new Router({prefix})`;
  - NestJS con `@All`;
  - el framework se etiqueta por los imports del archivo.
- **Python**:
  - Flask con `methods=[...]` (una entrada por verbo), `add_url_rule` con `MethodView.as_view` (una entrada por método get/post/…) y Flask-RESTful `add_resource`;
  - Django con prefijos de `include('mod.urls')`, `re_path` (grupos a `{}`), vistas basadas en clase y DRF `router.register` (CRUD según `ModelViewSet`, `ReadOnlyModelViewSet` o mixins, más `@action`);
  - aiohttp con `add_get`/`add_route`/`web.get`.
- **Ids**: varias entradas en una línea reciben un id con sufijo (`…:METODO:ruta`, con la ruta en forma clave); la primera conserva el id de siempre.
- **Ruta de muestra y ruta clave** (sesión 5): `route` conserva el nombre de los parámetros en sintaxis `{nombre}` (`:id`, `<int:pk>`, `${id}`, `{id:int}`, `[id]` → `{id}`) y es lo que se muestra; `route_key` reemplaza cada parámetro por `{}` y es lo que se compara (cliente HTTP contra entrada de otro repo, deduplicación, ids). Un cliente que escribe `${userId}` y un servidor con `:id` siguen enlazándose.
- **Go: handlers por tipos.** `s.projects.Create` se resuelve con `go/parser` (campo `projects` del receptor → `*ProjectHandlers`), no por nombre: varios handlers comparten `Create`/`List`. Con un helper `registerCRUD(g, "/products", h)` cada sitio de llamada da su prefijo **y** su handler (el argumento `h` de ese sitio). `g.GET("", h)` es la ruta del grupo. Las constantes en `r.Route(APIPrefix, …)` se resuelven.
- **Herencia de rutas**: Spring sirve los `@GetMapping` de una interfaz o de un controlador base abstracto en cada controlador concreto que los hereda (con su `@RequestMapping` o el heredado; handler = el override o el método base). ASP.NET toma el `[Route]` de la clase base.
- **Node**: `require` desestructurado (`const { ordersRouter } = require('./orders')`), `exports.fn = () => {}` como función, `router.route('/x').put(h).delete(h)`, Fastify `register(plugin, { prefix })` (también anidado, con `module.exports = async function plugin`), Hapi `server.route(require('./routes'))` y plugins `register(p, { routes: { prefix } })`, Koa `use('/x', r.routes())` y `router.del`, handlers inline solo en archivos que importan un framework de servidor, constantes de objetos de config en MAYÚSCULAS (`API_PREFIX: '/v1'`). Nest: `setGlobalPrefix('api', { exclude })` y versionado URI (`enableVersioning`, `@Controller({ version })`, `@Version(['1','2'])` → `/api/v1/...`).
- **Python**: Django `@require_http_methods`, `@require_GET/POST`, DRF `@api_view` y vistas genéricas (`ListCreateAPIView` → GET+POST…); ORM `X.objects.*` como acceso a datos.
- **gRPC-gateway**: las opciones `google.api.http` del `.proto` (incluidos `additional_bindings`) dan entradas HTTP con `service`/`rpc` del método gRPC y su handler, solo en el repo que registra el gateway (`Register<Svc>Handler…`).
- **Kotlin**: gramática `tree-sitter-grammars/tree-sitter-kotlin` (v1.1.0, bindings Go oficiales). Funciones, llamadas, anotaciones (con el caso de anotaciones de clase que la gramática lee como expresión), clases con sus bases e imports. Spring en Kotlin usa las mismas reglas que Java; Ktor: `route("/x") { get("{id}") { } }` y funciones de extensión `Route.x()` llamadas dentro de un `route`.
- **Acceso a datos en JS**: Knex (`db('users').where(...)`), modelos Sequelize/Mongoose (`Book.findByPk`), TypeORM (`find`, `findOneBy`), GORM encadenado (`r.db.WithContext(ctx).First`).

**Flujos.**
- **Cada entrada tiene su flujo**, incluso las internas (las que solo llaman otros repos) y las que no salen del repo.
- **Participantes**:
  - si el flujo se queda en un repo, sus participantes son componentes `cmp:<repo>:<componente>`: la clase o el tipo receptor de un método, o la ruta sin extensión del archivo de una función libre;
  - cada componente tiene capa: Controlador, Middleware, Servicio, Puerto, Repositorio, Consumidor, Parser, Validación, Modelo, Config, Utilidad o Componente (por nombre y luego por el directorio más profundo que diga algo; `web_fiber`/`http_api` son Controlador);
  - «Consumidor» exige evidencia de broker (el componente atiende una entrada de consumidor): un listener de ANTLR o de UI no es un consumidor de mensajes;
  - «Puerto» es la interfaz por la que se despacha una llamada;
  - los actores son `actor:client`, `actor:grpc-client` y `actor:scheduler`;
  - las APIs fuera del workspace son `ext:<host>` («API externa»);
  - si cruza repos, los componentes se colapsan a `repo:<nombre>` y se quitan las flechas internas. Así se conservan los ids de la topología, los resaltados y los flujos anteriores tal cual.
- **Despacho por tipos**:
  - **Go**: el tipo de la variable local, parámetro, receptor, variable de paquete o campo (`s.svc.Do()`). Si es una interfaz, se usan los tipos cuyo conjunto de métodos la cubre, sin mocks ni fakes;
  - **Java, C#, TS y Python**: el tipo declarado del campo y las clases que lo implementan; un `AddScoped<I, Impl>` desempata;
  - **confianza**: un implementador da «media» y se dibuja `llamador → Puerto → Adaptador` (arquitectura hexagonal: Handler → UseCase → Puerto → Adaptador → DB); varios dan el puerto más hasta 3 alternativas «alt: Impl.m()», con confianza «baja»;
  - un acceso a datos adivinado por el nombre del receptor (`userRepository.findById()` sin SQL) cede ante una función del repo que lo implementa, también en módulos JS/Python;
  - un nombre con forma de accesor (`getUser`) solo se colapsa si la función no llama a nada;
  - una salida DB adivinada por el nombre del receptor (`s.repo.Save()`, sin SQL ni tabla) cede ante una implementación del repo resuelta por tipos.
- **En Go los nombres distinguen mayúsculas** (`delete()` no es `Delete`). Una llamada con receptor solo resuelve a una función libre si el receptor es su paquete o módulo.
- **Límites**:
  - profundidad 6 y como máximo 25 flechas internas;
  - accesores, loggers y helpers triviales se recorren pero no dibujan flecha;
  - una flecha interna se dibuja si la hace el handler, si cruza de paquete o directorio, si es un puerto o alternativa, o si debajo hay DB, eventos, otro repo o una API externa;
  - las flechas repetidas se deduplican.
- **Flujo crítico**: el que cruza más repos, luego más nodos (repos, infraestructura y APIs externas) y luego más pasos. Se excluyen las entradas internas.
- **Ids estables**: primero se asignan los ids de los flujos que ya existían (cruzaban nodos) y después los nuevos.
- **API**: `GET /flows` agrega `method`, `route`, `repo`, `framework`, `handler`, `group`, `file`, `cross_repo` e `internal`.
- **Export**: Mermaid usa `actor` y la capa del componente. El SVG muestra el subtítulo y las llamadas dentro de la misma línea de vida.
- **UI**: «Secuencia» tiene un explorador de endpoints con grupos repo → controlador o archivo, búsqueda, filtros y un tope de 300 filas renderizadas.

## Repos hostiles (sesión de endurecimiento 3)

- **git endurecido en un solo lugar** (`internal/gitexec`): toda invocación lleva `-c` que anulan hooks, fsmonitor, filtros, firmas, diff externo y transportes que no sean https, con entorno mínimo y `HOME` propio. Así la config del repo (checkouts locales), la del usuario y la del sistema no pueden ejecutar nada.
- **Solo `https://github.com/<owner>/<repo>`**: la URL viene de la API de GitHub, pero se valida igual antes de llegar a git.
- **Se mide antes de escribir**: clon `--no-checkout`, `ls-tree -l` contra `ANALYSIS_MAX_CLONE_MB` y `ANALYSIS_MAX_FILES`, y recién después `checkout`.
- **Degradar, no fallar**: un archivo patológico, un pánico de un detector o el presupuesto de parseo agotado omiten lo afectado y marcan la etapa «parcial» (`degraded`). Fallar entero un análisis por un archivo raro de un repo ajeno no ayuda a leerlo.

## IA y contenido hostil (sesión de endurecimiento 4)

- **El repo es dato, nunca instrucción**: una política fija se agrega en el único punto de paso hacia el proveedor (el envoltorio de redacción), los resultados de tools van en un sobre que el contenido no puede falsificar y los extractos en bloques de código cuyo cerco es más largo que cualquier racha de backticks del texto. No se intenta detectar todas las inyecciones: se limita lo que una inyección puede lograr (tools de solo lectura sobre archivos guardados de repos visibles, presupuestos, citas verificadas, UI sin HTML).
- **agy sin tools propias**: `--sandbox` solo restringe la terminal; con esa opción sola agy leyó un archivo fuera de su directorio cuando el prompt se lo pidió. Se le niegan `read_file`, `write_file`, `command`, `read_url` y `mcp` por `--settings`. El prompt sigue viajando en argv (`--print=<prompt>`, sin shell): agy no lee el prompt de stdin en modo texto.
- **Proveedor y modelo fuera de las claves de caché**: las respuestas se validan contra el código y guardan qué proveedor las generó; cambiar de agy a LM Studio no invalida la teoría ni los resúmenes. Lo que sí entra es la versión de los prompts.

## Personas: a quién preguntar, no a quién culpar

- **Tono**: la vista y la tool `who_knows` dicen «Conoce bien», «Para preguntar», «Quién lo trajo» y «Contexto». No hay rankings de volumen ni de líneas; las personas se ordenan por actividad reciente. Las cuentas automáticas (dependabot, renovate, `[bot]`) se muestran aparte y nunca son «expertos».
- **Privacidad**: nombres, logins y avatares de GitHub sí; **emails nunca** (ni guardados ni devueltos). El email se usa en memoria para unir dos nombres de la misma persona y para leer el login de una dirección `noreply`. `gitlog` dejó de guardar el email de los commits recientes. Asuntos de commits y notas pasan por un enmascarado de emails.
- **Ventana explícita**: el clon tiene `--depth 500`, así que todo se presenta como «basado en los últimos N commits · desde <mes>». Las líneas que blame atribuye al commit borde del clon superficial son «anteriores al historial analizado» y no suman a nadie.
- **Costo acotado**: blame solo de los 150 archivos más importantes, 90 s por repo, 4 en paralelo; si se agota, la etapa queda «parcial» (no falla el análisis).
- **GitHub opcional y de solo lectura**: con token, hasta 30 llamadas GET por análisis (logins/avatares y PRs que contienen el último commit de los archivos principales). Sin token o en el demo no se llama.
- **Demo con historial sintético**: los repos de `testdata` no son repos git. Al analizar el demo, `jobs.DemoHistory` copia cada repo a un directorio temporal y arma con `git fast-import` un historial guionado (personas ficticias como «Lucía Fernández» o «Martín Ríos», logins `*-demo`, sin avatares) cuyo último commit tiene exactamente los archivos de `testdata`. Las fechas son relativas a la semana del análisis, así que el SHA es estable dentro de una semana. Efecto colateral buscado: en el demo ahora también hay churn, hotspots y bus factor. Los tests golden siguen analizando `testdata` sin historial y no cambian. Cinco comentarios del demo pasaron a `NOTE:`/`Deprecated:` (mismas líneas) para que «Notas en el código» tenga contenido.
