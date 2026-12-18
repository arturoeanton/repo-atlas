import { describe, expect, it } from 'vitest'
import { matchRepoList, normalizeRef } from './importList'

describe('normalizeRef', () => {
  it.each([
    ['AcmeLatAm/Acme.Nomina', 'acmelatam/acme.nomina'],
    ['https://github.com/AcmeLatAm/Acme.Nomina', 'acmelatam/acme.nomina'],
    ['http://www.github.com/AcmeLatAm/Acme.Nomina/', 'acmelatam/acme.nomina'],
    ['github.com/AcmeLatAm/Acme.Nomina.git', 'acmelatam/acme.nomina'],
    ['https://github.com/AcmeLatAm/Acme.Nomina/tree/develop/src', 'acmelatam/acme.nomina'],
    ['https://github.com/AcmeLatAm/Acme.Nomina?tab=readme#x', 'acmelatam/acme.nomina'],
    ['git@github.com:AcmeLatAm/Acme.Nomina.git', 'acmelatam/acme.nomina'],
    ['ssh://git@github.com:22/AcmeLatAm/Acme.Nomina', 'acmelatam/acme.nomina'],
    ['git+https://user:tok@github.acme.com/AcmeLatAm/Acme.Nomina', 'acmelatam/acme.nomina'],
    ['"https://github.com/AcmeLatAm/Acme.Nomina"', 'acmelatam/acme.nomina'],
    ['- AcmeLatAm/Acme.Nomina', 'acmelatam/acme.nomina'],
    ['1. AcmeLatAm/Acme.Nomina', 'acmelatam/acme.nomina'],
    ['AcmeLatAm/EAcme.Microservice.AuditLogging: Líder: Ana', 'acmelatam/eacme.microservice.auditlogging'],
    ['EAcme.Gateway.PT', 'eacme.gateway.pt'],
    ['', ''],
    ['https://github.com/AcmeLatAm', ''],
  ])('%s → %s', (input, want) => {
    expect(normalizeRef(input)).toBe(want)
  })
})

describe('matchRepoList', () => {
  const repos = [
    { id: 1, full_name: 'AcmeLatAm/EAcme.Gateway.PT', name: 'EAcme.Gateway.PT' },
    { id: 2, full_name: 'AcmeLatAm/Eacme.Microservice.FE.CO.EventsGenerator', name: 'Eacme.Microservice.FE.CO.EventsGenerator' },
    { id: 3, full_name: 'AcmeLatAmX/Acme.X.Catalog', name: 'Acme.X.Catalog' },
    { id: 4, full_name: 'other/Acme.X.Catalog', name: 'Acme.X.Catalog' },
  ]

  it('matches with or without prefix, ignores case, dedupes and lists the rest', () => {
    const text = [
      'https://github.com/AcmeLatAm/EAcme.Gateway.PT',
      'AcmeLatAm/EAcme.Gateway.PT', // duplicate
      'acmelatam/EACME.MICROSERVICE.FE.CO.EVENTSGENERATOR',
      '',
      '# comentario',
      'AcmeLatAm/EAcme.Nope',
      'https://github.com/AcmeLatAm/EAcme.Nope', // same missing repo
      'AcmeLatAm/Otro: Líder: Alguien',
    ].join('\r\n')
    const res = matchRepoList(text, repos)
    expect(res.ids.sort()).toEqual([1, 2])
    expect(res.missing).toEqual(['AcmeLatAm/EAcme.Nope', 'AcmeLatAm/Otro'])
  })

  it('reads CSV: skips the header and finds the repo in any column', () => {
    const text = 'nombre;repositorio;líder\nGateway;AcmeLatAm/EAcme.Gateway.PT;Ana\n"Catálogo","https://github.com/AcmeLatAmX/Acme.X.Catalog"\n'
    const res = matchRepoList(text, repos)
    expect(res.ids.sort()).toEqual([1, 3])
    expect(res.missing).toEqual([])
    expect(matchRepoList('Gateway;AcmeLatAm/Falta;Ana', repos).missing).toEqual(['AcmeLatAm/Falta'])
  })

  it('a bare name selects every repo with that name', () => {
    expect(matchRepoList('Acme.X.Catalog', repos).ids.sort()).toEqual([3, 4])
  })
})
