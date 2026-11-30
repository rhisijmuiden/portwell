import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Lock } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from '../components/ui'
import { MfaStep } from '../components/TwoFactor'
import { api, type LoginStep } from '../lib/api'
import { AuthFrame } from './Login'

const inputCls =
  'h-10 w-full rounded-md border border-border bg-surface pr-3 pl-9 text-[13.5px] outline-none focus:border-primary focus:ring-4 focus:ring-[var(--pw-ring)]'

/** /invite/:token, where an invited local user picks a password. */
export function Invite({ token }: { token: string }) {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const info = useQuery({ queryKey: ['invite', token], queryFn: () => api.inviteInfo(token), retry: false })
  const [pw, setPw] = useState('')
  const [pw2, setPw2] = useState('')
  const [step, setStep] = useState<LoginStep | null>(null)
  const finish = () => {
    window.history.replaceState(null, '', '/')
    qc.invalidateQueries({ queryKey: ['session'] })
  }
  const accept = useMutation({
    mutationFn: () => api.acceptInvite(token, pw),
    onSuccess: (r) => (r.authenticated || !r.mfa ? finish() : setStep(r)),
  })
  if (step?.mfa && step.ticket) {
    return (
      <AuthFrame>
        <MfaStep ticket={step.ticket} mode={step.mfa} onDone={finish} onCancel={() => (window.location.href = '/')} />
      </AuthFrame>
    )
  }
  const mismatch = pw2 !== '' && pw !== pw2
  return (
    <AuthFrame>
      <div className="pw-animate-in rounded-xl border border-border bg-surface p-7 shadow-lg">
        {info.isLoading && <p className="text-muted">{t('common.loading')}</p>}
        {info.error && (
          <>
            <h1 className="text-xl font-semibold tracking-tight">{t('invite.invalidTitle')}</h1>
            <p className="mt-2 text-[13.5px] text-muted">{t('invite.invalid')}</p>
            <Button className="mt-5 w-full" onClick={() => (window.location.href = '/')}>{t('invite.toLogin')}</Button>
          </>
        )}
        {info.data && (
          <form
            onSubmit={(e) => {
              e.preventDefault()
              accept.mutate()
            }}
          >
            <h1 className="text-xl font-semibold tracking-tight">{t('invite.title', { name: info.data.displayName || info.data.username })}</h1>
            <p className="mt-1 text-[13.5px] text-muted">{t('invite.subtitle', { username: info.data.username })}</p>
            <label className="mt-6 block text-[13px] font-medium" htmlFor="pw">{t('invite.password')}</label>
            <div className="relative mt-1.5">
              <Lock className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-muted" aria-hidden />
              <input id="pw" type="password" autoComplete="new-password" autoFocus value={pw} onChange={(e) => setPw(e.target.value)} className={inputCls} />
            </div>
            <label className="mt-4 block text-[13px] font-medium" htmlFor="pw2">{t('invite.repeat')}</label>
            <div className="relative mt-1.5">
              <Lock className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-muted" aria-hidden />
              <input id="pw2" type="password" autoComplete="new-password" value={pw2} onChange={(e) => setPw2(e.target.value)} className={inputCls} />
            </div>
            <p className="mt-2 text-[12.5px] text-muted">{t('account.passwordRules')}</p>
            {mismatch && <p className="mt-2 text-[13px] text-danger">{t('invite.mismatch')}</p>}
            {accept.error && <p className="mt-3 rounded-md bg-danger-soft px-3 py-2 text-[13px] text-danger" role="alert">{(accept.error as Error).message}</p>}
            <Button type="submit" variant="primary" className="mt-5 h-10 w-full" loading={accept.isPending} disabled={!pw || pw !== pw2}>
              {t('invite.submit')}
            </Button>
          </form>
        )}
      </div>
    </AuthFrame>
  )
}
