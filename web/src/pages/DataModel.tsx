import { useCallback, useEffect, useState } from 'react'
import { useParams } from 'react-router-dom'
import { useQueryClient } from '@tanstack/react-query'
import { ApiError, completeDataModel, useAIStatus, useDataModel, useWorkspace } from '../api/client'
import type { DataModel, WorkspaceInfo } from '../api/types'
import { CodeRef } from '../components/FileViewer'
import { WorkspaceLayout } from '../components/WorkspaceLayout'
import { Loading } from './theory/ui'
import { ERDiagram } from './datamodel/ERDiagram'
import { TableInspector } from './datamodel/TableInspector'
import { AllQueriesSection, KeyPatternsSection, SensitiveSection, TableQueries } from './datamodel/sections'
import { defaultTable, subtitleOf } from './datamodel/labels'
import './datamodel/datamodel.css'
import { QueryError } from '../components/Status'
import { useUrlParam } from '../components/useUrlParam'

export default function DataModelPage() {
  const { workspace = '' } = useParams()
  const ws = useWorkspace(workspace)
  const dm = useDataModel(workspace, ws.data?.result_id)
  // ?table=<id>: deep link to a table; the back button returns to the previous one.
  const [selected, setSelected] = useUrlParam('table')
  const onSelect = useCallback((id: string) => setSelected(id), [setSelected])
  return (
    <WorkspaceLayout
      title="Modelo de datos"
      subtitle={dm.data ? subtitleOf(dm.data) : undefined}
      exportView={{ view: 'data' }}
      agent={{ view: 'data', node: selected, onSelectNode: onSelect }}
    >
      {(info) => <DataBody key={info.result_id} ws={info} selected={selected} onSelect={onSelect} />}
    </WorkspaceLayout>
  )
}

function DataBody({ ws, selected, onSelect }: { ws: WorkspaceInfo & { result_id: number }; selected?: string; onSelect: (id: string) => void }) {
  const q = useDataModel(ws.slug, ws.result_id)
  if (q.isPending) return <Loading label="Cargando el modelo de datos…" />
  if (q.isError) {
    const e = q.error as Error
    return (
      e instanceof ApiError && e.status === 404
        ? <div className="error-box" role="alert">El servidor todavía no expone el modelo de datos de este workspace. Reanaliza cuando esté disponible.</div>
        : <QueryError error={e} onRetry={() => void q.refetch()} what="el modelo de datos" />
    )
  }
  const needsAI = !!q.data.coverage?.needs_ai && !q.data.ai
  if (!q.data.tables.length && q.data.key_patterns.length) {
    return (
      <>
        <KeyPatternsSection d={q.data} />
        <SensitiveSection d={q.data} onSelect={onSelect} />
      </>
    )
  }
  if (!q.data.tables.length) return <EmptyModel ws={ws} d={q.data} offerAI={needsAI} />
  return (
    <>
      {needsAI && <CoverageNotice ws={ws} d={q.data} />}
      <DataView d={q.data} selected={selected} onSelect={onSelect} />
    </>
  )
}

/** POST …/data-model/ai and refetch the (merged) model. */
function useCompleteWithAI(ws: WorkspaceInfo & { result_id: number }) {
  const status = useAIStatus()
  const qc = useQueryClient()
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const run = async () => {
    setBusy(true)
    setErr('')
    try {
      await completeDataModel(ws.slug)
      await qc.invalidateQueries({ queryKey: ['ws', ws.slug, ws.result_id, 'data-model'] })
    } catch (e) {
      setErr((e as Error).message)
    } finally {
      setBusy(false)
    }
  }
  return { enabled: !!status.data?.enabled, aiMessage: status.data?.message, busy, err, run }
}

function AIAction({ ws, label }: { ws: WorkspaceInfo & { result_id: number }; label: string }) {
  const { enabled, aiMessage, busy, err, run } = useCompleteWithAI(ws)
  return (
    <div className="er-notice-actions">
      <button type="button" className="btn btn-primary" disabled={!enabled || busy} onClick={run} title={enabled ? undefined : aiMessage}>
        {busy ? 'Consultando a la IA…' : label}
      </button>
      {busy && <span className="muted" role="status">Puede tardar hasta 3 min. Solo se envían los archivos de datos y cada resultado se verifica contra el código.</span>}
      {!enabled && !busy && <span className="muted">La IA está desactivada: no hay ningún proveedor disponible.</span>}
      {err && <span className="error-box" role="alert">No se pudo completar con IA: {err}</span>}
    </div>
  )
}

