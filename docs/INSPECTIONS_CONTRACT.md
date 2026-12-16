# Contrato: vistas «Seguridad» y «Calidad» + arreglos sugeridos por IA

Ambas vistas comparten el formato `Inspection`. Siempre listas, nunca `null`. Todo hallazgo lleva evidencia `repo/path:line`: nada se inventa.

`GET /api/workspaces/:ws/security` → `Inspection` (kind `security`)
`GET /api/workspaces/:ws/quality`  → `Inspection` (kind `quality`)

```jsonc
{
  "kind": "security",
  "summary": {
    "total": 12, "alto": 3, "medio": 6, "bajo": 3,
    "by_category": [ { "id": "injection", "label": "Inyección", "count": 4 } ],
    "by_repo": [ { "repo": "api-gateway", "count": 5, "alto": 1 } ],
    "score": 72                           // 0–100, misma lógica de penalización que la salud; null si no hay código
  },
  "categories": [ { "id": "injection", "label": "Inyección", "description": "…" } ],
  "findings": [ {
    "id": "sec:api-gateway:sql-injection:internal/db/q.go:42",   // estable entre análisis del mismo commit
    "rule": "sql-injection",
    "category": "injection",
    // seguridad: injection | secrets | crypto | transport | auth | xss | deserialization | ssrf | path | config | exposure
    // calidad:   bug | error-handling | resource | concurrency | performance | smell | maintainability
    "severity": "alto",                   // alto | medio | bajo
    "confidence": "media",                // alta | media | baja (análisis sintáctico: no siempre seguro)
    "title": "Consulta SQL armada concatenando la entrada del usuario",
    "description": "Explicación en español de qué pasa y por qué importa.",
    "attack": "Escenario de ataque concreto (solo seguridad): qué enviaría un atacante y qué obtiene.",
    "cwe": "CWE-89", "owasp": "A03:2021 Inyección",          // solo seguridad, opcionales
    "fix_hint": "Arreglo genérico por reglas: usar parámetros ($1/?) en lugar de concatenar.",
    "repo": "api-gateway",
    "function": "Handler.Search",         // opcional
    "evidence": { "repo": "api-gateway", "path": "internal/db/q.go", "line": 42, "line_end": 44, "snippet": "q := \"SELECT … '\" + name + \"'\"" },
    "related": [ { "repo": "…", "path": "…", "line": 10 } ],  // p. ej. la ruta pública que llega hasta aquí
    "entry": "GET /v1/search"             // opcional: entrada pública que alcanza el hallazgo (superficie de ataque)
  } ],
  "attack_surface": {                     // solo seguridad (en calidad: listas vacías)
    "public_entries": [ { "repo": "api-gateway", "trigger": "POST /v1/invoices", "auth": "jwt", "evidence": { … } } ],   // auth: jwt | api-key | session | oauth | sin autenticación | sin determinar
    "unauthenticated": [ { "repo": "…", "trigger": "GET /debug", "evidence": { … } } ],
    "secrets": [ { "repo": "…", "kind": "aws-key", "evidence": { … } } ]   // el valor NUNCA se devuelve: solo dónde
  }
}
```

`POST /api/workspaces/:ws/findings/fix` con cuerpo `{ "id": "<finding id>" }` → `FixSuggestion`. Requiere IA activa; si no la hay, devuelve 503 con `{error}`. Puede tardar entre 10 s y 2 min. Se cachea por (versión del analizador, id, commit).

```jsonc
{
  "finding_id": "…",
  "summary": "Qué cambia y por qué, en 1–2 frases.",
  "explanation": "Markdown breve con citas [repo/path:line].",
  "patch": "--- a/internal/db/q.go\n+++ b/internal/db/q.go\n@@ … @@\n-…\n+…",   // diff unificado sugerido; "" si no aplica
  "steps": ["Paso 1…", "Paso 2…"],
  "tests": ["Caso de prueba sugerido…"],
  "risks": "Qué puede romperse al aplicarlo.",
  "citations": [ { "repo": "…", "path": "…", "line": 42 } ],
  "verified": true,                       // citas válidas y ninguna alerta: sin citas inventadas, parche del mismo archivo cuyas líneas "-" existen, sin secretos agregados, sin texto dirigido a la IA en el código (el motivo va en risks)
  "provider": "agy", "model": "Gemini (Antigravity)", "cached": false
}
```

RepoAtlas **nunca aplica** el patch ni escribe en los repos: el usuario lo copia.

Export: `GET /api/export/security|quality?workspace=<ws>&format=md` (informe Markdown) — opcional.
Agente: tools `get_security_findings` y `get_quality_findings` (filtros opcionales `repo`, `severity`, `category`).
