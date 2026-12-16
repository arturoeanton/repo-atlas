import { Link, NavLink, useNavigate } from 'react-router-dom'
import { useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useMenu } from './useMenu'
import { useMe, post } from '../api/client'
import { initials, safeHttpUrl } from '../lib'
import { Icon } from './Icon'
import { useOpenAISettings } from './ai/AISettings'

/** Global header: brand, main nav (Repositorios · Mapas · Métricas), search and account. */
export function AppHeader({ workspace }: { workspace?: string }) {
  const me = useMe()
  const nav = useNavigate()
  const qc = useQueryClient()
  const { open: menu, setOpen: setMenu, ref: menuRef, button: menuBtn, onKeyDown: menuKeys } = useMenu()
  const [q, setQ] = useState('')
  const openAI = useOpenAISettings()
  const ws = workspace ?? localStorage.getItem('ra:lastWorkspace') ?? 'acme'
  const logout = async () => {
    await post('/api/auth/logout').catch(() => undefined)
    qc.clear()
    nav('/login')
  }
  return (
    <header className="app-header">
      <Link to="/repos" className="brand"><Icon name="logo" size={24} /><span>RepoAtlas</span></Link>
      <nav aria-label="Principal" className="main-nav">
        <NavLink to="/repos" end>Repositorios</NavLink>
        <NavLink to={`/w/${ws}/theory`} className={({ isActive }) => (isActive ? 'active' : '')}
          aria-current={location.pathname.startsWith('/w/') && !location.pathname.endsWith('/metrics') || location.pathname.startsWith('/r/') ? 'page' : undefined}>Mapas</NavLink>
        <NavLink to={`/w/${ws}/metrics`}>Métricas</NavLink>
      </nav>
      <div style={{ flex: '1 1 40px' }} />
      <form role="search" onSubmit={(e) => { e.preventDefault(); if (q.trim()) nav(`/repos?q=${encodeURIComponent(q.trim())}`) }}>
        <label className="search">
          <Icon name="search" />
          <span className="sr-only">Buscar</span>
          <input type="search" placeholder="Buscar repo, servicio, archivo…" value={q} onChange={(e) => setQ(e.target.value)} />
        </label>
      </form>
      <div ref={menuRef} style={{ position: 'relative' }} onKeyDown={menuKeys}>
        <button ref={menuBtn} type="button" className="avatar" aria-haspopup="menu" title={`Cuenta: ${me.data?.login ?? ''}`} aria-expanded={menu} onClick={() => setMenu(!menu)}>
          {safeHttpUrl(me.data?.avatar_url) ? <img src={safeHttpUrl(me.data?.avatar_url)} alt="" referrerPolicy="no-referrer" /> : <span aria-hidden="true">{initials(me.data?.name || me.data?.login || '?')}</span>}
          <span className="sr-only">Cuenta: {me.data?.login ?? ''}</span>
        </button>
        {menu && (
          <div className="card" role="menu" aria-label="Cuenta" style={{ position: 'absolute', right: 0, top: 44, minWidth: 200, padding: 8, zIndex: 20, boxShadow: '0 8px 24px rgba(14,17,22,.12)' }}>
            <div style={{ padding: '6px 10px', fontSize: 13 }}><strong>{me.data?.login}</strong><div className="muted">{me.data?.demo ? 'modo desarrollo' : me.data?.name}</div></div>
            <button type="button" role="menuitem" className="menu-item" onClick={() => { setMenu(false); openAI() }}><Icon name="sparkle" /> Configuración de IA</button>
            <button type="button" role="menuitem" className="btn btn-sm" style={{ width: '100%', marginTop: 6 }} onClick={logout}>Cerrar sesión</button>
          </div>
        )}
      </div>
    </header>
  )
}
