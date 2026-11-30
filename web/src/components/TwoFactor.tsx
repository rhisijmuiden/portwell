import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Download, KeyRound, ShieldCheck, Smartphone } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { secApi, type TOTPKey } from '../lib/security'
import { ConfirmButton, CopyField, ErrorNote, Field, Input, Modal } from './form'
import { Badge, Button, Card, CardHeader } from './ui'

const codeCls =
  'h-11 w-full rounded-md border border-border bg-surface px-3 text-center font-mono text-[18px] tracking-[0.3em] outline-none focus:border-primary focus:ring-4 focus:ring-[var(--pw-ring)]'

/** Input for a 6-digit code (or a recovery code when allowRecovery). */
function CodeInput({ value, onChange, recovery, autoFocus = true }: { value: string; onChange: (v: string) => void; recovery?: boolean; autoFocus?: boolean }) {
  const { t } = useTranslation()
  return (
    <input
      aria-label={recovery ? t('mfa.recoveryCode') : t('mfa.code')}
      autoComplete="one-time-code"
      inputMode={recovery ? 'text' : 'numeric'}
      autoFocus={autoFocus}
      maxLength={recovery ? 14 : 7}
      placeholder={recovery ? 'xxxxx-xxxxx' : '000 000'}
      value={value}
      onChange={(e) => onChange(recovery ? e.target.value : e.target.value.replace(/[^0-9 ]/g, ''))}
      className={codeCls}
    />
  )
}

/** QR code plus the secret for manual entry. */
function QRBlock({ k }: { k: TOTPKey }) {
  const { t } = useTranslation()
  return (
    <div className="flex flex-col items-center gap-3">
      {k.qr && <img src={k.qr} alt={t('mfa.qrAlt')} className="size-44 rounded-lg border border-border bg-white p-2" />}
      <div className="w-full">
        <div className="mb-1 text-[12.5px] text-muted">{t('mfa.manual')}</div>
        <CopyField value={k.secret} label={t('mfa.secret')} />
      </div>
    </div>
  )
}

/** Shows new recovery codes once, with copy and download. */
export function RecoveryCodes({ codes }: { codes: string[] }) {
  const { t } = useTranslation()
  const text = codes.join('\n')
  const download = () => {
    const blob = new Blob([`Portwell recovery codes\n\n${text}\n`], { type: 'text/plain' })
    const a = document.createElement('a')
    a.href = URL.createObjectURL(blob)
    a.download = 'portwell-recovery-codes.txt'
    a.click()
    setTimeout(() => URL.revokeObjectURL(a.href), 1000)
  }
  return (
    <div>
      <p className="text-[13px] text-muted">{t('mfa.recoveryIntro')}</p>
      <ul className="mt-3 grid grid-cols-2 gap-1.5 rounded-md border border-border bg-surface-2 p-3 font-mono text-[13px]">
        {codes.map((c) => <li key={c} className="select-all">{c}</li>)}
      </ul>
      <div className="mt-3 flex gap-2">
        <Button size="sm" icon={<Download className="size-4" />} onClick={download}>{t('mfa.download')}</Button>
        <Button size="sm" onClick={() => navigator.clipboard?.writeText(text).catch(() => undefined)}>{t('common.copy')}</Button>
      </div>
    </div>
  )
}

/**
 * Second sign-in step on the login and invitation screens: enter a code
 * (verify) or set up the authenticator app first (enroll).
 */
