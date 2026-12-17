<p align="center">
  <img src="docs/screenshots/logo.svg" width="72" alt="">
</p>

<h1 align="center">RepoAtlas</h1>

<p align="center">
  <b>Entiende cualquier sistema distribuido en minutos, no en semanas.</b><br>
  Conecta tus repos de GitHub y obtén el mapa de arquitectura, los flujos, los estados, el modelo de datos<br>
  y un agente que responde preguntas <b>citando archivo y línea</b>.
</p>

<p align="center">
  <img alt="Go" src="https://img.shields.io/badge/Go-1.27-00ADD8?logo=go&logoColor=white">
  <img alt="React" src="https://img.shields.io/badge/React-19-61DAFB?logo=react&logoColor=black">
  <img alt="Postgres" src="https://img.shields.io/badge/Postgres-16-4169E1?logo=postgresql&logoColor=white">
  <img alt="tree-sitter" src="https://img.shields.io/badge/parser-tree--sitter-8A2BE2">
  <img alt="Licencia MIT" src="https://img.shields.io/badge/licencia-MIT-green">
  <img alt="Análisis estático" src="https://img.shields.io/badge/c%C3%B3digo%20analizado-nunca%20se%20ejecuta-success">
</p>

<p align="center">
  <img src="docs/screenshots/tour.gif" alt="Recorrido por RepoAtlas: resumen, teoría, topología, secuencia, estados, datos, clases y seguridad" width="900">
</p>

---

## El problema

Llegas a un equipo nuevo. Hay 7 repos en 5 lenguajes, Kafka en el medio, tres bases de datos y nadie que tenga tiempo de explicarte cómo encaja todo. La documentación quedó vieja hace dos años.

**RepoAtlas lee el código y te lo explica.** Sin instalar agentes en tus servidores, sin ejecutar nada y sin inventar: cada dato que muestra cita el archivo y la línea de donde sale.

<p align="center">
  <img src="docs/screenshots/hero-agent.png" alt="El agente responde qué se rompe si cambias billing-service y resalta en el mapa los repos afectados, con 18 citas verificadas" width="900">
  <br><sub><b>«¿Qué se rompe si cambio billing-service?»</b> El agente responde, resalta en el mapa el origen y los afectados, y verifica cada una de sus 18 citas contra el código.</sub>
</p>

## Lo que obtienes

<table>
<tr>
<td width="50%" valign="top">
<img src="docs/screenshots/summary.png" alt="Resumen de cada repo">
<h3>📄 Resumen en 30 segundos</h3>
Qué hace cada repo, cómo funciona y por dónde empezar a leer. Cada frase con su cita.
</td>
<td width="50%" valign="top">
<img src="docs/screenshots/theory.png" alt="Teoría del sistema">
<h3>🧠 La teoría del sistema</h3>
El sistema en una frase, los conceptos del dominio, el flujo más importante y las preguntas de onboarding ya respondidas.
</td>
</tr>
<tr>
<td valign="top">
<img src="docs/screenshots/topology.png" alt="Topología entre repos">
<h3>🗺️ Topología entre repos</h3>
Quién llama a quién: HTTP, gRPC, eventos de Kafka, bases de datos y contratos <code>.proto</code> compartidos.
</td>
<td valign="top">
<img src="docs/screenshots/sequence.png" alt="Diagrama de secuencia">
<h3>🔀 Diagramas de secuencia</h3>
Cada endpoint seguido de punta a punta a través de los repos, con la evidencia y los hallazgos de cada paso.
</td>
</tr>
<tr>
<td valign="top">
<img src="docs/screenshots/states.png" alt="Máquinas de estado">
<h3>🔁 Máquinas de estado</h3>
Detectadas desde enums y desde el SQL (<code>UPDATE … SET status</code>), con los estados sin tests y las transiciones fuera de patrón.
</td>
<td valign="top">
<img src="docs/screenshots/data.png" alt="Modelo de datos">
<h3>🗄️ Modelo de datos</h3>
Diagrama ER inferido de DDL, migraciones y ORMs, con datos personales, secretos y quién escribe cada tabla.
</td>
</tr>
<tr>
<td valign="top">
<img src="docs/screenshots/classes.png" alt="Diagrama de clases UML">
<h3>🧩 Diagrama de clases UML</h3>
Clases, interfaces y relaciones reales de Go, Java, Kotlin, C#, TypeScript y Python, paquete por paquete.
</td>
<td valign="top">
<img src="docs/screenshots/security.png" alt="Seguridad">
<h3>🛡️ Seguridad y calidad</h3>
Inyección, SSRF, secretos, criptografía débil, rutas sin autenticación, N+1, errores ignorados… Cada hallazgo con el escenario de ataque y el arreglo.
</td>
</tr>
</table>

