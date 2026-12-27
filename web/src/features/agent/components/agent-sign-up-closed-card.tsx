/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import { Headphones, Info } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { CopyButton } from '@/components/copy-button'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { useSystemConfigStore } from '@/stores/system-config-store'

import type { AgentSiteInfo } from '../types'

interface AgentSignUpClosedCardProps {
  agentSite: AgentSiteInfo
}

export function AgentSignUpClosedCard(props: AgentSignUpClosedCardProps) {
  const { t } = useTranslation()
  const systemName = useSystemConfigStore((s) => s.config.systemName)
  const brandName = props.agentSite.brand_name?.trim() || systemName
  const contactInfo = props.agentSite.contact_info?.trim() || ''

  return (
    <div className='space-y-4'>
      <Alert>
        <Info className='size-4' aria-hidden='true' />
        <AlertTitle>{t('Self-Registration Closed')}</AlertTitle>
        <AlertDescription>
          {t(
            'Self-registration is currently closed on this site. Please contact {{brand}} to open an account.',
            { brand: brandName }
          )}
        </AlertDescription>
      </Alert>

      <div className='bg-muted/40 flex flex-col gap-2 rounded-xl border p-4 sm:flex-row sm:items-center sm:justify-between'>
        <div className='min-w-0 space-y-1'>
          <p className='text-muted-foreground flex items-center gap-1.5 text-xs font-medium uppercase'>
            <Headphones className='size-3.5' aria-hidden='true' />
            {t('Contact Information')}
          </p>
          <p className='text-sm font-medium break-all'>
            {contactInfo ||
              t(
                'No contact information configured yet. Please reach out to {{brand}} directly.',
                { brand: brandName }
              )}
          </p>
        </div>
        {contactInfo && (
          <CopyButton
            value={contactInfo}
            variant='outline'
            size='sm'
            className='shrink-0'
            tooltip={t('Copy contact info')}
          >
            <span className='ml-1'>{t('Copy')}</span>
          </CopyButton>
        )}
      </div>
    </div>
  )
}
