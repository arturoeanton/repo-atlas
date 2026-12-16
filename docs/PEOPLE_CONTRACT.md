# Contrato «Personas» (`/api/workspaces/:ws/people`)

La vista «Personas» responde **a quién preguntar** por cada parte del código y **quién trajo** cada cosa. No es una auditoría ni un ranking: no hay "culpables", ni carreras de líneas de código. Todo sale del historial git del clon del análisis (`internal/analysis/people`), calculado en el worker mientras el clon existe, y se guarda con el análisis (`workspace_results.data.people`).

Privacidad: se muestran nombres, logins de GitHub y avatares (lo que GitHub ya publica). **Los emails nunca se guardan ni se devuelven**: git los lee solo para unir identidades y reconocer direcciones `noreply` de GitHub; los asuntos de commits y el texto de las notas pasan por un enmascarado de emails (`[email]`). Los ids de persona son un hash corto del login o del nombre.

## `GET /api/workspaces/:ws/people`

Solo los repos que el usuario puede ver. Sin análisis: 409.

```jsonc
{
  "analyzed": true,          // false: el resultado es anterior a la vista (reanalizar)
  "fictional": false,        // true en el workspace demo (historial y personas ficticias)
  "window": { "commits": 812, "limit": 500, "since": "2025-03-14", "until": "2026-12-01", "shallow": true }, // suma de los repos
  "max_files": 150,
  "github_prs": true,        // algún repo trae PRs de la API de GitHub
  "repos": [{
    "repo": "billing-service",
    "available": true,       // false: sin .git (copia local) o historial ilegible
    "reason": "…",           // solo si available=false
    "window": { "commits": 500, "limit": 500, "since": "2025-03-14", "until": "2026-12-01", "shallow": true },
    "activity_weekly": [{ "week": "2025-12-15", "commits": 4, "authors": 2 }],   // 52 lunes, del más viejo al más nuevo
    "calendar": [{ "date": "2026-11-30", "commits": 2 }],                        // solo días con commits
    "contributors": [{
      "id": "p1a2b3c4d5e", "name": "Ana Pérez", "login": "anap", "avatar_url": "https://avatars…",
      "commits": 120, "first_active": "2025-03-14", "last_active": "2026-11-30",
      "areas": [{ "path": "src/payments", "share": 0.62 }],   // hasta 6, las más específicas primero
      "languages": ["Go", "SQL"],
      "recent": [{ "sha": "…", "subject": "…", "author": "p1a2b3c4d5e", "date": "2026-11-30" }], // hasta 5
      "weekly": [0, 2, 1, …],                                  // alineado con activity_weekly
      "bot": false                                             // cuentas automáticas: nunca son «expertos»
    }],                                                        // ordenados por actividad reciente, no por volumen
    "areas": [{
      "path": "src/payments", "files": 12, "commits": 80, "last_touch": "2026-11-30",
      "experts": [{ "id": "p1a2b3c4d5e", "share": 0.62, "last_touch": "2026-11-30", "lines": 0.55 }], // hasta 3
      "declared_owners": ["@acme/pagos"],                      // CODEOWNERS (sin emails)
      "recent": [{ "sha": "…", "subject": "…", "author": "…", "date": "…" }], // hasta 3
      "pre_window": 0.2                                        // parte de las líneas anterior al historial analizado
    }],
    "files": [{ "path": "src/payments/charge.go", "blamed": true, "commits": 14, "experts": […], "declared_owners": […], "last": {…}, "pre_window": 0 }],
    "notes": [{ "repo": "…", "path": "…", "line": 42, "area": "src/payments", "kind": "todo|fixme|hack|note|deprecated",
                "text": "≤ 200 caracteres", "author": "p1a2b3c4d5e", "age_days": 12, "pre_window": false }],
    "prs": [{ "number": 812, "title": "…", "author": "anap", "merged_at": "…", "url": "https://github.com/…", "paths": ["…"] }],
    "blamed_files": 150, "budget_hit": false
  }]
}
```

## `GET /api/workspaces/:ws/people/file?repo=&path=`

Contexto de un archivo para el visor: `{repo, path, available, window, experts[{id,name,login?,avatar_url?,share,last_touch?,lines?}], declared_owners[], last?{sha,subject,author,date,person}, source: "file"|"area", area?, commits?, pre_window_share?}`. Si el archivo no está entre los analizados se usa el área más cercana (`source: "area"`).

## `GET /api/workspaces/:ws/people/line?repo=&path=&line=`

Lo mismo más `line`, `blamed` (el archivo tiene autoría por línea guardada), `pre_window` (la línea es anterior al historial analizado) y `commit` («Quién lo trajo»: `{sha, subject, author, date, person}`). Repo no visible: 404; línea inválida: 400.

## Cómo se calcula

- **Ventana**: `git log --no-merges -n <ANALYSIS_CLONE_DEPTH>` del clon (500 por defecto). Si el clon es superficial, los commits de `.git/shallow` son el borde: sus archivos no cuentan como cambios y las líneas que les atribuye blame son «anteriores al historial analizado».
- **Autoría por línea**: `git blame --line-porcelain -w -M -C HEAD` (ignora espacios y código movido o copiado) de los **150 archivos más importantes** (entradas y salidas detectadas, cambios recientes, funciones y tamaño; tests al final; archivos de más de 15 000 líneas no), con 4 procesos en paralelo, 20 s por archivo y **90 s por repo**; si se agota se marca `budget_hit`.
- **Conoce bien** (por archivo y por área de hasta 3 niveles de directorio): `0,55 × parte de las líneas actuales + 0,45 × parte de los cambios recientes`, donde cada commit pesa `0,5^(días/180)`. Se normaliza entre personas, se muestran hasta 3 con al menos 8 % y nunca bots.
- **Notas**: comentarios con `TODO`, `FIXME`, `HACK`, `XXX`, `NOTE` y `@deprecated`/`Deprecated:`/`[Obsolete]` (hasta 60 por repo, primero los más accionables), con su autor por blame (hasta 60 blames de una línea extra fuera de los archivos analizados).
- **GitHub** (opcional, solo con token y repos reales): `GET /repos/{o}/{r}/commits` (logins y avatares) y `GET /repos/{o}/{r}/commits/{sha}/pulls` para el último cambio de los archivos principales; **máximo 30 llamadas por análisis**, se corta ante un límite de tasa. Nunca se escribe en GitHub.
- **Seguridad**: git corre con `gitexec` (sin hooks, fsmonitor, filtros, textconv, diff externo, firmas ni configuración de usuario o sistema). Nunca se ejecuta código del repo.