### Cada consulta SQL, explicada en una línea

<p align="center">
  <img src="docs/screenshots/sql-explain.png" alt="Consultas SQL explicadas con alertas" width="820">
</p>

RepoAtlas traduce cada consulta a una frase («Lee todas las columnas de scores cuando score > threshold») y marca lo peligroso: SQL armado concatenando texto, `UPDATE` o `DELETE` sin `WHERE`, `SELECT *`, o consultas que no filtran por tenant. Esto no usa IA. Para las consultas complejas (varios JOINs, CTE, ventanas) hay **«Explicar con IA»**.

## Por qué confiar en lo que dice

| | |
|---|---|
| 🔍 **La verdad es el código** | Todo sale de leer las fuentes con tree-sitter. Cada nodo, arista, estado y hallazgo cita `repo/ruta:línea`. |
| 🚫 **Nunca ejecuta tu código** | No compila, no instala dependencias, no corre tests. Clona con `--depth` en un directorio temporal y lo borra al terminar. |
| ✅ **IA verificada** | La IA nunca recibe el repo entero, solo los fragmentos que hacen falta. Lo que responde se comprueba contra el código: una cita que no existe se marca «no verificado» y una transición o URL que no aparece en la línea citada se descarta. |
| 🟣 **La IA se ve distinta** | Lo que agrega la IA se dibuja punteado, en violeta y con la etiqueta «IA». Siempre sabes qué vino del código y qué fue inferido. |
| 🔐 **Tu token, protegido** | Se usa solo para clonar, se guarda cifrado (AES-GCM) y nunca aparece en logs. |
| 🧰 **Funciona sin IA** | Mapas, flujos, estados, datos, clases, seguridad, calidad y métricas son 100 % deterministas. La IA (agy/Gemini, LM Studio local o Anthropic) es opcional. |

## Pruébalo en 3 comandos

```bash
docker compose up --build                 # postgres + api + worker + web
docker compose exec api api seed-demo     # carga el demo «acme»: 7 repos en 5 lenguajes
open http://localhost:5173                # «Entrar en modo desarrollo»
```

¿Quieres tus repos? Agrega `GITHUB_TOKEN=$(gh auth token)` en `.env` antes de arrancar.

