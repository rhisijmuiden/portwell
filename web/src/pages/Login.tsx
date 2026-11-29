import { useMutation, useQueryClient } from '@tanstack/react-query'
import { KeyRound, Lock } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { LogoMark, Wordmark } from '../components/Logo'
import { Button } from '../components/ui'
import { languages } from '../i18n'
import { api } from '../lib/api'

export function Login() {
  const { t, i18n } = useTranslation()
  const qc = useQueryClient()
  const [token, setToken] = useState('')
  const login = useMutation({
    mutationFn: () => api.login(token.trim()),
    onSuccess: () => qc.invalidateQueries({ queryKey: ['session'] }),
  })
  return (
    <div className="relative grid min-h-full place-items-center overflow-hidden bg-sidebar px-4 py-10">
      <div className="pointer-events-none absolute -top-40 -left-32 size-[520px] rounded-full bg-harbor-500/20 blur-3xl" aria-hidden />
      <div className="pointer-events-none absolute -right-24 -bottom-48 size-[460px] rounded-full bg-[var(--pw-beacon-400)]/10 blur-3xl" aria-hidden />
      <div className="relative w-full max-w-[400px]">
        <div className="mb-8 flex items-center justify-center gap-3 text-white">
          <LogoMark className="size-11" />
          <Wordmark className="text-[28px]" />
        </div>
        <form
          className="pw-animate-in rounded-xl border border-border bg-surface p-7 shadow-lg"
          onSubmit={(e) => {
            e.preventDefault()
            login.mutate()
          }}
        >
          <h1 className="text-xl font-semibold tracking-tight">{t('login.title')}</h1>
          <p className="mt-1 text-[13.5px] text-muted">{t('login.subtitle')}</p>
          <label className="mt-6 block text-[13px] font-medium" htmlFor="token">{t('login.tokenLabel')}</label>
          <div className="relative mt-1.5">
            <KeyRound className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-muted" aria-hidden />
            <input
              id="token"
              type="password"
              autoComplete="current-password"
              autoFocus
              value={token}
              onChange={(e) => setToken(e.target.value)}
              className="h-10 w-full rounded-md border border-border bg-surface pr-3 pl-9 font-mono text-[13px] outline-none focus:border-primary focus:ring-4 focus:ring-[var(--pw-ring)]"
            />
          </div>
          <p className="mt-2 text-[12.5px] text-muted">{t('login.tokenHint')}</p>
          {login.error && <p className="mt-3 rounded-md bg-danger-soft px-3 py-2 text-[13px] text-danger" role="alert">{t('login.invalid')}</p>}
          <Button type="submit" variant="primary" className="mt-5 h-10 w-full" loading={login.isPending} disabled={!token.trim()} icon={<Lock className="size-4" />}>
            {t('login.submit')}
          </Button>
          <p className="mt-4 text-center text-[12.5px] text-muted">{t('login.m365Soon')}</p>
        </form>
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
