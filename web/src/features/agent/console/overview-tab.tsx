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
import { useQuery } from '@tanstack/react-query'
import {
  Clock,
  RefreshCw,
  TrendingUp,
  Users,
  Wallet,
  WalletCards,
} from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { toIntlLocale } from '@/i18n/languages'
import { formatQuotaWithCurrency } from '@/lib/currency'
import { formatNumber } from '@/lib/format'

import { getAgentOverview } from '../api'
import { ReconcilePanel } from '../components/reconcile-panel'
import { AGENT_QUERY_KEYS } from '../constants'

export function AgentOverviewTab() {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)

  const overviewQuery = useQuery({
    queryKey: AGENT_QUERY_KEYS.overview,
    queryFn: getAgentOverview,
  })

  if (overviewQuery.isLoading) {
    return <LoadingState />
  }

  if (overviewQuery.isError || !overviewQuery.data) {
    return <ErrorState onRetry={() => void overviewQuery.refetch()} />
  }

  const data = overviewQuery.data

  return (
    <div className='space-y-4'>
      <div className='grid gap-4 sm:grid-cols-2 lg:grid-cols-5'>
        <Card>
          <CardHeader className='flex flex-row items-center justify-between pb-2'>
            <CardTitle className='text-muted-foreground text-xs font-medium'>
              {t('Agent Wallet Balance')}
            </CardTitle>
            <Wallet className='text-muted-foreground size-4' aria-hidden='true' />
          </CardHeader>
          <CardContent>
            <div className='text-xl font-bold tabular-nums'>
              {formatQuotaWithCurrency(data.agent_wallet_quota, { locale })}
            </div>
            <p className='text-muted-foreground mt-1 font-mono text-xs tabular-nums'>
              {formatNumber(data.agent_wallet_quota, locale)} {t('Quota')}
            </p>
          </CardContent>
        </Card>

        <Card>
          <CardHeader className='flex flex-row items-center justify-between pb-2'>
            <CardTitle className='text-muted-foreground text-xs font-medium'>
              {t('Customers Total Balance')}
            </CardTitle>
            <WalletCards
              className='text-muted-foreground size-4'
              aria-hidden='true'
            />
          </CardHeader>
          <CardContent>
            <div className='text-xl font-bold tabular-nums'>
              {formatQuotaWithCurrency(data.sub_users_wallet_quota, { locale })}
            </div>
            <p className='text-muted-foreground mt-1 font-mono text-xs tabular-nums'>
              {formatNumber(data.sub_users_wallet_quota, locale)} {t('Quota')}
            </p>
          </CardContent>
        </Card>

        <Card>
          <CardHeader className='flex flex-row items-center justify-between pb-2'>
            <CardTitle className='text-muted-foreground text-xs font-medium'>
              {t('Settled / Month Profit')}
            </CardTitle>
            <TrendingUp
              className='text-success size-4'
              aria-hidden='true'
            />
          </CardHeader>
          <CardContent>
            <div className='text-success text-xl font-bold tabular-nums'>
              {formatQuotaWithCurrency(data.settled_profit_quota, { locale })}
            </div>
            <p className='text-muted-foreground mt-1 text-xs tabular-nums'>
              {t('This month')}:{' '}
              {formatQuotaWithCurrency(data.month_profit_quota, { locale })} ·{' '}
              {t('Today')}:{' '}
              {formatQuotaWithCurrency(data.today_profit_quota, { locale })}
            </p>
          </CardContent>
        </Card>

        <Card>
          <CardHeader className='flex flex-row items-center justify-between pb-2'>
            <CardTitle className='text-muted-foreground text-xs font-medium'>
              {t('Pending Profit')}
            </CardTitle>
            <Clock className='text-warning size-4' aria-hidden='true' />
          </CardHeader>
          <CardContent>
            <div className='text-warning text-xl font-bold tabular-nums'>
              {formatQuotaWithCurrency(data.pending_profit_quota, { locale })}
            </div>
            <p className='text-muted-foreground mt-1 text-xs tabular-nums'>
              {t('Today retail')}:{' '}
              {formatQuotaWithCurrency(data.today_retail_quota, { locale })}
            </p>
          </CardContent>
        </Card>

        <Card>
          <CardHeader className='flex flex-row items-center justify-between pb-2'>
            <CardTitle className='text-muted-foreground text-xs font-medium'>
              {t('Active Customers')}
            </CardTitle>
            <Users className='text-muted-foreground size-4' aria-hidden='true' />
          </CardHeader>
          <CardContent>
            <div className='text-xl font-bold tabular-nums'>
              {formatNumber(data.active_sub_users, locale)}
              <span className='text-muted-foreground text-sm font-normal'>
                {' '}
                / {formatNumber(data.total_sub_users, locale)}
              </span>
            </div>
            <p className='text-muted-foreground mt-1 text-xs tabular-nums'>
              {t('Month retail')}:{' '}
              {formatQuotaWithCurrency(data.month_retail_quota, { locale })}
            </p>
          </CardContent>
        </Card>
      </div>

      <ReconcilePanel
        report={data.reconcile}
        actions={
          <Button
            type='button'
            size='sm'
            variant='outline'
            onClick={() => void overviewQuery.refetch()}
            disabled={overviewQuery.isFetching}
          >
            <RefreshCw
              className={
                overviewQuery.isFetching ? 'size-3.5 animate-spin' : 'size-3.5'
              }
              aria-hidden='true'
            />
            {t('Refresh')}
          </Button>
        }
      />
    </div>
  )
}