**Lenguajes:** Go · Java · Kotlin · C# / .NET · Python · TypeScript / JavaScript · Protobuf<br>
**Frameworks:** Spring, ASP.NET, chi, gin, echo, FastAPI, Flask, Django, Express, NestJS, Next.js, gRPC, Kafka, RabbitMQ, JPA, EF Core, GORM, Prisma, SQLAlchemy y más ([lista completa](#qué-detecta-por-lenguaje)).

---

# Documentación

## Arrancar

Requisitos: Docker. Para desarrollo local, además Go 1.27+ y Node 22+.

```bash
cp .env.example .env          # opcional: GITHUB_TOKEN=$(gh auth token) para usar tus repos
docker compose up --build     # postgres + api + worker + web
docker compose exec api api seed-demo   # carga el workspace de demo "acme"
open http://localhost:5173    # «Entrar en modo desarrollo»
```

Sin Docker para la app (Postgres sí va en docker):

```bash
make seed-demo   # analiza testdata/repos como workspace "acme"
make dev         # API :8080 (análisis inline) + Vite :5173
```

### Entrar

- **GitHub OAuth**: define `GITHUB_CLIENT_ID` y `GITHUB_CLIENT_SECRET`. El callback es `http://localhost:8080/api/auth/github/callback` y los scopes son `repo` y `read:org`.
- **Token**: pega en la pantalla de login un token de `gh auth token`, o ejecuta `gh auth token | go run ./cmd/api login`, que imprime un enlace de un solo uso.
- **Modo desarrollo** (`APP_ENV=development`): usa `GITHUB_TOKEN` si está definido. Si no, entra como usuario demo, que solo ve el workspace `acme`.

### IA (opcional)

El orden de prioridad es **agy** (Antigravity CLI, suscripción de Google Gemini), luego **LM Studio** y luego **Anthropic**. Con `AI_PROVIDER=auto` se usa el primero que responda.

```bash
make ai-check    # qué proveedor responde
make ai-bridge   # necesario solo con docker: expone el agy del host al contenedor
make eval-ai     # 19 preguntas sobre el demo; aprueba con ≥ 2/3 criterios
```

- **OpenAI Connector** (la IA de tu organización): cualquier servicio compatible con la API de chat de OpenAI —la pasarela propia de la empresa, LiteLLM, vLLM, Azure detrás de un proxy…—. Se configura con la dirección base (la misma `base_url` que usaría un SDK de OpenAI, p. ej. `https://ia.tu-organizacion.com/v1`), la clave o token si lo pide y el nombre del modelo: `OPENAI_BASE_URL`, `OPENAI_API_KEY`, `OPENAI_MODEL`, o desde la interfaz. Cuando está configurado es el primero que se usa. Si el servicio no publica `/models`, basta con indicar el modelo. `OPENAI_LIVE_BASE_URL=… go test ./internal/ai -run TestOpenAILive -v` lo prueba contra el servicio real.
- **agy**: inicia sesión una vez en el host con `agy`.
- **LM Studio**: carga un modelo y activa el servidor en `:1234`.
- **Ollama**: Ollama Cloud con una clave de [ollama.com/settings/keys](https://ollama.com/settings/keys) (`OLLAMA_API_KEY` o desde la interfaz), o tu servidor Ollama (`OLLAMA_URL`).
- **ChatGPT**: usa tu suscripción (Plus, Pro, Business…) sin clave de API, a través de Codex CLI: `npm i -g @openai/codex && codex login` → «Sign in with ChatGPT». Corre como agy: directorio vacío, sandbox de solo lectura, sin tu `config.toml` ni secretos en el entorno.
- **Anthropic**: define `ANTHROPIC_API_KEY`, o carga la clave desde la interfaz.

**Configurar desde la interfaz:** menú de la cuenta → «Configuración de IA», o el nombre del proveedor al pie del chat.
- Eliges un proveedor y solo ves lo que ese proveedor necesita: modelo (la lista sale del proveedor), clave o dirección. Opcionalmente, «si no responde, usar otro proveedor disponible».
- «Probar conexión» hace una consulta mínima real con los valores del formulario, sin guardarlos.
- Al guardar, el cambio se aplica al instante en ese proceso y en menos de 15 s en los demás (worker y otras réplicas de la API). La configuración guardada tiene prioridad sobre las variables de entorno; «Restablecer» vuelve a ellas.
- Las claves de Anthropic, de Ollama Cloud y del proveedor de la organización se guardan cifradas (AES-GCM con `APP_SECRET_KEY`) y nunca se devuelven.
- El binario de agy y su puente siguen siendo solo variables de entorno: qué ejecuta el servidor no se elige desde un navegador.
- Quién puede cambiarla: en desarrollo, cualquiera; en producción, solo los logins de `ADMIN_LOGINS` (separados por comas). Los demás la ven en modo de solo lectura.

**Referencias con `@` en el chat:** al escribir `@` se despliegan los repos, archivos, endpoints, tablas, componentes de infraestructura y máquinas de estado reales del workspace (solo los repos que puedes ver).
- Se navega con flechas, Enter o Tab para insertar y Esc para cerrar.
- La referencia queda resaltada en el texto y viaja con su id exacto. El servidor la valida antes de dársela a la IA, junto con la herramienta con la que consultarla, así la respuesta no depende de que el modelo adivine qué quisiste decir.

**Completar con IA (solo donde el análisis estático no llega):**
- **Estados:** transiciones que escriben un estado con un valor dinámico o una constante (`t.Status = core.TenantActive`). Cada transición tiene que citar la línea que escribe el estado; si dice venir de un estado concreto, la guardia tiene que estar en el mismo archivo.
- **Secuencia:** URLs de llamadas HTTP armadas en tiempo de ejecución (`c.base()+"/v1/…"`). El valor tiene que aparecer literal en la línea citada, como URL o como nombre de variable de entorno.
- **Datos → «Explicar con IA»:** solo en consultas que la explicación determinista marca como complejas (2+ JOINs, CTE, subconsultas, ventanas, FILTER, UNION). La IA recibe esa consulta y la función que la ejecuta. Se descarta toda oración que nombre una tabla o columna que no esté en el SQL. Queda en caché por consulta y se muestra siempre junto al SQL original.
- Lo que agrega la IA se dibuja aparte (punteado, violeta, «IA») y se puede ocultar. Estados y URLs se completan solos después de cada análisis si hay un proveedor disponible; si no, aparece el botón.

Sin IA, todo lo demás funciona: mapas, métricas, teoría por reglas, troubleshooting por reglas y la explicación de cada consulta SQL.

## Exportar el informe

En cualquier vista de un workspace, **Exportar informe** (arriba a la derecha) baja el análisis completo: portada, resumen ejecutivo, topología, endpoints, flujos, máquinas de estado, casos de uso, modelo de datos, seguridad, calidad, métricas, monorepo y apéndice de método. Cada dato cita `repo/ruta:línea`; lo que no se pudo medir figura como «—» o «sin datos suficientes» y los secretos nunca muestran su valor.

| Formato | Endpoint | |
|---|---|---|
| PDF (A4) | `GET /api/workspaces/:ws/report.pdf` | Chrome/Chromium headless sin red. Sin Chrome devuelve 503: instalá Chromium o definí `CHROME_PATH` (la imagen Docker ya lo trae). |
| Markdown | `GET /api/workspaces/:ws/report.md` | GitHub-flavored, con diagramas Mermaid. |
| HTML | `GET /api/workspaces/:ws/report.html` | Autocontenido; «Imprimir → Guardar como PDF» del navegador da el mismo resultado que el PDF. |

Los diagramas por vista (SVG, PNG, Mermaid) siguen en **Exportar**.

## Despliegue declarado: compose, Kubernetes, Helm y Terraform

Lo que el repo declara para desplegarse se lee como datos (nunca se aplica ni se ejecuta):

- **docker-compose y manifiestos de Kubernetes**: programas, imágenes, variables de entorno y ConfigMaps.
- **Charts de Helm**: los templates se leen con el `values.yaml` del propio chart: `{{ .Values.a.b }}` toma el valor declarado, los bloques `if`/`else` se muestran u ocultan según esos valores y el nombre de la release es el del chart. Lo que depende de valores que el chart no trae queda vacío.
- **Terraform** (`.tf`): bases, cachés, colas, brokers y buckets gestionados (`aws_db_instance`, `google_sql_database_instance`, `google_redis_instance`, `aws_sqs_queue`, `aws_s3_bucket`, `aws_msk_cluster`, sus equivalentes de Azure…) pasan a la infraestructura declarada del repo, con el archivo y la línea del recurso.

## Métricas: qué sale de dónde

La vista de Métricas dice, arriba, de qué fuente sale cada grupo y si el análisis la tuvo (`Disponible`, `Parcial`, `Sin conexión`, `Sin datos`):

| Fuente | Alimenta | Necesita |
|---|---|---|
| Código | LOC, complejidad media, duplicación, acoplamiento (entra / sale) | Nada: se calcula del código analizado |
| Historial de git | Hotspots (cambios × complejidad, sobre 30, 90 o 365 días) y bus factor | Que el repo sea un clon de git; sin llamadas externas |
| API de GitHub | DORA (frecuencia de despliegue, lead time, tasa de fallo, tiempo de restauración) y flujo de pull requests | Sesión de GitHub o token con lectura de los repos |
| Informes de cobertura | Columna Cobertura | Un informe (abajo) |

Sin token ni informes, las dos primeras filas funcionan igual y cada tarjeta vacía dice qué le falta: no es lo mismo «sin conexión a GitHub» que «conectado, pero hay 2 despliegues en el periodo y hacen falta 3».

**DORA**: despliegues = Deployments de GitHub; si no hay, Releases; si no, ejecuciones de workflows cuyo nombre cumpla `DEPLOY_WORKFLOW_RE`. Incidentes = issues con la etiqueta `INCIDENT_LABEL` (por defecto `incident`).

**Cobertura**, en este orden:

1. Un informe cargado por el dueño del workspace: en la vista (debajo de la tabla) o con `PUT /api/workspaces/:ws/coverage` y cuerpo `{"repo": "api", "name": "lcov.info", "report": "<texto del informe>"}` o `{"repo": "api", "pct": 83.5}`; `{"repo": "api"}` lo quita. Del informe solo se guarda el porcentaje. Hasta 1 MB por pedido: para informes más grandes, el resumen o el porcentaje.
2. Un artefacto de GitHub Actions cuyo nombre contenga `coverage`, `lcov`, `jacoco` o `cobertura`.
3. Un informe dentro del repo, con el nombre que las herramientas escriben (`lcov.info`, `coverage.xml`, `cobertura.xml`, `jacoco.xml`, `coverage.out`, `coverage-summary.json`…), el más cercano a la raíz.

Formatos: lcov, Cobertura, JaCoCo, perfil de Go, resumen de Istanbul y JSON `{"line_rate": 0.83}` / `{"coverage": 83}` / `{"lines": {"covered": 830, "total": 1000}}`. Los informes se leen como datos; nunca se ejecuta nada del repo.

## Depurar el análisis de un repo local

Para ver qué detecta el pipeline en una copia local, sin levantar la API ni la base:

```sh
RA_DIR=/ruta/al/repo go test -count=1 -v -run TestLocalDir ./internal/analysis/pipeline/
RA_DIR=/ruta/al/repo RA_FINDINGS=1 go test -count=1 -v -run TestLocalDir ./internal/analysis/pipeline/   # incluye hallazgos
```

Muestra los endpoints, las llamadas salientes, los flujos y, opcionalmente, los hallazgos. Solo lee los archivos: nunca ejecuta código del repo.

## Tareas

| | |
|---|---|
| `make dev` | API + web con recarga |
| `make test` | Go (goldens, integración con Postgres) + typecheck y vitest |
| `make lint` | golangci-lint + tsc |
| `make e2e` | Playwright: login → repos → topología → agente → métricas (con `make dev` corriendo) |
| `make generate` | sqlc + regenerar goldens |

## Qué detecta por lenguaje

| Lenguaje | Entradas | Salidas |
|---|---|---|
| Go | `net/http`, chi, gin, echo (`HandleFunc`/`Get`/`Post`…), servidores gRPC (`Register…Server`), consumidores Kafka, `robfig/cron` | `http.NewRequest`/`http.Get`, clientes gRPC (`pb.New…Client`), productores Kafka, pgx/`database/sql` |
| Java | Spring (`@RestController`, `@…Mapping`), gRPC (`…ImplBase`), `@KafkaListener`, `@RabbitListener`, `@JmsListener`, `@SqsListener`, `@Scheduled` | `RestTemplate`, `WebClient`, stubs gRPC, `KafkaTemplate.send`, JPA/`jdbcTemplate` |
| C# / .NET | ASP.NET minimal APIs (`MapGet`/`MapPost`…) y controllers, `Grpc.AspNetCore`, consumidores Kafka/RabbitMQ, hosted services con cron | `HttpClient` (`GetAsync`, `PostAsJsonAsync`…), clientes gRPC, `ProduceAsync`, EF Core (`SaveChanges`)/Npgsql |
| Python | FastAPI, Flask, Django (`urls.py`), `grpcio` servicers, consumidores Kafka (`KafkaConsumer`, aiokafka), APScheduler/cron | `requests`, `httpx`, stubs gRPC, `produce`/`send`, psycopg/asyncpg |
| TypeScript / JS | Next.js (`app/**/route.ts`), Express, NestJS (`@Controller`, `@EventPattern`) | `fetch`, `axios`, clientes gRPC, productores Kafka, Prisma |
| Protobuf | `service`/`rpc`/`message` (contratos entre repos) | — |

**C# con Roslyn.** En repos .NET, RepoAtlas usa el compilador de C# (`repoatlas-csindex`, en `tools/csindex`; `make csindex`, ya incluido en la imagen Docker) para saber de qué tipo es cada receptor. Solo parsea y resuelve el código: no compila con MSBuild, no restaura NuGet y no ejecuta nada del repo. Una llamada es acceso a base de datos solo si su tipo es un driver u ORM (`IDbConnection`/Dapper, `NpgsqlConnection`, `SqlConnection`, `DbContext`, `IMongoCollection`…), nunca por el nombre de la variable (`_repo`, `_db`). Si el tipo viene de un paquete y no es un driver (por ejemplo, `IRepositoryClient` de una librería que habla con un data gateway), aparece como **cliente de paquete**: el código no dice a qué servicio va, así que RepoAtlas sugiere uno a partir de la configuración (`DataGateway:BaseUri` → el repo `…DataGateway`) y el dueño del workspace lo confirma en el inspector de la topología. La arista queda marcada como «declarada por una persona». Con esa arista, la topología ofrece dos vistas: **Red** (quién llama a quién) y **Datos** (dónde están los datos: servicio → base «vía» el gateway). Sin la herramienta, el análisis de C# sigue con las reglas sintácticas y lo avisa como análisis parcial.

**Tipos reales de los SDK en C#.** Para que Roslyn conozca los tipos de los SDK públicos que el repo usa (Azure Service Bus, Temporal, Npgsql, MongoDB, Redis…), RepoAtlas lee los `PackageReference` de los proyectos, descarga esos paquetes de nuget.org y entrega a Roslyn sus ensamblados solo como metadatos: no hay `restore`, ni MSBuild, ni se ejecuta nada del repo ni del paquete. Solo se piden paquetes del catálogo de SDK conocidos; el nombre de un paquete privado nunca sale de la máquina. La caché queda en `NUGET_CACHE_DIR` (por defecto, la caché del usuario) y `CSINDEX_NUGET=off` lo desactiva: los tipos de paquetes vuelven a reconocerse por nombre y `using`.

**Desplegables.** Un repo puede construir varios programas (una API y un worker, un servidor y su aplicación web). RepoAtlas los reconoce por lo que los declara ejecutables —un proyecto .NET web o con `OutputType Exe`, un `package main` de Go, un directorio con Dockerfile y manifiesto propio— y reparte entre ellos los puntos de entrada, las bases y los sistemas que usa el código de cada uno.

**C4.** El mapa de arquitectura dibuja los tres niveles de C4 con lo que el análisis leyó del código: **Contexto** (el sistema, quién lo usa y los sistemas externos), **Contenedores** (cada desplegable, sus bases, cachés, buckets y colas) y **Componentes** (las clases y archivos que cruzan los flujos de un contenedor). El modelo se exporta a **Structurizr DSL** (`/api/export/c4?workspace=…&format=structurizr`) y a **Mermaid C4** por nivel (`format=mermaid&level=context|containers|components&container=…`). La vista **Datos** muestra una fila por almacén con quién lo lee y lo escribe, y marca las bases compartidas y las tablas que un servicio lee de otro.

**Varios programas en un repo.** Cuando un repo tiene varios desplegables, cada relación sale del programa cuyo código la hace: su base (por el nombre de la conexión que registra, `AddNpgsqlDbContext<…>("catalogdb")`), los eventos que publica y los que consume, y a qué otro programa llama. Los nombres salen del despliegue que el repo declara —`compose`, manifiestos de Kubernetes y el host de .NET Aspire—: `http://shipping:8080` es el programa de `src/shipping`. En .NET se leen además los buses de eventos tipados (`PublishAsync(new OrderStarted(…))`, `AddSubscription<TEvento, THandler>()`), los `HttpClient` tipados con su `BaseAddress` y los clientes gRPC registrados; el código generado (stubs de protobuf/gRPC) no cuenta como quien llama.

**Clientes propios y configuración.** Un front casi nunca llama a `fetch` con la URL entera: se leen las instancias de axios con su `baseURL`, los clientes OpenAPI generados (`client.get({ url })`, `__request(OpenAPI, …)`) y las funciones del repo que envuelven a `fetch`. En Python se siguen los ajustes que el programa escribe una vez (`app.config["ORDERS_URI"] = 'http://{}/orders'.format(os.environ.get(…))`) y las cadenas armadas con `.format` o f-strings. La dirección de cada variable es la que el despliegue declara para ese programa, incluidos los `ConfigMap` que toma con `envFrom`. Un `pom.xml`/`build.gradle` de Spring Boot, jib o Quarkus, un `package.json` con `start`, un proyecto Python con scripts o `manage.py` son desplegables aunque no tengan Dockerfile. El motor de la base sale de la configuración del ORM (`provider` de Prisma, `dialect` de Sequelize/Knex/TypeORM).

**Nombres fuera de SQL.** En Python y JS/TS se leen la base y la colección de Mongo (`client["shop"]`, `db.collection("users")`), la tabla de DynamoDB (`dynamodb.Table("orders")`, `TableName`) y el índice de Elasticsearch. En Go, el topic de Kafka se lee donde el código lo escribe —el literal del mensaje, del `Writer` o del `ReaderConfig`— y se sigue hasta su valor, incluso si es una variable de paquete que sale de una función con un valor por defecto.

**Mapa, C4 e informe.** Cada nivel de C4 se exporta también como SVG y PNG, además de Structurizr DSL y Mermaid. Las tarjetas del mapa se ensanchan al nombre más largo para no cortar etiquetas. El informe (PDF, HTML, Markdown) incluye los programas que cada repo despliega, dónde están los datos —quién lee y escribe cada almacén— y los hallazgos de datos compartidos, siempre filtrados por los repos que quien lo pide puede ver.

**Secuencias en .NET por tipo real.** Con el índice de Roslyn, un `mediator.Send(comando)` llega al handler declarado para ese tipo (`IRequestHandler<Comando, …>`), las llamadas siguen el tipo que resolvió el compilador (`_orders.UnitOfWork.SaveEntitiesAsync()` → `IUnitOfWork` → su implementación) y una consulta LINQ llega a la tabla de su entidad aunque esté guardada en una variable `IQueryable<T>`. En Python y JS, una variable construida con una clase del repo (`contacts_db = ContactsDb(uri)`) se sigue por esa clase.

Además detecta:
- **Configuración**: compose, k8s, `.env.example`, `application.yml` y `appsettings.json`, para saber a qué servicio apunta cada URL.
- **Dueños**: CODEOWNERS.
- **Modelo de datos** (vista «Datos»): tablas y columnas desde DDL (`.sql`, migraciones Flyway/goose, SQL en strings) y ORMs (JPA, EF Core, GORM, Prisma, SQLAlchemy/Alembic, TypeORM, Django), diagrama ER con relaciones (FK, navegación ORM o inferidas por `x_id`), cada consulta con su cita y puntos sensibles: datos personales, secretos en texto plano, datos de tarjeta, SQL armado por concatenación, tablas escritas por varios repos, `UPDATE`/`DELETE` sin `WHERE`, `SELECT *` y tablas sin PK.
- **Diagrama de clases** (vista «Clases», UML): clases, interfaces, structs, enums y records de Go, Java, Kotlin, C#, TypeScript, JavaScript y Python, con sus atributos y métodos (visibilidad, estáticos, abstractos) y las relaciones que el código declara: herencia, implementación (en Go, por inclusión del conjunto de métodos, como lo comprobaría el compilador), composición y asociación (el tipo de un campo, con multiplicidad `*` para colecciones; en Python también `relationship()`/`ForeignKey()` de SQLAlchemy y Django). Una relación existe solo si el otro tipo está declarado en el mismo repo: los supertipos de librerías se listan aparte. Se dibuja un paquete por vez (los 30 tipos más conectados) con los tipos relacionados de otros paquetes; un buscador recorre todos. Se calcula al abrir la vista a partir de las fuentes guardadas (≈0,2 s cada 600 archivos), así que los análisis anteriores también la tienen.
- **Seguridad** (vista «Seguridad», inspección estática en seco): inyección SQL (reusa `sql-concat` de «Datos») y de comandos, `eval`, SSRF, rutas de archivo desde la petición, XSS (`dangerouslySetInnerHTML`, `innerHTML`, `v-html`, `template.HTML`, `Html.Raw`), secretos escritos en código o configuración (claves AWS/GitHub/Slack/Stripe/Google, claves privadas, JWT, `password = "…"`; nunca se devuelve el valor), criptografía débil (MD5/SHA-1, DES/RC4/ECB, aleatorio predecible para tokens, IV fijo, bcrypt < 10), TLS sin verificar, tráfico sin TLS, rutas públicas sin autenticación, JWT sin verificar firma, CORS `*` con credenciales, modo debug, errores internos devueltos al cliente, secretos en logs y deserialización insegura. Cada hallazgo trae escenario de ataque, CWE/OWASP, arreglo y confianza; la superficie de ataque lista cada entrada pública con su autenticación.
- **Calidad** (vista «Calidad»): errores ignorados, catch/except vacíos, panics en librerías, recursos sin cerrar, `defer` en bucles, goroutines sin señal de fin, captura de la variable del bucle (go < 1.22), N+1, regex y concatenación en bucles, comparaciones dudosas (`==` en JS, `is` con literales, `== None`, floats), argumentos mutables por defecto, código inalcanzable, funciones largas, anidamiento profundo, muchos parámetros, complejidad alta, archivos enormes, TODO/FIXME y prints de depuración.
- **Arreglo sugerido por IA** (opcional): para cualquier hallazgo, un parche unificado con pasos, tests y riesgos, citado y verificado contra el código. RepoAtlas nunca lo aplica.
- **Hallazgos**: doble escritura sin outbox, consumidor sin DLQ, cliente sin timeout, contrato sin versionar, repo sin CODEOWNERS, transición de estado fuera de patrón, estados sin tests, ciclos, huérfanos y violaciones de límites en monorepos.

## Producción

La imagen arranca con `APP_ENV=production`, y en ese modo la API y el worker **no arrancan** con una configuración insegura:

| Variable | Obligatoria | Nota |
|---|---|---|
| `APP_SECRET_KEY` | sí | `openssl rand -hex 32`. Cifra los tokens de GitHub (AES-GCM). Para rotarla, pasa la anterior en `APP_SECRET_KEY_PREVIOUS` y corre `api rotate-key`. |
| `WEB_URL`, `API_URL` | sí | Con `https://`: la cookie de sesión sale con `Secure` y se envía HSTS. `http://` solo se acepta en `localhost`. |
| `GITHUB_CLIENT_ID`, `GITHUB_CLIENT_SECRET` | sí | Callback de la OAuth App: `$API_URL/api/auth/github/callback`. |
| `DATABASE_URL` | sí | Postgres 16. Las migraciones se aplican solas al arrancar. |
| `ADMIN_LOGINS` | no | Logins de GitHub (separados por comas) que pueden cambiar la configuración de IA desde la interfaz. Vacío: nadie, y la IA se configura solo por variables de entorno. |
| `DEV_LOGIN` | no | Prohibido en producción: entraría cualquiera con el `GITHUB_TOKEN` del servidor. |
| `ANALYSIS_*`, `WORKER_CONCURRENCY`, `LOADER_CACHE_MB` | no | Límites de tamaño, tiempo y memoria (ver `.env.example`). |

- **Procesos:** corre la API (`api serve`) y al menos un worker (`worker`); con `ANALYSIS_INLINE=false`, los análisis van a la cola River. Pon delante un proxy con TLS que sirva `web/dist` y pase `/api` a la API.
- **Permisos de GitHub:** OAuth pide el scope `repo` (GitHub no tiene uno de solo lectura para repos privados). RepoAtlas solo clona y lee, nunca escribe; si te preocupa, usa una GitHub App o un token fine-grained de solo lectura.
- **Límites conocidos de una instancia:**
  - El rate limit es por proceso: con varias réplicas de la API, el límite efectivo se multiplica.
  - Con agy, el prompt (ya sin secretos) va en los argumentos del proceso, visibles para otros procesos del mismo contenedor.
- **Copias de seguridad:** todo el estado vive en Postgres. Los clones son temporales y se borran al terminar y al arrancar.

## Límites conocidos

- La resolución de llamadas es sintáctica (tree-sitter y heurísticas de nombres); no hay type-checking. Cada arista lleva su `confidence` y su evidencia.
- SCIP está desactivado: exigiría compilar los repos (ver `docs/DECISIONS.md`).
- Cobertura: informe cargado en la vista de Métricas, artefacto de Actions o informe dentro del repo (ver «Métricas: qué sale de dónde»). Dependencias desactualizadas: «—».
- DORA necesita Deployments, Releases o workflows de deploy, con al menos 3 muestras en el período. Si no, muestra «sin datos suficientes».
- El demo no tiene historial git, así que churn, hotspots y bus factor aparecen como «—».
- Las respuestas de la IA sin citas válidas se marcan como «no verificado».
- Seguridad y calidad son reglas sintácticas: el seguimiento de datos de la petición es dentro de una misma función (no entre funciones) y cada hallazgo indica su confianza (alta, media o baja).

Más detalle en [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) y [docs/DECISIONS.md](docs/DECISIONS.md).

## Licencia

[MIT](LICENSE). Si RepoAtlas te ahorró una semana de onboarding, déjale una ⭐: ayuda a que llegue a más equipos.
