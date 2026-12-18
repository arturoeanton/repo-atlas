import { describe, expect, it } from 'vitest'
import { matchRepoList, normalizeRef } from './importList'

describe('normalizeRef', () => {
  it.each([
    ['SiigoLatAm/Siigo.Nomina', 'siigolatam/siigo.nomina'],
    ['https://github.com/SiigoLatAm/Siigo.Nomina', 'siigolatam/siigo.nomina'],
    ['http://www.github.com/SiigoLatAm/Siigo.Nomina/', 'siigolatam/siigo.nomina'],
    ['github.com/SiigoLatAm/Siigo.Nomina.git', 'siigolatam/siigo.nomina'],
    ['https://github.com/SiigoLatAm/Siigo.Nomina/tree/develop/src', 'siigolatam/siigo.nomina'],
    ['https://github.com/SiigoLatAm/Siigo.Nomina?tab=readme#x', 'siigolatam/siigo.nomina'],
    ['git@github.com:SiigoLatAm/Siigo.Nomina.git', 'siigolatam/siigo.nomina'],
    ['ssh://git@github.com:22/SiigoLatAm/Siigo.Nomina', 'siigolatam/siigo.nomina'],
    ['git+https://user:tok@github.acme.com/SiigoLatAm/Siigo.Nomina', 'siigolatam/siigo.nomina'],
    ['"https://github.com/SiigoLatAm/Siigo.Nomina"', 'siigolatam/siigo.nomina'],
    ['- SiigoLatAm/Siigo.Nomina', 'siigolatam/siigo.nomina'],
    ['1. SiigoLatAm/Siigo.Nomina', 'siigolatam/siigo.nomina'],
    ['SiigoLatAm/ESiigo.Microservice.AuditLogging: Líder: Diego', 'siigolatam/esiigo.microservice.auditlogging'],
    ['ESiigo.Gateway.PT', 'esiigo.gateway.pt'],
    ['', ''],
    ['https://github.com/SiigoLatAm', ''],
  ])('%s → %s', (input, want) => {
    expect(normalizeRef(input)).toBe(want)
  })
})

describe('matchRepoList', () => {
  const repos = [
    { id: 1, full_name: 'SiigoLatAm/ESiigo.Gateway.PT', name: 'ESiigo.Gateway.PT' },
    { id: 2, full_name: 'SiigoLatAm/Esiigo.Microservice.FE.CO.EventsGenerator', name: 'Esiigo.Microservice.FE.CO.EventsGenerator' },
    { id: 3, full_name: 'SiigoLatAmX/Siigo.X.Catalog', name: 'Siigo.X.Catalog' },
    { id: 4, full_name: 'other/Siigo.X.Catalog', name: 'Siigo.X.Catalog' },
  ]

  it('matches with or without prefix, ignores case, dedupes and lists the rest', () => {
    const text = [
      'https://github.com/SiigoLatAm/ESiigo.Gateway.PT',
      'SiigoLatAm/ESiigo.Gateway.PT', // duplicate
      'siigolatam/ESIIGO.MICROSERVICE.FE.CO.EVENTSGENERATOR',
      '',
      '# comentario',
      'SiigoLatAm/ESiigo.Nope',
      'https://github.com/SiigoLatAm/ESiigo.Nope', // same missing repo
      'SiigoLatAm/Otro: Líder: Alguien',
    ].join('\r\n')
    const res = matchRepoList(text, repos)
    expect(res.ids.sort()).toEqual([1, 2])
    expect(res.missing).toEqual(['SiigoLatAm/ESiigo.Nope', 'SiigoLatAm/Otro'])
  })

  it('reads CSV: skips the header and finds the repo in any column', () => {
    const text = 'nombre;repositorio;líder\nGateway;SiigoLatAm/ESiigo.Gateway.PT;Ana\n"Catálogo","https://github.com/SiigoLatAmX/Siigo.X.Catalog"\n'
    const res = matchRepoList(text, repos)
    expect(res.ids.sort()).toEqual([1, 3])
    expect(res.missing).toEqual([])
    expect(matchRepoList('Gateway;SiigoLatAm/Falta;Ana', repos).missing).toEqual(['SiigoLatAm/Falta'])
  })

  it('a bare name selects every repo with that name', () => {
    expect(matchRepoList('Siigo.X.Catalog', repos).ids.sort()).toEqual([3, 4])
  })
})
