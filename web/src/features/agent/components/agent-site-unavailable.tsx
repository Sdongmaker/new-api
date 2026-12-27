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
import { GlobeLock } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { EmptyState } from '@/components/empty-state'
import { Button } from '@/components/ui/button'

export function AgentSiteUnavailablePage() {
  const { t } = useTranslation()

  return (
    <main className='bg-background text-foreground flex min-h-svh items-center justify-center px-4 py-12'>
      <EmptyState
        icon={GlobeLock}
        bordered
        className='w-full max-w-md rounded-xl p-8'
        title={t('Agent site is unavailable')}
        description={t(
          'This subdomain is not registered, has been suspended, or has been disabled by the administrator.'
        )}
        action={
          <Button
            type='button'
            variant='outline'
            size='sm'
            onClick={() => window.location.reload()}
          >
            {t('Retry')}
          </Button>
        }
      />
    </main>
  )
}
