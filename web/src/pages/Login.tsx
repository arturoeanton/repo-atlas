import { useEffect, useState, type FormEvent } from 'react'
import { useNavigate, useSearchParams } from 'react-router-dom'
import { useQueryClient } from '@tanstack/react-query'
import { ApiError, post, useAuthConfig, useMe } from '../api/client'
import { Icon } from '../components/Icon'
import './login/login.css'

const ERRORS: Record<string, string> = {
  state: 'La sesión de GitHub expiró o no es válida. Vuelve a intentarlo.',
  oauth: 'GitHub no autorizó el acceso. Vuelve a intentarlo.',
  token: 'No pudimos validar tu cuenta de GitHub con ese token.',
  ticket: 'El enlace de inicio de sesión ya no es válido. Genera uno nuevo con la CLI.',
}

/** Only same-app paths: avoids open redirects through ?next=. */
function safeNext(next: string | null): string {
  if (!next || !next.startsWith('/') || next.startsWith('//') || next.startsWith('/login')) return '/repos'
  return next
}

const Check = () => (
  <svg aria-hidden="true" width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="#7C98F5" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round"><path d="m5 12 4.5 4.5L19 7" /></svg>
)

/** Decorative mini-map from the mock. */
const HeroArt = () => (
  <svg aria-hidden="true" className="login-art" width="100%" height="220" viewBox="0 0 440 220" fill="none">
    <g stroke="#3A4250" strokeWidth="1.5"><path d="M60 110H170M270 110h70M220 70V40h120M220 150v30h120" /></g>
    <g stroke="#5B7BF0" strokeWidth="1.5" strokeDasharray="4 4"><path d="M340 40v140" /></g>
    <rect x="10" y="90" width="100" height="40" rx="8" fill="#161B22" stroke="#3A4250" />
    <rect x="170" y="70" width="100" height="80" rx="10" fill="#161B22" stroke="#5B7BF0" strokeWidth="1.5" />
    <rect x="340" y="20" width="90" height="40" rx="8" fill="#161B22" stroke="#3A4250" />
    <rect x="340" y="90" width="90" height="40" rx="8" fill="#161B22" stroke="#3A4250" />
    <rect x="340" y="160" width="90" height="40" rx="8" fill="#161B22" stroke="#3A4250" />
    <circle cx="28" cy="110" r="5" fill="#C9930A" /><circle cx="188" cy="90" r="5" fill="#00A3CC" />
    <circle cx="356" cy="40" r="5" fill="#6E4BD8" /><circle cx="356" cy="110" r="5" fill="#D9822B" /><circle cx="356" cy="180" r="5" fill="#3572A5" />
    <rect x="40" y="106" width="56" height="8" rx="4" fill="#2A313C" /><rect x="200" y="86" width="56" height="8" rx="4" fill="#2A313C" />
    <rect x="188" y="106" width="64" height="6" rx="3" fill="#232A33" /><rect x="188" y="120" width="48" height="6" rx="3" fill="#232A33" />
    <rect x="368" y="36" width="48" height="8" rx="4" fill="#2A313C" /><rect x="368" y="106" width="48" height="8" rx="4" fill="#2A313C" /><rect x="368" y="176" width="48" height="8" rx="4" fill="#2A313C" />
  </svg>
)

const GitIcon = () => (
  <svg aria-hidden="true" width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
    <circle cx="6" cy="5" r="2.5" /><circle cx="6" cy="19" r="2.5" /><circle cx="18" cy="8" r="2.5" /><path d="M6 7.5v9M18 10.5c0 4-6 3-12 6" />
  </svg>
)

