import { Check } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { Badge, Card, PageHeader } from '../components/ui'
import type { NavItem } from '../nav'

/** Menu pages that later phases fill in. */
export function Placeholder({ item }: { item: NavItem }) {
  const { t } = useTranslation()
  const base = `pages.${item.key}`
  const items = t(`${base}.items`, { returnObjects: true }) as string[]
  const phase = t(`${base}.phase`)
  return (
    <>
      <PageHeader title={t(`${base}.title`)} description={t(`${base}.desc`)} actions={<Badge tone="primary">{t('common.comingInPhase', { phase })}</Badge>} />
      <Card className="relative overflow-hidden">
        <div className="pointer-events-none absolute -top-24 -right-24 size-72 rounded-full bg-[var(--pw-harbor-400)]/10 blur-3xl" aria-hidden />
        <div className="relative flex flex-col items-center px-6 py-14 text-center">
          <div className="grid size-14 place-items-center rounded-xl bg-primary-soft text-primary-soft-fg ring-8 ring-[color-mix(in_srgb,var(--pw-primary-soft)_50%,transparent)]">
            <item.icon className="size-7" strokeWidth={1.6} />
          </div>
          <h2 className="mt-5 text-lg font-semibold">{t('common.planned')}</h2>
          <ul className="mt-4 space-y-2 text-left">
            {items.map((line) => (
              <li key={line} className="flex items-start gap-2.5 text-[13.5px]">
                <Check className="mt-0.5 size-4 shrink-0 text-primary" />
                <span>{line}</span>
              </li>
            ))}
          </ul>
        </div>
      </Card>
    </>
  )
}
