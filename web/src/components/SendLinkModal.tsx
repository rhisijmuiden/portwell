import { useMutation, useQuery } from '@tanstack/react-query'
import { Mail, Send } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { mailApi, type ShareLink } from '../lib/api'
import { ErrorNote, Field, Input, Modal, Select, Textarea } from './form'
import { Button } from './ui'

/** Mail a sharing link to one or more people. */
export function SendLinkModal({ link, onClose }: { link: ShareLink; onClose: () => void }) {
  const { t, i18n } = useTranslation()
  const [to, setTo] = useState('')
  const [msg, setMsg] = useState('')
  const [lang, setLang] = useState(i18n.language.startsWith('nl') ? 'nl' : 'en')
  const send = useMutation({ mutationFn: () => mailApi.sendLink(link.id, [to], msg, lang) })
  return (
    <Modal
      open
      onClose={onClose}
      title={t('sendLink.title', { name: link.name })}
      description={t('sendLink.desc')}
      footer={
        send.isSuccess ? (
          <Button onClick={onClose}>{t('common.close')}</Button>
        ) : (
          <>
            <Button onClick={onClose}>{t('common.cancel')}</Button>
            <Button variant="primary" icon={<Send className="size-4" />} loading={send.isPending} disabled={!to.includes('@')} onClick={() => send.mutate()}>{t('sendLink.send')}</Button>
          </>
        )
      }
    >
      {send.isSuccess ? (
        <p className="rounded-md bg-success-soft px-3 py-2 text-[13px] text-success">{t('sendLink.sent', { count: send.data.sent })}</p>
      ) : (
        <div className="space-y-4">
          <Field label={t('sendLink.to')} hint={t('sendLink.toHint')}>
            <Input value={to} onChange={(e) => setTo(e.target.value)} placeholder="name@example.com, …" autoFocus />
          </Field>
          <Field label={t('sendLink.message')} hint={t('storage.field.optional')}>
            <Textarea value={msg} onChange={(e) => setMsg(e.target.value)} maxLength={2000} />
          </Field>
          <Field label={t('sendLink.language')}>
            <Select value={lang} onChange={(e) => setLang(e.target.value)}><option value="en">English</option><option value="nl">Nederlands</option></Select>
          </Field>
          {link.hasPassword && <p className="rounded-md bg-info-soft px-3 py-2 text-[12.5px] text-info">{t('sendLink.passwordNote')}</p>}
          <ErrorNote error={send.error} />
        </div>
      )}
    </Modal>
  )
}

/** Button that opens SendLinkModal when mail is configured. */
export function SendLinkButton({ link, size = 'sm' }: { link: ShareLink; size?: 'sm' | 'md' }) {
  const { t } = useTranslation()
  const status = useQuery({ queryKey: ['mail-status'], queryFn: mailApi.status, staleTime: 60_000 })
  const [open, setOpen] = useState(false)
  if (!status.data?.enabled || !link.url || link.expired) return null
  return (
    <>
      <Button size={size} variant="ghost" icon={<Mail className="size-4" />} onClick={() => setOpen(true)} title={t('sendLink.button')}>
        <span className="sr-only sm:not-sr-only">{t('sendLink.button')}</span>
      </Button>
      {open && <SendLinkModal link={link} onClose={() => setOpen(false)} />}
    </>
  )
}
