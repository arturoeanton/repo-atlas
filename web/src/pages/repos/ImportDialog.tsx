import { useDialog } from '../../components/useDialog'

/** Result of importing a repo list: how many were selected and which entries matched nothing. */
export function ImportDialog({ file, found, missing, limit, onClose }: {
  file: string; found: number; missing: string[]; limit: number; onClose: () => void
}) {
  const dialog = useDialog<HTMLDivElement>(onClose)
  return (
    <div className="modal-backdrop" onClick={onClose}>
      <div ref={dialog} tabIndex={-1} className="modal repos-import" role="dialog" aria-modal="true" aria-labelledby="ri-title" onClick={(e) => e.stopPropagation()}>
        <div className="modal-head">
          <h2 id="ri-title">Importación terminada</h2>
        </div>
        <div className="repos-import-body">
          <p className="muted">{file}</p>
          <p><b>Encontrados: {found}</b> · <b>No encontrados: {missing.length}</b></p>
          {found > limit && (
            <p className="repos-import-warn" role="note">Un análisis admite hasta {limit} repositorios: quita {found - limit} de la selección antes de analizar.</p>
          )}
          {missing.length > 0 && (
            <>
              <p>No están en tu lista de repositorios (revisa el nombre, sincroniza o confirma que tu token tenga acceso):</p>
              <ul className="repos-import-missing" aria-label="No encontrados">
                {missing.map((m) => <li key={m}>{m}</li>)}
              </ul>
            </>
          )}
        </div>
        <div className="repos-import-foot">
          <button type="button" className="btn btn-primary" onClick={onClose}>Aceptar</button>
        </div>
      </div>
    </div>
  )
}