export function MfaStep({ ticket, mode, onDone, onCancel }: { ticket: string; mode: 'verify' | 'enroll'; onDone: () => void; onCancel: () => void }) {
  const { t } = useTranslation()
  const [code, setCode] = useState('')
  const [useRecovery, setUseRecovery] = useState(false)
  const [codes, setCodes] = useState<string[] | null>(null)
  const setup = useQuery({ queryKey: ['mfa-login-setup', ticket], queryFn: () => secApi.mfaLoginSetup(ticket), enabled: mode === 'enroll', retry: false, staleTime: Infinity })
  const verify = useMutation({ mutationFn: () => secApi.mfaLogin(ticket, code), onSuccess: onDone })
  const enroll = useMutation({ mutationFn: () => secApi.mfaLoginEnroll(ticket, code), onSuccess: (r) => setCodes(r.recoveryCodes) })
  const m = mode === 'verify' ? verify : enroll
  const expired = (m.error as { code?: string } | null)?.code === 'mfa_expired' || (setup.error as { code?: string } | null)?.code === 'mfa_expired'

  if (codes) {
    return (
      <div className="pw-animate-in rounded-xl border border-border bg-surface p-7 shadow-lg">
        <h1 className="flex items-center gap-2 text-xl font-semibold tracking-tight"><ShieldCheck className="size-5 text-success" />{t('mfa.enabledTitle')}</h1>
        <div className="mt-4"><RecoveryCodes codes={codes} /></div>
        <Button variant="primary" className="mt-6 h-10 w-full" onClick={onDone}>{t('mfa.continue')}</Button>
      </div>
    )
  }
  return (
    <div className="pw-animate-in rounded-xl border border-border bg-surface p-7 shadow-lg">
      <h1 className="flex items-center gap-2 text-xl font-semibold tracking-tight">
        <Smartphone className="size-5 text-primary" />
        {mode === 'verify' ? t('mfa.verifyTitle') : t('mfa.enrollTitle')}
      </h1>
      <p className="mt-1 text-[13.5px] text-muted">{mode === 'verify' ? (useRecovery ? t('mfa.recoveryDesc') : t('mfa.verifyDesc')) : t('mfa.enrollDesc')}</p>
      {mode === 'enroll' && setup.data && <div className="mt-5"><QRBlock k={setup.data} /></div>}
      <form
        className="mt-5"
        onSubmit={(e) => {
          e.preventDefault()
          m.mutate()
        }}
      >
        <CodeInput value={code} onChange={setCode} recovery={useRecovery} />
        {m.error && !expired && <p className="mt-3 rounded-md bg-danger-soft px-3 py-2 text-[13px] text-danger" role="alert">{(m.error as { status?: number }).status === 429 ? t('login.locked') : t('mfa.wrongCode')}</p>}
        {expired && <p className="mt-3 rounded-md bg-danger-soft px-3 py-2 text-[13px] text-danger" role="alert">{t('mfa.expired')}</p>}
        <Button type="submit" variant="primary" className="mt-4 h-10 w-full" loading={m.isPending} disabled={code.replace(/\s/g, '').length < 6 || expired}>
          {mode === 'verify' ? t('mfa.verify') : t('mfa.activate')}
        </Button>
      </form>
      <div className="mt-4 flex justify-between text-[13px]">
        <button type="button" className="text-muted hover:text-fg" onClick={onCancel}>{t('mfa.back')}</button>
        {mode === 'verify' && (
          <button type="button" className="font-medium text-primary hover:underline" onClick={() => { setUseRecovery(!useRecovery); setCode('') }}>
            {useRecovery ? t('mfa.useApp') : t('mfa.useRecovery')}
          </button>
        )}
      </div>
    </div>
  )
}

/** Account page card: turn two-factor sign-in on or off. */
export function TwoFactorCard() {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const st = useQuery({ queryKey: ['my-mfa'], queryFn: secApi.myMFA })
  const [setupOpen, setSetupOpen] = useState(false)
  const [proof, setProof] = useState<null | 'disable' | 'codes'>(null)
  const [codes, setCodes] = useState<string[] | null>(null)
  const s = st.data
  if (!s || !s.available) return null
  const refresh = () => qc.invalidateQueries({ queryKey: ['my-mfa'] })
  return (
    <Card>
      <CardHeader
        icon={<ShieldCheck className="size-4" />}
        title={t('mfa.cardTitle')}
        description={t('mfa.cardDesc')}
        action={s.enabled ? <Badge tone="success">{t('mfa.on')}</Badge> : <Badge tone={s.required ? 'warning' : 'neutral'}>{t('mfa.off')}</Badge>}
      />
      <div className="space-y-3 p-5">
        {s.required && <p className="text-[13px] text-muted">{t('mfa.requiredNote')}</p>}
        {s.enabled ? (
          <>
            <p className="text-[13px]">{t('mfa.codesLeft', { count: s.recoveryCodesLeft })}</p>
            <div className="flex flex-wrap gap-2">
              <Button size="sm" icon={<KeyRound className="size-4" />} onClick={() => setProof('codes')}>{t('mfa.newCodes')}</Button>
              {!s.required && <Button size="sm" variant="ghost" className="hover:text-danger" onClick={() => setProof('disable')}>{t('mfa.disable')}</Button>}
            </div>
          </>
        ) : (
          <>
            <p className="text-[13px] text-muted">{t('mfa.offDesc')}</p>
            <Button size="sm" variant="primary" icon={<Smartphone className="size-4" />} onClick={() => setSetupOpen(true)}>{t('mfa.enable')}</Button>
          </>
        )}
      </div>
      {setupOpen && <SetupModal onClose={() => { setSetupOpen(false); refresh() }} />}
      {proof && (
        <ProofModal
          kind={proof}
          onClose={() => setProof(null)}
          onDone={(c) => {
            setProof(null)
            if (c) setCodes(c)
            refresh()
          }}
        />
      )}
      {codes && (
        <Modal open onClose={() => setCodes(null)} title={t('mfa.newCodesTitle')} footer={<Button variant="primary" onClick={() => setCodes(null)}>{t('mfa.saved')}</Button>}>
          <RecoveryCodes codes={codes} />
        </Modal>
      )}
    </Card>
  )
}

