import { useCallback, useEffect, useRef, useState, type KeyboardEvent } from 'react'

/**
 * Menu button behaviour (WAI-ARIA menu button): the first item gets focus on open,
 * ↑/↓/Home/End move between items, Esc closes and returns focus to the button,
 * Tab or a click outside closes.
 */
export function useMenu() {
  const [open, setOpen] = useState(false)
  const ref = useRef<HTMLDivElement>(null)
  const button = useRef<HTMLButtonElement>(null)
  const items = () => Array.from(ref.current?.querySelectorAll<HTMLElement>('[role="menuitem"]') ?? [])
  useEffect(() => {
    if (!open) return
    items()[0]?.focus()
    const close = (e: MouseEvent) => { if (ref.current && !ref.current.contains(e.target as Node)) setOpen(false) }
    document.addEventListener('mousedown', close)
    return () => document.removeEventListener('mousedown', close)
  }, [open])
  const onKeyDown = useCallback((e: KeyboardEvent) => {
    if (!open) return
    if (e.key === 'Escape') { e.preventDefault(); setOpen(false); button.current?.focus(); return }
    if (e.key === 'Tab') { setOpen(false); return }
    const list = items()
    const i = list.indexOf(document.activeElement as HTMLElement)
    const go = (n: number) => { e.preventDefault(); list[(n + list.length) % list.length]?.focus() }
    if (e.key === 'ArrowDown') go(i + 1)
    else if (e.key === 'ArrowUp') go(i < 0 ? -1 : i - 1)
    else if (e.key === 'Home') go(0)
    else if (e.key === 'End') go(-1)
  }, [open])
  return { open, setOpen, ref, button, onKeyDown }
}
