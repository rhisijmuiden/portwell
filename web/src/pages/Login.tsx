import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { ChevronDown, KeyRound, Lock, User } from 'lucide-react'
import { useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { LogoMark, Wordmark } from '../components/Logo'
import { Button } from '../components/ui'
import { languages } from '../i18n'
import { MfaStep } from '../components/TwoFactor'
import { api, ApiError, type LoginStep } from '../lib/api'

export function MicrosoftLogo({ className }: { className?: string }) {
  return (
    <svg viewBox="0 0 21 21" className={className} aria-hidden>
      <rect x="1" y="1" width="9" height="9" fill="#f25022" />
      <rect x="11" y="1" width="9" height="9" fill="#7fba00" />
      <rect x="1" y="11" width="9" height="9" fill="#00a4ef" />
      <rect x="11" y="11" width="9" height="9" fill="#ffb900" />
    </svg>
  )
}

const inputCls =
  'h-10 w-full rounded-md border border-border bg-surface pr-3 pl-9 text-[13.5px] outline-none focus:border-primary focus:ring-4 focus:ring-[var(--pw-ring)]'

/** Shared frame for the sign-in and invitation screens. */
export function AuthFrame({ children }: { children: ReactNode }) {
  const { i18n } = useTranslation()
  return (
    <div className="relative grid min-h-full place-items-center overflow-hidden bg-sidebar px-4 py-10">
      <div className="pointer-events-none absolute -top-40 -left-32 size-[520px] rounded-full bg-harbor-500/20 blur-3xl" aria-hidden />
      <div className="pointer-events-none absolute -right-24 -bottom-48 size-[460px] rounded-full bg-[var(--pw-beacon-400)]/10 blur-3xl" aria-hidden />
      <div className="relative w-full max-w-[400px]">
        <div className="mb-8 flex items-center justify-center gap-3 text-white">
          <LogoMark className="size-11" />
          <Wordmark className="text-[28px]" />
        </div>
        {children}
        <div className="mt-5 flex justify-center gap-1">
          {languages.map((l) => (
            <button
              key={l.code}
              onClick={() => i18n.changeLanguage(l.code)}
              className={`rounded-md px-2.5 py-1 text-[12.5px] ${i18n.resolvedLanguage === l.code ? 'bg-white/10 text-white' : 'text-sidebar-fg hover:text-white'}`}
            >
              {l.label}
            </button>
          ))}
        </div>
      </div>
    </div>
  )
}

/** The current path and query, without the parameters of a failed sign-in. */
function returnPath(): string {
  const q = new URLSearchParams(window.location.search)
  q.delete('signin_error')
  q.delete('message')
  const s = q.toString()
  return window.location.pathname + (s ? `?${s}` : '')
}

export function signInError(t: (k: string) => string): string | null {
  const q = new URLSearchParams(window.location.search)
  const code = q.get('signin_error')
  if (!code) return null
  const known = ['mfa_required', 'not_provisioned', 'entra_state', 'entra_denied', 'entra_unavailable']
  if (known.includes(code)) return t(`login.errors.${code}`)
  return q.get('message') || t('login.errors.entra_failed')
}

export function Login() {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const methods = useQuery({ queryKey: ['auth-methods'], queryFn: api.methods })
  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const [token, setToken] = useState('')
  const [showToken, setShowToken] = useState(false)
  const [entraError] = useState(() => signInError(t))
  const done = () => {
    if (window.location.search) window.history.replaceState(null, '', returnPath())
    qc.invalidateQueries({ queryKey: ['session'] })
  }
  const [step, setStep] = useState<LoginStep | null>(null)
  const pwLogin = useMutation({
    mutationFn: () => api.passwordLogin(username.trim(), password),
    onSuccess: (r) => (r.authenticated ? done() : setStep(r)),
  })
  const tokenLogin = useMutation({ mutationFn: () => api.login(token.trim()), onSuccess: done })
  const m = methods.data
  const noAccounts = m && !m.entra && m.token
  const tokenOpen = showToken || !!noAccounts

  const pwError =
    pwLogin.error instanceof ApiError && pwLogin.error.status === 429
      ? t('login.locked')
      : pwLogin.error instanceof ApiError && pwLogin.error.code === 'ip_denied'
        ? pwLogin.error.message
        : pwLogin.error
          ? t('login.invalidPassword')
          : null

  if (step?.mfa && step.ticket) {
    return (
      <AuthFrame>
        <MfaStep
          ticket={step.ticket}
          mode={step.mfa}
          onDone={done}
          onCancel={() => {
            setStep(null)
            setPassword('')
            pwLogin.reset()
          }}
        />
      </AuthFrame>
    )
  }

  return (
    <AuthFrame>
      <div className="pw-animate-in rounded-xl border border-border bg-surface p-7 shadow-lg">
        <h1 className="text-xl font-semibold tracking-tight">{t('login.title')}</h1>
        <p className="mt-1 text-[13.5px] text-muted">{t('login.subtitle')}</p>
        {entraError && <p className="mt-4 rounded-md bg-danger-soft px-3 py-2 text-[13px] text-danger" role="alert">{entraError}</p>}

        {m?.entra && (
          <>
            <a
              href={`/api/v1/auth/entra/login?return=${encodeURIComponent(returnPath())}`}
              className="mt-6 flex h-10 w-full items-center justify-center gap-2.5 rounded-md border border-border bg-surface text-[14px] font-medium shadow-sm transition-colors hover:border-border-strong hover:bg-surface-2"
            >
              <MicrosoftLogo className="size-[18px]" />
              {t('login.microsoft')}
            </a>
            <div className="my-5 flex items-center gap-3 text-[12px] text-muted">
              <span className="h-px flex-1 bg-border" />
              {t('login.or')}
              <span className="h-px flex-1 bg-border" />
            </div>
          </>
        )}

        <form
          className={m?.entra ? '' : 'mt-6'}
          onSubmit={(e) => {
            e.preventDefault()
            pwLogin.mutate()
          }}
        >
          <label className="block text-[13px] font-medium" htmlFor="username">{t('login.username')}</label>
          <div className="relative mt-1.5">
            <User className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-muted" aria-hidden />
            <input id="username" autoComplete="username" autoFocus={!m?.entra} value={username} onChange={(e) => setUsername(e.target.value)} className={inputCls} />
          </div>
          <label className="mt-4 block text-[13px] font-medium" htmlFor="password">{t('login.password')}</label>
          <div className="relative mt-1.5">
            <Lock className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-muted" aria-hidden />
            <input id="password" type="password" autoComplete="current-password" value={password} onChange={(e) => setPassword(e.target.value)} className={inputCls} />
          </div>
          {pwError && <p className="mt-3 rounded-md bg-danger-soft px-3 py-2 text-[13px] text-danger" role="alert">{pwError}</p>}
          <Button type="submit" variant="primary" className="mt-5 h-10 w-full" loading={pwLogin.isPending} disabled={!username.trim() || !password}>
            {t('login.submit')}
          </Button>
        </form>

        {m?.token && (
          <div className="mt-5 border-t border-border pt-4">
            <button type="button" onClick={() => setShowToken(!showToken)} className="flex w-full items-center justify-between text-[13px] font-medium text-muted hover:text-fg">
              {t('login.useToken')}
              <ChevronDown className={`size-4 transition-transform ${tokenOpen ? 'rotate-180' : ''}`} />
            </button>
            {tokenOpen && (
              <form
                className="mt-3"
                onSubmit={(e) => {
                  e.preventDefault()
                  tokenLogin.mutate()
                }}
              >
                <div className="relative">
                  <KeyRound className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-muted" aria-hidden />
                  <input
                    aria-label={t('login.tokenLabel')}
                    placeholder={t('login.tokenLabel')}
                    type="password"
                    autoComplete="off"
                    value={token}
                    onChange={(e) => setToken(e.target.value)}
                    className={`${inputCls} font-mono text-[13px]`}
                  />
                </div>
                <p className="mt-2 text-[12.5px] text-muted">{t('login.tokenHint')}</p>
                {tokenLogin.error && <p className="mt-3 rounded-md bg-danger-soft px-3 py-2 text-[13px] text-danger" role="alert">{t('login.invalid')}</p>}
                <Button type="submit" className="mt-3 h-10 w-full" loading={tokenLogin.isPending} disabled={!token.trim()} icon={<KeyRound className="size-4" />}>
                  {t('login.submitToken')}
                </Button>
              </form>
            )}
          </div>
        )}
      </div>
    </AuthFrame>
  )
}