function SetupModal({ onClose }: { onClose: () => void }) {
  const { t } = useTranslation()
  const [code, setCode] = useState('')
  const [codes, setCodes] = useState<string[] | null>(null)
  const setup = useQuery({ queryKey: ['my-mfa-setup'], queryFn: secApi.myMFASetup, retry: false, staleTime: Infinity, gcTime: 0 })
  const enable = useMutation({ mutationFn: () => secApi.myMFAEnable(code), onSuccess: (r) => setCodes(r.recoveryCodes) })
  return (
    <Modal
      open
      onClose={onClose}
      title={codes ? t('mfa.enabledTitle') : t('mfa.setupTitle')}
      description={codes ? undefined : t('mfa.setupDesc')}
      footer={
        codes ? (
          <Button variant="primary" onClick={onClose}>{t('mfa.saved')}</Button>
        ) : (
          <>
            <Button onClick={onClose}>{t('common.cancel')}</Button>
            <Button variant="primary" loading={enable.isPending} disabled={code.replace(/\s/g, '').length < 6} onClick={() => enable.mutate()}>{t('mfa.activate')}</Button>
          </>
        )
      }
    >
      {codes ? (
        <RecoveryCodes codes={codes} />
      ) : (
        <div className="space-y-5">
          <ErrorNote error={setup.error} />
          {setup.data && <QRBlock k={setup.data} />}
          <Field label={t('mfa.enterCode')}>
            <CodeInput value={code} onChange={setCode} autoFocus={false} />
          </Field>
          {enable.error && <p className="rounded-md bg-danger-soft px-3 py-2 text-[13px] text-danger" role="alert">{t('mfa.wrongCode')}</p>}
        </div>
      )}
    </Modal>
  )
}

function ProofModal({ kind, onClose, onDone }: { kind: 'disable' | 'codes'; onClose: () => void; onDone: (codes?: string[]) => void }) {
  const { t } = useTranslation()
  const [code, setCode] = useState('')
  const m = useMutation({
    mutationFn: async (): Promise<string[] | undefined> => {
      if (kind === 'disable') {
        await secApi.myMFADisable(code)
        return undefined
      }
      return (await secApi.myRecoveryCodes(code)).recoveryCodes
    },
    onSuccess: (c) => onDone(c),
  })
  return (
    <Modal
      open
      onClose={onClose}
      title={kind === 'disable' ? t('mfa.disableTitle') : t('mfa.newCodesTitle')}
      description={t('mfa.proofDesc')}
      footer={
        <>
          <Button onClick={onClose}>{t('common.cancel')}</Button>
          <Button variant={kind === 'disable' ? 'danger' : 'primary'} loading={m.isPending} disabled={code.replace(/\s/g, '').length < 6} onClick={() => m.mutate()}>
            {kind === 'disable' ? t('mfa.disable') : t('mfa.newCodes')}
          </Button>
        </>
      }
    >
      <Input value={code} onChange={(e) => setCode(e.target.value)} placeholder="000000" autoComplete="one-time-code" className="font-mono" data-autofocus />
      {m.error && <p className="mt-3 rounded-md bg-danger-soft px-3 py-2 text-[13px] text-danger" role="alert">{(m.error as Error).message}</p>}
    </Modal>
  )
}

/** Admin: status and reset in the user dialog. */
export function UserTwoFactor({ userId, enabled, onReset }: { userId: string; enabled: boolean; onReset: () => void }) {
  const { t } = useTranslation()
  const reset = useMutation({ mutationFn: () => secApi.resetUserMFA(userId), onSuccess: onReset })
  return (
    <div className="flex items-center justify-between gap-4 rounded-md border border-border px-3 py-2.5">
      <div className="min-w-0">
        <div className="flex items-center gap-2 text-[13.5px] font-medium">
          {t('mfa.cardTitle')}
          {enabled ? <Badge tone="success">{t('mfa.on')}</Badge> : <Badge>{t('mfa.off')}</Badge>}
        </div>
        <p className="mt-0.5 text-[12.5px] text-muted">{enabled ? t('mfa.resetHint') : t('mfa.adminOffHint')}</p>
        <ErrorNote error={reset.error} />
      </div>
      {enabled && <ConfirmButton loading={reset.isPending} onConfirm={() => reset.mutate()} confirmLabel={t('mfa.resetConfirm')}>{t('mfa.reset')}</ConfirmButton>}
    </div>
  )
}
