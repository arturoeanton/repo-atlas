import { useCallback } from 'react'
import { useSearchParams } from 'react-router-dom'

/**
 * A selection kept in the URL (?key=value) so it can be linked and the back button works.
 * The first value (a default picked by the view) replaces the entry; later choices push one.
 */
export function useUrlParam(key: string): [string | undefined, (v: string | undefined) => void] {
  const [sp, setSp] = useSearchParams()
  const value = sp.get(key) ?? undefined
  const has = sp.has(key)
  const set = useCallback((v: string | undefined) => {
    if ((v ?? undefined) === (sp.get(key) ?? undefined)) return
    setSp((p) => {
      const n = new URLSearchParams(p)
      if (v) n.set(key, v)
      else n.delete(key)
      return n
    }, { replace: !has })
  }, [key, setSp, sp, has])
  return [value, set]
}
