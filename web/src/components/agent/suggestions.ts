export const VIEW_LABELS: Record<string, string> = {
  topology: 'Topología',
  sequence: 'Secuencia',
  states: 'Estados',
  packages: 'Paquetes',
  summary: 'Resumen',
  theory: 'Teoría',
  'use-cases': 'Casos de uso',
  security: 'Seguridad',
  quality: 'Calidad',
  metrics: 'Métricas',
  people: 'Personas',
  data: 'Datos',
  classes: 'Clases',
}

/** Three (four with a selection) follow-up questions relevant to the view (uses the selected item when present). */
export function suggestionsFor(view: string, selected?: string): string[] {
  switch (view) {
    case 'sequence':
      return selected
        ? [`¿Dónde puede fallar ${selected}?`, `¿Qué repos participan en ${selected}?`, '¿Qué pasos son asíncronos?']
        : ['¿Cuál es el flujo más crítico?', '¿Dónde puede fallar este flujo?', '¿Qué pasos son asíncronos?']
    case 'states':
      return selected
        ? [`¿Qué transiciones de ${selected} no tienen tests?`, `¿Desde dónde se cambia el estado de ${selected}?`, '¿Hay estados inalcanzables?']
        : ['¿Qué transiciones no tienen tests?', '¿Dónde se cambia el estado?', '¿Hay estados inalcanzables?']
    case 'packages':
      return selected
        ? [`¿Quién depende de ${selected}?`, `¿Qué se rompe si cambio ${selected}?`, '¿Hay ciclos entre paquetes?']
        : ['¿Qué paquetes violan las capas?', '¿Hay ciclos entre paquetes?', '¿Qué paquete tiene más dependientes?']
    case 'data': {
      const t = selected?.replace(/^[a-z0-9_]+:/i, '')
      return t
        ? [`¿Quién escribe en ${t}?`, `¿Qué datos sensibles guarda ${t}?`, `¿Qué se rompe si cambio el esquema de ${t}?`, `¿A quién le pregunto por ${t}?`]
        : ['¿Dónde se guardan datos personales?', '¿Qué tablas escriben varios servicios?', '¿Hay SQL construido concatenando texto?']
    }
    case 'classes': {
      const c = selected?.split(':').pop()
      return c
        ? [`¿Qué responsabilidad tiene ${c}?`, `¿Quién usa ${c}?`, `¿Qué se rompe si cambio ${c}?`]
        : ['¿Cuáles son las clases centrales del dominio?', '¿Qué interfaces tienen varias implementaciones?', '¿Qué clases tienen demasiadas responsabilidades?']
    }
    case 'summary':
    case 'theory':
      return ['¿Qué hace este sistema y por dónde empiezo a leer?', '¿Cuáles son los flujos más importantes?', '¿Qué partes son las más riesgosas de cambiar?']
    case 'security':
      return ['¿Cuáles son los hallazgos más graves y cómo se explotan?', '¿Qué rutas públicas no tienen autenticación?', '¿Hay secretos escritos en el código?']
    case 'quality':
      return ['¿Qué bugs probables hay que arreglar primero?', '¿Dónde se ignoran errores?', '¿Qué funciones son más difíciles de mantener?']
    case 'metrics':
      return ['¿Qué archivos cambian mucho y son complejos?', '¿Dónde hay riesgo por bus factor?', '¿Cómo viene la frecuencia de despliegue?']
    case 'people':
      return ['¿A quién le pregunto por la base de datos?', '¿Quién conoce mejor los endpoints?', '¿Qué áreas conoce una sola persona?']
    case 'use-cases':
      return ['¿Cuáles son los casos de uso principales?', '¿Qué caso de uso toca más servicios?', '¿Qué casos de uso no tienen tests?']
    default:
      return selected
        ? [`¿Qué se rompe si cambio ${selected}?`, `¿Quién consume los eventos de ${selected}?`, `¿De qué depende ${selected}?`, `¿A quién le pregunto por ${selected}?`]
        : ['¿Cuál es el servicio más crítico?', '¿Quién consume cada evento?', '¿Qué se rompe si cae la base de datos?']
  }
}
