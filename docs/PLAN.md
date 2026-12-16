# Plan del MVP

Orden seguido y estado de cada parte.

1. **Demo sintético** (`testdata/repos`). Hecho. Siete repos en Go, Java, C#, Python, TS y Protobuf, más un monorepo, con un flujo crítico que cruza 4 repos (web-portal → api-gateway → invoices-core → Kafka → billing-service).
2. **Análisis estático por etapas** (inventario, tipo de repo, entradas y salidas, hallazgos, estados, monorepo, métricas). Hecho, con tests golden.
3. **Grafo del workspace, flujos, casos de uso y teoría determinista.** Hecho, con goldens y `TestEveryEdgeHasEvidence`.
4. **Persistencia** (goose + sqlc), **cola** (river) y **worker** con clonado seguro. Hecho.
5. **API HTTP** (Fiber v3): auth (OAuth, token, modo desarrollo), repos, análisis, vistas, export y agente SSE. Hecho, con test de integración en Postgres.
6. **IA**: agy, LM Studio y Anthropic; agente con tools, teoría IA, troubleshooting, citas verificadas y eval. Hecho.
7. **Frontend**: las 10 pantallas fieles al mock y el panel del agente. Hecho, con tests de componentes y e2e en Playwright.
8. **Empaquetado**: docker compose, Makefile y docs. Hecho.

Pendiente después del MVP: ver «Próximos pasos» en el README.
