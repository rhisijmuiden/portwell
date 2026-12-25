import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import clsx from 'clsx'
import { Check, Copy, KeyRound, ShieldAlert, Terminal, Unplug } from 'lucide-react'
import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router'
import { EmptyState, ErrorNote } from '../components/form'
import { MicrosoftSignIn, needsSignIn, useM365 } from '../components/M365'
import { Button, Card, PageHeader } from '../components/ui'
import { api } from '../lib/api'

const lifetime = 5 * 60_000

/** Local end time of a code; a wrong clock on this computer falls back to 5 minutes. */
function deadline(expiresAt: string): number {
  const left = new Date(expiresAt).getTime() - Date.now()
  return Date.now() + (left > 0 && left <= lifetime ? left : lifetime)
}

/** The page the SFTP prompt links to: shows a one-time code to type into the client. */
export function Connect() {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const m = useM365()
  const info = useQuery({ queryKey: ['connection-info'], queryFn: api.connectionInfo })
  const code = useMutation({
    mutationFn: async () => {
      const r = await api.sftpCode()
      return { code: r.code, until: deadline(r.expiresAt) }
    },
    onError: (e) => needsSignIn(e) && qc.invalidateQueries({ queryKey: ['m365'] }),
  })
  const s = m.data
  const signIn = s?.available && (s.status !== 'ok' || needsSignIn(code.error))
  const unavailable = !!m.error || (s && !s.available) || info.data?.sftp.enabled === false
  const loading = (!s && !m.error) || info.isLoading

  return (
    <div className="mx-auto max-w-xl">
      <PageHeader title={t('m365.connect.title')} description={t('m365.connect.desc')} />
      <Card>
        {loading ? (
          <div className="h-64 animate-pulse" />
        ) : unavailable ? (
          <EmptyState
            icon={<Unplug className="size-6" />}
            title={t('m365.connect.unavailable')}
            description={t('m365.connect.unavailableDesc')}
            action={<Link to="/account" className="text-[13.5px] font-medium text-primary hover:underline">{t('m365.connect.account')}</Link>}
          />
        ) : signIn ? (
          <EmptyState
            icon={<Terminal className="size-6" />}
            title={t(s.status === 'none' ? 'm365.statusNone' : 'm365.statusReauth')}
            description={t(s.status === 'none' ? 'm365.noneText' : 'm365.reauthText')}
            action={<MicrosoftSignIn returnTo="/connect" />}
          />
        ) : code.data ? (
          <Code key={code.data.code} {...code.data} username={info.data?.username ?? ''} onNew={() => code.mutate()} loading={code.isPending} />
        ) : (
          <EmptyState
            icon={<Terminal className="size-6" />}
            title={info.data?.username}
            description={t('m365.connect.intro')}
            action={<Button variant="primary" icon={<KeyRound className="size-4" />} loading={code.isPending} onClick={() => code.mutate()}>{t('m365.connect.get')}</Button>}
          />
        )}
        {!!code.error && !signIn && <div className="px-6 pb-5"><ErrorNote error={code.error} /></div>}
        {!loading && !unavailable && !signIn && (
          <div className="space-y-2 rounded-b-lg border-t border-border bg-surface-2/50 px-6 py-4 text-[12.5px] text-muted">
            <p className="flex items-start gap-2 font-medium text-fg"><ShieldAlert className="mt-0.5 size-4 shrink-0 text-warning" />{t('m365.connect.private')}</p>
            <p className="pl-6">{t('m365.connect.again')}</p>
          </div>
        )}
      </Card>
    </div>
  )
}

function Code({ code, until, username, onNew, loading }: { code: string; until: number; username: string; onNew: () => void; loading: boolean }) {
  const { t } = useTranslation()
  const [now, setNow] = useState(Date.now)
  const [copied, setCopied] = useState(false)
  const left = Math.max(0, Math.ceil((until - now) / 1000))
  const expired = left === 0
  useEffect(() => {
    if (expired) return
    const id = setInterval(() => setNow(Date.now()), 500)
    return () => clearInterval(id)
  }, [expired])
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(code)
      setCopied(true)
      setTimeout(() => setCopied(false), 1500)
    } catch {
      /* clipboard not available */
    }
  }
  return (
    <div className="px-6 py-10 text-center">
      <p className="text-[13.5px] text-muted">{t('m365.connect.enter', { username })}</p>
      <output className={clsx('mt-5 block font-mono text-[34px] leading-tight font-semibold tracking-[0.08em] select-all sm:text-[46px]', expired && 'text-muted line-through opacity-50 select-none')}>{code}</output>
      <div className="mx-auto mt-5 h-1 max-w-72 overflow-hidden rounded-full bg-surface-2" aria-hidden>
        <div className={clsx('h-full rounded-full transition-[width] duration-500 ease-linear', left < 60 ? 'bg-warning' : 'bg-primary')} style={{ width: `${Math.min(100, (left * 100_000) / lifetime)}%` }} />
      </div>
      <p className={clsx('mt-2.5 text-[13px] tabular-nums', expired ? 'text-danger' : 'text-muted')} role={expired ? 'alert' : undefined}>
        {expired ? t('m365.connect.expired') : t('m365.connect.left', { time: `${Math.floor(left / 60)}:${String(left % 60).padStart(2, '0')}` })}
      </p>
      <div className="mt-6 flex flex-wrap justify-center gap-2">
        {!expired && (
          <Button variant="primary" onClick={copy} icon={copied ? <Check className="size-4" /> : <Copy className="size-4" />}>
            {t(copied ? 'm365.connect.copied' : 'm365.connect.copy')}
          </Button>
        )}
        <Button variant={expired ? 'primary' : 'secondary'} loading={loading} onClick={onNew}>{t('m365.connect.getNew')}</Button>
      </div>
    </div>
  )
}