export default function LoginPage() {
  const [params] = useSearchParams()
  const next = safeNext(params.get('next'))
  const urlError = params.get('error')
  const cfg = useAuthConfig()
  const me = useMe()
  const qc = useQueryClient()
  const nav = useNavigate()
  const [token, setToken] = useState('')
  const [busy, setBusy] = useState<'token' | 'dev' | null>(null)
  const [error, setError] = useState<string | null>(urlError ? (ERRORS[urlError] ?? `No se pudo iniciar sesión (${urlError}).`) : null)

  // Already signed in: go straight to the destination.
  useEffect(() => { if (me.data) nav(next, { replace: true }) }, [me.data, next, nav])

  const finish = async () => {
    qc.removeQueries({ queryKey: ['repos'] })
    await qc.invalidateQueries({ queryKey: ['me'], refetchType: 'all' })
    nav(next, { replace: true })
  }

  const login = async (kind: 'token' | 'dev') => {
    setBusy(kind)
    setError(null)
    try {
      if (kind === 'token') await post('/api/auth/token', { token: token.trim() })
      else await post('/api/auth/dev')
      await finish()
    } catch (e) {
      setError(e instanceof ApiError ? e.message : 'No se pudo conectar con el servidor.')
    } finally {
      setBusy(null)
    }
  }

  const onToken = (e: FormEvent) => {
    e.preventDefault()
    if (!token.trim()) { setError('Pega el token que devuelve gh auth token.'); return }
    void login('token')
  }

  const c = cfg.data
  const oauthOff = c !== undefined && !c.oauth
  const showToken = c === undefined || c.token_login
  const showDev = !!c && (c.dev_token || c.demo)

  return (
    <div className="login">
      <section className="login-hero" aria-label="RepoAtlas">
        <div className="login-brand"><Icon name="logo" size={24} /><span>RepoAtlas</span></div>
        <div className="login-hero-copy">
          <h1>La arquitectura de tus repositorios, en minutos.</h1>
          <p>Conecta GitHub, elige repos públicos o privados y obtén mapas de topología, secuencia y estados, sin importar si están en Go, .NET, Java, Python o JS/TS.</p>
        </div>
        <HeroArt />
        <ul className="login-points">
          <li><Check /><span>Listado de todos tus repos y organizaciones, con lenguajes y tipo detectado.</span></li>
          <li><Check /><span>Diagramas generados desde el código: imports, clientes HTTP/gRPC, tópicos y manifiestos.</span></li>
          <li><Check /><span>Monorepos (Nx, Turborepo, go.work, Maven, .sln) desglosados por paquete.</span></li>
        </ul>
      </section>

      <main className="login-side">
        <div className="login-card">
          <div className="login-card-head">
            <h2>Iniciar sesión</h2>
            <p>Usa tu cuenta de GitHub. Solo pedimos lectura.</p>
          </div>

          {error && <div className="error-box" role="alert" style={{ fontSize: 13, lineHeight: '19px' }}>{error}</div>}

          {oauthOff ? (
            <>
              <button type="button" className="login-github" disabled aria-describedby="oauth-hint"><GitIcon /><span>Continuar con GitHub</span></button>
              <p id="oauth-hint" className="login-hint">El acceso con GitHub (OAuth) no está configurado en este servidor. Usa la CLI o pega un token.</p>
            </>
          ) : (
            <a className="login-github" href="/api/auth/github"><GitIcon /><span>Continuar con GitHub</span></a>
          )}

          <div className="login-divider"><span>o con GitHub CLI</span></div>

          <div className="login-cli">
            <div className="login-term">
              <svg aria-hidden="true" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="#7C98F5" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round"><path d="m5 7 5 5-5 5" /><path d="M12 18h7" /></svg>
              <code>gh auth token | repoatlas login</code>
            </div>
            {showToken && (
              <form onSubmit={onToken} style={{ display: 'contents' }}>
                <label htmlFor="tok">O pega el token de <code>gh auth token</code></label>
                <div className="login-token">
                  <input id="tok" type="password" autoComplete="off" spellCheck={false} placeholder="gho_••••••••••••" value={token} onChange={(e) => setToken(e.target.value)} />
                  <button type="submit" disabled={busy !== null}>{busy === 'token' ? 'Conectando…' : 'Conectar'}</button>
                </div>
              </form>
            )}
          </div>

          <div className="login-note">
            <svg aria-hidden="true" width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round"><rect x="5" y="11" width="14" height="9" rx="2" /><path d="M8 11V8a4 4 0 0 1 8 0v3" /></svg>
            <span>Permisos: <code>repo</code> (lectura) y <code>read:org</code>. El código se analiza en un entorno aislado y se descarta al terminar.</span>
          </div>

          {showDev && (
            <button type="button" className="login-dev" disabled={busy !== null} onClick={() => void login('dev')}
              title={c?.dev_token ? 'Usa el GITHUB_TOKEN configurado en el servidor' : 'Entra como usuario demo con datos de ejemplo'}>
              {busy === 'dev' ? 'Entrando…' : 'Entrar en modo desarrollo'}
            </button>
          )}
        </div>
      </main>
    </div>
  )
}
