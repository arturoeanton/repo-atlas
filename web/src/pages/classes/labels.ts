import type { ClassBox, ClassKind, ClassRelKind, ClassRelation } from '../../api/types'

export const KIND_NOUN: Record<ClassKind, string> = {
  class: 'Clase', interface: 'Interfaz', struct: 'Struct', enum: 'Enum', record: 'Record', object: 'Objeto', type: 'Tipo',
}

/** UML stereotype shown above the name (none for a plain class). */
export function stereotype(c: ClassBox): string | undefined {
  if (c.kind === 'class') return c.abstract ? '«abstract»' : undefined
  return `«${c.kind === 'type' ? 'type' : c.kind}»`
}

export const REL_NOUN: Record<ClassRelKind, string> = {
  extends: 'Herencia', implements: 'Implementación', composition: 'Composición', association: 'Asociación', embeds: 'Embebido',
}

/** Sentence for one relation, from the dependent type's point of view. */
export function relSentence(r: ClassRelation, name: (id: string) => string): string {
  const a = name(r.from), b = name(r.to)
  const field = r.label ? ` (campo ${r.label}${r.mult ? `, ${r.mult}` : ''})` : r.mult ? ` (${r.mult})` : ''
  switch (r.kind) {
    case 'extends': return `${a} hereda de ${b}`
    case 'implements': return `${a} implementa ${b}`
    case 'composition': return `${a} contiene ${b}${field}`
    case 'embeds': return `${a} embebe ${b}`
    default: return `${a} referencia a ${b}${field}`
  }
}

export const UML = {
  inherit: '#2F5BEA',
  part: '#344054',
  ref: '#6B7380',
} as const

export const REL_COLOR: Record<ClassRelKind, string> = {
  extends: UML.inherit, implements: UML.inherit, composition: UML.part, embeds: UML.part, association: UML.ref,
}
export const REL_MARKER: Record<ClassRelKind, string> = {
  extends: 'uml-tri', implements: 'uml-tri', composition: 'uml-diamond', embeds: 'uml-diamond', association: 'uml-arrow',
}
export const REL_DASHED: Record<ClassRelKind, boolean> = { extends: false, implements: true, composition: false, embeds: false, association: false }

export const VIS_LABEL: Record<string, string> = { '+': 'público', '-': 'privado', '#': 'protegido', '~': 'de paquete' }

/** Last path segment of a package id ("repo:internal/order" → "internal/order"). */
export const pkgDir = (id: string) => id.slice(id.indexOf(':') + 1)
export const pkgLabel = (id: string) => {
  const d = pkgDir(id)
  return d === '.' ? '(raíz)' : d
}
