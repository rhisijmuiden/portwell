import { useQuery } from '@tanstack/react-query'
import { Info } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { ChannelSwitch, UpdateBox, VersionFacts } from '../components/UpdatePanel'
import { Card, CardHeader, PageHeader } from '../components/ui'
import { api } from '../lib/api'

export function InfoPage() {
  const { t } = useTranslation()
  const info = useQuery({ queryKey: ['info'], queryFn: api.info })
  const session = useQuery({ queryKey: ['session'], queryFn: api.session })
  const admin = !!session.data?.admin
  return (
    <>
      <PageHeader title={t('info.title')} description={t('info.subtitle')} />
      {info.data && (
        <div className="grid gap-6 lg:grid-cols-5">
          <Card className="lg:col-span-2">
            <CardHeader title={t('info.version')} icon={<Info className="size-4" />} />
            <div className="p-5"><VersionFacts info={info.data} /></div>
          </Card>
          {admin && <div className="space-y-6 lg:col-span-3">
            <Card>
              <div className="p-5"><UpdateBox info={info.data} /></div>
            </Card>
            <Card>
              <div className="p-5"><ChannelSwitch info={info.data} /></div>
            </Card>
          </div>}
        </div>
      )}
    </>
  )
}
