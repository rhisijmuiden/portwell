import { useQuery } from '@tanstack/react-query'
import clsx from 'clsx'
import { Apple, Download, KeyRound, Monitor, Terminal } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router'
import { CopyField, Field, Input, Modal, Select } from '../components/form'
import { LinkedPassword } from '../components/M365'
import { api, fileUrl } from '../lib/api'

type OS = 'windows' | 'mac' | 'linux'

function detectOS(): OS {
  const ua = navigator.userAgent
  if (/Mac OS X|Macintosh/.test(ua) && !/iPhone|iPad/.test(ua)) return 'mac'
  if (/Linux|X11/.test(ua) && !/Android/.test(ua)) return 'linux'
  return 'windows'
}

const letters = 'PQRSTUVWXYZDEFGHIJKLMNO'.split('')

/** Map Portwell as a drive in Windows Explorer, or connect from macOS / Linux. */
export function DriveDialog({ open, onClose }: { open: boolean; onClose: () => void }) {
  const { t } = useTranslation()
  const info = useQuery({ queryKey: ['connection-info'], queryFn: api.connectionInfo, enabled: open })
  const [os, setOs] = useState<OS>(detectOS)
  const [letter, setLetter] = useState('P')
  const [label, setLabel] = useState('Portwell')
  const d = info.data
  const tabs: { key: OS; icon: typeof Monitor; label: string }[] = [
    { key: 'windows', icon: Monitor, label: 'Windows' },
    { key: 'mac', icon: Apple, label: 'macOS' },
    { key: 'linux', icon: Terminal, label: 'Linux' },
  ]
  const davs = d?.webdav.url.replace(/^https:/, 'davs:').replace(/^http:/, 'dav:') ?? ''
  const safeLabel = label.replace(/[^A-Za-z0-9 _.-]/g, '').slice(0, 32) || 'Portwell'
  return (
    <Modal open={open} onClose={onClose} title={t('drive.title')} description={t('drive.desc')} wide>
      {d && !d.webdav.enabled ? (
        <p className="rounded-md bg-warning-soft px-3 py-2 text-[13px] text-warning">{t('drive.webdavOff')}</p>
      ) : (
        <>
          <div className="mb-5 inline-flex rounded-lg border border-border bg-surface-2 p-1" role="tablist">
            {tabs.map((x) => (
              <button
                key={x.key}
                role="tab"
                aria-selected={os === x.key}
                onClick={() => setOs(x.key)}
                className={clsx('inline-flex h-8 items-center gap-2 rounded-md px-3 text-[13px] font-medium transition-colors', os === x.key ? 'bg-surface text-fg shadow-sm' : 'text-muted hover:text-fg')}
              >
                <x.icon className="size-4" />
                {x.label}
              </button>
            ))}
          </div>

          {d?.m365?.available ? (
            <LinkedPassword
              key={os}
              className="mb-5"
              name={t('m365.driveName', { os: tabs.find((x) => x.key === os)!.label })}
              protocols={os === 'linux' ? ['webdav', 'sftp'] : ['webdav']}
              username={d.username}
              returnTo="/account?drive=1"
            />
          ) : (
          <div className="mb-5 flex items-start gap-3 rounded-lg border border-border bg-surface-2/60 p-3 text-[13px]">
            <KeyRound className="mt-0.5 size-4 shrink-0 text-primary" />
            <div>
              <div className="font-medium">{t('drive.credentials', { username: d?.username ?? '' })}</div>
              <div className="text-muted">
                {d?.accountPasswordAllowed ? t('drive.passwordOrApp') : t('drive.appOnly')}{' '}
                <Link to="/account" onClick={onClose} className="font-medium text-primary hover:underline">{t('drive.makeAppPassword')}</Link>
              </div>
            </div>
          </div>
          )}

          {os === 'windows' && d && (
            <div className="space-y-5">
              <div className="grid gap-4 sm:grid-cols-[140px_1fr]">
                <Field label={t('drive.letter')}>
                  <Select value={letter} onChange={(e) => setLetter(e.target.value)}>
                    {letters.map((l) => <option key={l} value={l}>{l}:</option>)}
                  </Select>
                </Field>
                <Field label={t('drive.label')}>
                  <Input value={label} maxLength={32} onChange={(e) => setLabel(e.target.value)} />
                </Field>
              </div>
              <div className="rounded-xl border border-primary/30 bg-primary-soft/40 p-4">
                <div className="flex flex-wrap items-center gap-4">
                  <div className="min-w-0 flex-1">
                    <div className="text-[14px] font-semibold">{t('drive.scriptTitle', { letter })}</div>
                    <p className="mt-0.5 text-[12.5px] text-muted">{t('drive.scriptDesc')}</p>
                  </div>
                  <a href={fileUrl.driveScript(letter, safeLabel)} className="inline-flex h-9 items-center gap-2 rounded-md bg-primary px-4 text-sm font-medium text-primary-fg shadow-sm hover:bg-primary-hover">
                    <Download className="size-4" />{t('drive.download')}
                  </a>
                </div>
                <ol className="mt-3 list-decimal space-y-1 pl-5 text-[12.5px] text-muted">
                  {(t('drive.scriptSteps', { returnObjects: true, letter }) as string[]).map((s, i) => (d.m365?.available && i === 2 ? t('m365.scriptPaste', { letter }) : s)).map((s) => <li key={s}>{s}</li>)}
                </ol>
              </div>
              <details className="group rounded-lg border border-border">
                <summary className="cursor-pointer px-4 py-3 text-[13px] font-medium">{t('drive.manual')}</summary>
                <div className="space-y-3 border-t border-border px-4 py-3 text-[13px]">
                  <p className="text-muted">{t('drive.manualCmd')}</p>
                  <CopyField value={`net use ${letter}: "${d.webdav.url}" /user:"${d.username}" * /persistent:yes`} />
                  <p className="text-muted">{t('drive.manualExplorer')}</p>
                  <CopyField value={d.webdav.windowsPath || d.webdav.url} />
                  <p className="text-[12px] text-muted">{t('drive.httpNote')}</p>
                </div>
              </details>
            </div>
          )}

          {os === 'mac' && d && (
            <div className="space-y-3 text-[13px]">
              <ol className="list-decimal space-y-1.5 pl-5 text-muted">
                {(t('drive.macSteps', { returnObjects: true }) as string[]).map((s) => <li key={s}>{s}</li>)}
              </ol>
              <CopyField value={d.webdav.url} />
            </div>
          )}

          {os === 'linux' && d && (
            <div className="space-y-3 text-[13px]">
              <p className="text-muted">{t('drive.linuxFiles')}</p>
              <CopyField value={davs} />
              <p className="text-muted">{t('drive.linuxCli')}</p>
              <CopyField value={`sudo mount -t davfs ${d.webdav.url} /mnt/portwell -o uid=$(id -u),username=${d.username}`} />
              {d.sftp.enabled && (
                <>
                  <p className="text-muted">{t('drive.linuxSftp')}</p>
                  <CopyField value={`sftp://${d.username}@${d.host}:${d.sftp.port}/`} />
                </>
              )}
            </div>
          )}
        </>
      )}
    </Modal>
  )
}
