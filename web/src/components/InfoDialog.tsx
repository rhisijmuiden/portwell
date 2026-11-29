import { useQuery } from '@tanstack/react-query'
import { X } from 'lucide-react'
import { useEffect, useRef } from 'react'
import { useTranslation } from 'react-i18next'
import { api } from '../lib/api'
import { LogoMark, Wordmark } from './Logo'
import { ChannelSwitch, UpdateBox, VersionFacts } from './UpdatePanel'

/** The Info button's dialog: version, update check/install and channel switch. */
export function InfoDialog({ open, onClose, admin = true }: { open: boolean; onClose: () => void; admin?: boolean }) {
  const { t } = useTranslation()
  const ref = useRef<HTMLDialogElement>(null)
  const info = useQuery({ queryKey: ['info'], queryFn: api.info, enabled: open })

  useEffect(() => {
    const d = ref.current
    if (!d) return
    if (open && !d.open) d.showModal()
    if (!open && d.open) d.close()
  }, [open])

  return (
    <dialog
      ref={ref}
      onClose={onClose}
      onClick={(e) => e.target === ref.current && onClose()}
      className="m-auto w-[min(640px,calc(100vw-24px))] rounded-xl border border-border bg-surface p-0 text-fg shadow-lg backdrop:bg-black/45 backdrop:backdrop-blur-[2px]"
      aria-labelledby="pw-info-title"
    >
      {open && (
        <div className="pw-animate-in">
          <div className="relative overflow-hidden border-b border-border bg-sidebar px-6 py-5 text-sidebar-strong">
            <div className="pointer-events-none absolute -top-16 -right-10 size-48 rounded-full bg-harbor-500/25 blur-3xl" aria-hidden />
            <div className="relative flex items-center gap-3">
              <LogoMark className="size-11" />
              <div>
                <h2 id="pw-info-title" className="sr-only">{t('info.title')}</h2>
                <Wordmark className="text-[22px]" />
                <div className="text-[12.5px] text-sidebar-fg">{t('app.tagline')}</div>
              </div>
              <button onClick={onClose} className="ml-auto rounded-md p-1.5 text-sidebar-fg hover:bg-white/10 hover:text-white" aria-label={t('common.close')}>
                <X className="size-5" />
              </button>
            </div>
          </div>
          <div className="max-h-[70vh] space-y-6 overflow-y-auto px-6 py-5">
            {info.isLoading && <p className="text-muted">{t('common.loading')}</p>}
            {info.error && <p className="text-danger">{(info.error as Error).message}</p>}
            {info.data && (
              <>
                <VersionFacts info={info.data} />
                {admin && (
                  <>
                    <div className="border-t border-border pt-5"><UpdateBox info={info.data} /></div>
                    <div className="border-t border-border pt-5"><ChannelSwitch info={info.data} /></div>
                  </>
                )}
              </>
            )}
          </div>
        </div>
      )}
    </dialog>
  )
}
