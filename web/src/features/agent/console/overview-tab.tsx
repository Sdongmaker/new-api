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
import { useNavigate } from '@tanstack/react-router'
import {
  ArrowRight,
  Clock,
  HelpCircle,
  Network,
  Palette,
  RefreshCw,
  Rocket,
  Share2,
  Tag,
  TrendingUp,
  Users,
  Wallet,
  WalletCards,
  X,
} from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { CopyButton } from '@/components/copy-button'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import {
  Tooltip,
  TooltipContent,
  TooltipProvider,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { toIntlLocale } from '@/i18n/languages'
import { formatQuotaWithCurrency } from '@/lib/currency'
import { formatNumber } from '@/lib/format'
import { useAuthStore } from '@/stores/auth-store'

import { getAgentOverview } from '../api'
import { ReconcilePanel } from '../components/reconcile-panel'
import { AGENT_LEVEL, AGENT_QUERY_KEYS } from '../constants'
import { shouldRetryAgentReadQuery } from '../lib/helpers'

const QUICK_START_DISMISS_KEY = 'agent_console_quick_start_dismissed'

export function AgentOverviewTab() {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const navigate = useNavigate()
  const agentInfo = useAuthStore((s) => s.auth.user?.agent_info)
  const subdomainUrl = agentInfo?.subdomain_url
  const agentLevel = agentInfo?.level ?? AGENT_LEVEL.L1
  const [quickStartDismissed, setQuickStartDismissed] = useState(() => {
    try {
      return localStorage.getItem(QUICK_START_DISMISS_KEY) === '1'
    } catch {
      return false
    }
  })

  const overviewQuery = useQuery({
    queryKey: AGENT_QUERY_KEYS.overview,
    queryFn: getAgentOverview,
    retry: shouldRetryAgentReadQuery,
  })

  if (overviewQuery.isLoading) {
    return <LoadingState />
  }

  if (overviewQuery.isError || !overviewQuery.data) {
    return <ErrorState onRetry={() => void overviewQuery.refetch()} />
  }

  const data = overviewQuery.data
  const showQuickStart = data.total_sub_users === 0 && !quickStartDismissed
  const directSubAgentCount = data.direct_sub_agent_count ?? 0
  const showSubAgentsCard =
    agentLevel < AGENT_LEVEL.L3 &&
    (Boolean(agentInfo?.allow_create_sub_agent) || directSubAgentCount > 0)

  const handleDismissQuickStart = () => {
    setQuickStartDismissed(true)
    try {
      localStorage.setItem(QUICK_START_DISMISS_KEY, '1')
    } catch {
      // Ignore storage errors in restricted environments.
    }
  }

  return (
    <TooltipProvider>
      <div className='space-y-4'>
        {showQuickStart && (
          <Card className='border-primary/30 bg-primary/5'>
            <CardHeader className='flex flex-row items-start justify-between gap-3 pb-3'>
              <div className='space-y-1'>
                <CardTitle className='flex items-center gap-2 text-sm font-semibold'>
                  <Rocket className='text-primary size-4' aria-hidden='true' />
                  {t('Quick Start: Launch Your Reseller Store in 3 Steps')}
                </CardTitle>
                <p className='text-muted-foreground text-xs'>
                  {t(
                    'Follow these three steps to set your retail prices, customize your portal, and onboard your first customer.'
                  )}
                </p>
              </div>
              <Button
                type='button'
                size='icon'
                variant='ghost'
                className='size-7 shrink-0'
                aria-label={t('Dismiss quick start guide')}
                onClick={handleDismissQuickStart}
              >
                <X className='size-4' aria-hidden='true' />
              </Button>
            </CardHeader>
            <CardContent className='grid gap-3 md:grid-cols-3'>
              <div className='bg-background flex flex-col justify-between gap-3 rounded-lg border p-3'>
                <div className='space-y-1'>
                  <div className='flex items-center gap-1.5 text-xs font-semibold'>
                    <Tag className='text-primary size-3.5' aria-hidden='true' />
                    {t('1. Set Retail Pricing')}
                  </div>
                  <p className='text-muted-foreground text-xs'>
                    {t(
                      'Configure your retail markup or per-call fixed prices in Pricing Templates.'
                    )}
                  </p>
                </div>
                <Button
                  type='button'
                  size='sm'
                  variant='outline'
                  className='w-fit'
                  onClick={() =>
                    void navigate({
                      to: '/agent/$tab',
                      params: { tab: 'pricing' },
                    })
                  }
                >
                  {t('Go to Pricing Templates')}
                  <ArrowRight className='size-3.5' aria-hidden='true' />
                </Button>
              </div>

              <div className='bg-background flex flex-col justify-between gap-3 rounded-lg border p-3'>
                <div className='space-y-1'>
                  <div className='flex items-center gap-1.5 text-xs font-semibold'>
                    <Palette
                      className='text-primary size-3.5'
                      aria-hidden='true'
                    />
                    {t('2. Brand Your Portal')}
                  </div>
                  <p className='text-muted-foreground text-xs'>
                    {t(
                      'Set your brand name, logo, theme colors, and welcome announcement.'
                    )}
                  </p>
                </div>
                <Button
                  type='button'
                  size='sm'
                  variant='outline'
                  className='w-fit'
                  onClick={() =>
                    void navigate({
                      to: '/agent/$tab',
                      params: { tab: 'site-config' },
                    })
                  }
                >
                  {t('Customize Portal')}
                  <ArrowRight className='size-3.5' aria-hidden='true' />
                </Button>
              </div>

              <div className='bg-background flex flex-col justify-between gap-3 rounded-lg border p-3'>
                <div className='space-y-1'>
                  <div className='flex items-center gap-1.5 text-xs font-semibold'>
                    <Share2
                      className='text-primary size-3.5'
                      aria-hidden='true'
                    />
                    {t('3. Share Your Portal Link')}
                  </div>
                  <p className='text-muted-foreground text-xs'>
                    {t(
                      'Copy your dedicated domain link and send it to customers to sign up and start using the API.'
                    )}
                  </p>
                </div>
                {subdomainUrl ? (
                  <div className='flex items-center gap-1.5'>
                    <code className='bg-muted truncate rounded px-2 py-1 text-xs'>
                      {subdomainUrl}
                    </code>
                    <CopyButton
                      value={subdomainUrl}
                      variant='outline'
                      size='sm'
                      tooltip={t('Copy portal URL')}
                    />
                  </div>
                ) : (
                  <Button
                    type='button'
                    size='sm'
                    variant='outline'
                    className='w-fit'
                    onClick={() =>
                      void navigate({
                        to: '/agent/$tab',
                        params: { tab: 'sub-users' },
                      })
                    }
                  >
                    {t('Create First Customer')}
                    <ArrowRight className='size-3.5' aria-hidden='true' />
                  </Button>
                )}
              </div>
            </CardContent>
          </Card>
        )}

        <div
          className={
            showSubAgentsCard
              ? 'grid gap-4 sm:grid-cols-2 lg:grid-cols-3 xl:grid-cols-6'
              : 'grid gap-4 sm:grid-cols-2 lg:grid-cols-5'
          }
        >
          <Card>
            <CardHeader className='flex flex-row items-center justify-between pb-2'>
              <CardTitle className='text-muted-foreground text-xs font-medium'>
                {t('Agent Wallet Balance')}
              </CardTitle>
              <Wallet
                className='text-muted-foreground size-4'
                aria-hidden='true'
              />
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
                {formatQuotaWithCurrency(data.sub_users_wallet_quota, {
                  locale,
                })}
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
              <TrendingUp className='text-success size-4' aria-hidden='true' />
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
              <CardTitle className='text-muted-foreground flex items-center gap-1 text-xs font-medium'>
                <span>{t('Pending Profit')}</span>
                <Tooltip>
                  <TooltipTrigger
                    render={
                      <button
                        type='button'
                        className='text-muted-foreground hover:text-foreground inline-flex'
                        aria-label={t(
                          'Spread profit earned from customer usage that is waiting for automatic batch settlement into your wallet.'
                        )}
                      />
                    }
                  >
                    <HelpCircle className='size-3.5' aria-hidden='true' />
                  </TooltipTrigger>
                  <TooltipContent>
                    {t(
                      'Spread profit earned from customer usage that is waiting for automatic batch settlement into your wallet.'
                    )}
                  </TooltipContent>
                </Tooltip>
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
              <Users
                className='text-muted-foreground size-4'
                aria-hidden='true'
              />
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

          {showSubAgentsCard && (
            <Card>
              <CardHeader className='flex flex-row items-center justify-between pb-2'>
                <CardTitle className='text-muted-foreground text-xs font-medium'>
                  {t('Direct Sub-Agents')}
                </CardTitle>
                <Network
                  className='text-muted-foreground size-4'
                  aria-hidden='true'
                />
              </CardHeader>
              <CardContent>
                <div className='text-xl font-bold tabular-nums'>
                  {formatNumber(directSubAgentCount, locale)}
                  {agentInfo?.allow_create_sub_agent &&
                    (agentInfo.max_sub_agents ?? 0) > 0 && (
                      <span className='text-muted-foreground text-sm font-normal'>
                        {' '}
                        / {formatNumber(agentInfo.max_sub_agents ?? 0, locale)}
                      </span>
                    )}
                </div>
                <p className='text-muted-foreground mt-1 text-xs tabular-nums'>
                  {t('Net transferred')}:{' '}
                  {formatQuotaWithCurrency(
                    data.net_transferred_to_sub_agents ?? 0,
                    { locale }
                  )}
                </p>
              </CardContent>
            </Card>
          )}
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
    </TooltipProvider>
  )
}
