import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import clsx from 'clsx'
import { KeyRound, Terminal } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router'
import { api, ApiError } from '../lib/api'
import { relativeTime } from '../lib/format'
import { MicrosoftLogo } from '../pages/Login'
import { CopyField, ErrorNote, Field } from './form'
import { Badge, Button, Card, CardHeader } from './ui'

export const useM365 = (enabled = true) => useQuery({ queryKey: ['m365'], queryFn: api.m365, enabled, retry: false })

/** The server lost the Microsoft sign-in since the page loaded. */
export const needsSignIn = (e: unknown) => e instanceof ApiError && e.code === 'm365_signin_required'

/** Goes to Microsoft and back to returnTo. */
export function MicrosoftSignIn({ returnTo }: { returnTo: string }) {
  const { t } = useTranslation()
  return (
    <a
      href={`/api/v1/auth/entra/login?return=${encodeURIComponent(returnTo)}`}
      className="inline-flex h-9 items-center justify-center gap-2.5 rounded-md border border-border bg-surface px-4 text-sm font-medium whitespace-nowrap shadow-sm transition-colors hover:border-border-strong hover:bg-surface-2"
    >
      <MicrosoftLogo className="size-4" />
      {t('m365.signIn')}
    </a>
  )
}

/** Creates a password that follows the Microsoft sign-in, in one click. */
export function LinkedPassword({ name, protocols, username, returnTo, hint, className }: { name: string; protocols: string[]; username: string; returnTo: string; hint?: string; className?: string }) {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const m = useM365()
  const create = useMutation({
    mutationFn: () => api.createLinkedPassword(name, protocols),
    onSuccess: () => qc.invalidateQueries({ queryKey: ['app-passwords'] }),
    onError: (e) => needsSignIn(e) && qc.invalidateQueries({ queryKey: ['m365'] }),
  })
  const s = m.data
  const r = create.data
  const box = clsx('rounded-lg border border-border bg-surface-2/60 p-4', className)
  if (m.error) return <div className={className}><ErrorNote error={m.error} /></div>
  if (!s) return <div className={clsx(box, 'h-[74px] animate-pulse')} />
  if (r) {
    return (
      <div className={clsx(box, 'space-y-3')} role="status">
        <p className="rounded-md bg-warning-soft px-3 py-2 text-[13px] text-warning">{t('m365.ready')}</p>
        <div className="grid gap-3 sm:grid-cols-2">
          <Field label={t('login.username')}><CopyField value={r.username} /></Field>
          <Field label={t('login.password')}><CopyField value={r.password} /></Field>
        </div>
      </div>
    )
  }
  const ok = s.status === 'ok' && !needsSignIn(create.error)
  return (
    <div className={clsx(box, 'space-y-3')}>
      <div className="flex flex-wrap items-center gap-x-4 gap-y-3">
        <div className="min-w-56 flex-1 text-[13px]">
          <div className="font-medium">{t('drive.credentials', { username })}</div>
          <p className="mt-0.5 text-muted">
            {ok ? (hint ?? t('m365.driveHint')) : t(s.status === 'none' ? 'm365.noneText' : 'm365.reauthText')}
            {!ok && s.strict && ` ${t('m365.strictText')}`}
          </p>
        </div>
        {ok ? (
          <Button variant="primary" icon={<KeyRound className="size-4" />} loading={create.isPending} onClick={() => create.mutate()}>{t('m365.create')}</Button>
        ) : (
          <MicrosoftSignIn returnTo={returnTo} />
        )}
      </div>
      {!needsSignIn(create.error) && <ErrorNote error={create.error} />}
    </div>
  )
}

/** Account page: state of the Microsoft sign-in for file protocols. */
export function M365Card() {
  const { t, i18n } = useTranslation()
  const m = useM365()
  const me = useQuery({ queryKey: ['me'], queryFn: api.me })
  const s = m.data
  if (!s?.available) return null
  const tone = { ok: 'success', none: 'neutral', reauth: 'warning' } as const
  const label = { ok: 'm365.statusOk', none: 'm365.statusNone', reauth: 'm365.statusReauth' } as const
  return (
    <Card>
      <CardHeader
        icon={<MicrosoftLogo className="size-4" />}
        title={t('m365.title')}
        description={t('m365.desc')}
        action={<Badge tone={tone[s.status]} className="mt-0.5 shrink-0 whitespace-nowrap">{t(label[s.status])}</Badge>}
      />
      <div className="space-y-4 p-5">
        <LinkedPassword name={t('m365.passwordName')} protocols={[]} username={me.data?.user?.username ?? ''} returnTo="/account" hint={t('m365.createHint')} />
        <div className="flex flex-wrap items-start justify-between gap-x-6 gap-y-2 text-[12.5px] text-muted">
          <p className="min-w-56 flex-1">
            {s.status === 'ok' && t('m365.okText')}
            {s.checkedAt && ` ${t('m365.checked', { time: relativeTime(s.checkedAt, i18n.language, t) })}`}
          </p>
          <Link to="/connect" className="inline-flex items-center gap-1.5 font-medium text-primary hover:underline">
            <Terminal className="size-3.5" />{t('m365.codeLink')}
          </Link>
        </div>
      </div>
    </Card>
  )
}