function CoverageNotice({ ws, d }: { ws: WorkspaceInfo & { result_id: number }; d: DataModel }) {
  const c = d.coverage!
  const parts = [
    c.gap_files > 0 && `${c.gap_files} ${c.gap_files === 1 ? 'archivo con señales de datos sin tablas' : 'archivos con señales de datos sin tablas'}`,
    c.query_only.length > 0 && `${c.query_only.length} ${c.query_only.length === 1 ? 'tabla vista solo en consultas, sin columnas' : 'tablas vistas solo en consultas, sin columnas'}`,
  ].filter(Boolean)
  return (
    <section className="card card-pad er-notice" aria-label="Cobertura del modelo de datos">
      <h2 className="card-title">El análisis determinista no cubre todo el modelo</h2>
      <p className="card-sub" style={{ margin: 0 }}>
        {parts.join(' y ')}. La IA puede completar el diagrama leyendo solo esos archivos; lo que agregue se marca «IA» y se verifica contra el código.
      </p>
      {c.gaps.length > 0 && (
        <ul aria-label="Archivos sin cubrir">
          {c.gaps.slice(0, 5).map((g) => (
            <li key={`${g.repo}/${g.path}`}>
              <CodeRef repo={g.repo} path={g.path} line={g.line} full /> <span className="muted">({g.signals.join(', ')})</span>
            </li>
          ))}
        </ul>
      )}
      <AIAction ws={ws} label="Completar con IA" />
    </section>
  )
}

function DataView({ d, selected, onSelect }: { d: DataModel; selected?: string; onSelect: (id: string) => void }) {
  useEffect(() => {
    if (!selected || !d.tables.some((t) => t.id === selected)) {
      const id = defaultTable(d)
      if (id) onSelect(id)
    }
  }, [d, selected, onSelect])
  // Selecting from the lists below brings the inspector into view.
  const selectAndShow = useCallback((id: string) => {
    onSelect(id)
    requestAnimationFrame(() => document.getElementById('er-inspector')?.scrollIntoView?.({ behavior: 'smooth', block: 'nearest' }))
  }, [onSelect])
  const table = d.tables.find((t) => t.id === selected)
  return (
    <>
      <div className="gv-split">
        <ERDiagram d={d} selected={selected} onSelect={onSelect} />
        {table && <TableInspector d={d} table={table} onSelect={onSelect} />}
      </div>
      {table && <TableQueries d={d} table={table} />}
      <KeyPatternsSection d={d} />
      <SensitiveSection d={d} onSelect={selectAndShow} />
      <AllQueriesSection d={d} onSelect={selectAndShow} />
    </>
  )
}

function EmptyModel({ ws, d, offerAI }: { ws: WorkspaceInfo & { result_id: number }; d: DataModel; offerAI: boolean }) {
  const gaps = d.coverage?.gaps ?? []
  return (
    <div className="card card-pad er-empty">
      <h2 className="card-title">No se encontró un modelo de datos</h2>
      <p className="card-sub" style={{ fontSize: 14, lineHeight: '20px', maxWidth: 760 }}>
        El análisis no halló definiciones de tablas, mapeos ORM ni consultas SQL en los repos de este workspace. RepoAtlas infiere el modelo a partir de:
      </p>
      <ul>
        <li>DDL en migraciones (<code>CREATE TABLE</code>, <code>ALTER TABLE</code>)</li>
        <li>Entidades JPA / Hibernate y EF Core</li>
        <li>Modelos GORM, Prisma, SQLAlchemy, TypeORM y Django</li>
        <li>Colecciones y claves NoSQL: MongoDB, Couchbase, Redis, DynamoDB y Elasticsearch</li>
        <li>SQL embebido en el código (JDBC, <code>database/sql</code>, consultas en texto)</li>
      </ul>
      {offerAI && (
        <>
          <p className="card-sub" style={{ fontSize: 14, lineHeight: '20px', maxWidth: 760, margin: 0 }}>
            Hay {d.coverage!.gap_files} {d.coverage!.gap_files === 1 ? 'archivo' : 'archivos'} con señales de datos que el análisis determinista no entendió
            {gaps.length > 0 && <> (por ejemplo <CodeRef repo={gaps[0]!.repo} path={gaps[0]!.path} line={gaps[0]!.line} />)</>}. La IA puede generar el diagrama a partir de ellos.
          </p>
          <AIAction ws={ws} label="Generar con IA" />
        </>
      )}
    </div>
  )
}
