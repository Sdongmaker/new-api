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
import {
  AlertTriangle,
  CheckCircle2,
  ChevronDown,
  ChevronUp,
  HelpCircle,
  Info,
} from 'lucide-react'
import { useCallback, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import {
  StaticDataTable,
  type StaticDataTableColumn,
} from '@/components/data-table'
import { StatusBadge } from '@/components/status-badge'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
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
import { formatNumber, formatTimestampToDate } from '@/lib/format'
import { cn } from '@/lib/utils'

import type { AgentReconcileReport } from '../types'

interface ReconcileRow {
  id: string
  section: 'inflow' | 'outflow' | 'check'
  side: string
  label: string
  description: string
  tooltip?: string
  quota: number
  emphasize?: boolean
}

interface ReconcilePanelProps {
  report: AgentReconcileReport
  title?: string
  actions?: React.ReactNode
}

export function ReconcilePanel(props: ReconcilePanelProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const report = props.report
  const isBalanced = report.balanced && report.diff === 0
  const [showTechnicalDetails, setShowTechnicalDetails] = useState(false)

  const rows = useMemo<ReconcileRow[]>(() => {
    const agentOnlineFunded = report.agent_online_funded ?? 0
    const subUsersOnlineTopUp = report.sub_users_online_topup ?? 0
    const lhsTotal =
      report.lhs_total ??
      report.platform_net_funded + agentOnlineFunded + subUsersOnlineTopUp
    return [
      {
        id: 'lhs1',
        section: 'inflow',
        side: 'LHS-1',
        label: t('Platform Net Funded'),
        description: t('Initial balance + platform funds - platform deductions'),
        quota: report.platform_net_funded,
      },
      {
        id: 'lhs2',
        section: 'inflow',
        side: 'LHS-2',
        label: t('Agent Online Self-Funding'),
        description: t('Direct online top-ups into the agent wallet'),
        quota: agentOnlineFunded,
      },
      {
        id: 'lhs3',
        section: 'inflow',
        side: 'LHS-3',
        label: t('Customers Online Top-Up'),
        description: t('Direct online top-ups by customers on the agent portal'),
        quota: subUsersOnlineTopUp,
      },
      {
        id: 'lhs_total',
        section: 'inflow',
        side: 'LHS',
        label: t('Funding Sources Total'),
        description: t('Total funds injected into your account and portal'),
        quota: lhsTotal,
        emphasize: true,
      },
      {
        id: 'rhs1',
        section: 'outflow',
        side: 'RHS-1',
        label: t('Agent Wallet Balance'),
        description: t('Current agent wallet quota including settled profit'),
        quota: report.agent_wallet_quota,
      },
      {
        id: 'rhs2',
        section: 'outflow',
        side: 'RHS-2',
        label: t('Sub-Users Total Wallet Balance'),
        description: t('Sum of remaining wallet balances across all customers'),
        quota: report.sub_users_wallet_quota,
      },
      {
        id: 'rhs3',
        section: 'outflow',
        side: 'RHS-3',
        label: t('Agent Self Net Consumed'),
        description: t('Agent direct API usage since agent activation'),
        quota: report.agent_self_net_consumed,
      },
      {
        id: 'rhs4',
        section: 'outflow',
        side: 'RHS-4',
        label: t('Customers Net Consumed (Wholesale)'),
        description: t('Total wholesale cost of pending and settled usage'),
        quota: report.sub_users_wholesale_consumed,
      },
      {
        id: 'rhs5',
        section: 'outflow',
        side: 'RHS-5',
        label: t('Pending Profit'),
        description: t('Unsettled spread profit awaiting periodic settlement'),
        tooltip: t(
          'Spread profit earned from customer usage that is waiting for automatic batch settlement into your wallet.'
        ),
        quota: report.pending_profit_quota,
      },
      {
        id: 'rhs_total',
        section: 'outflow',
        side: 'RHS',
        label: t('Fund Allocation Total'),
        description: t('Total remaining balances, API usage, and pending profit'),
        quota: report.rhs_total,
        emphasize: true,
      },
      {
        id: 'diff',
        section: 'check',
        side: 'DIFF',
        label: t('Account Balance Check Difference'),
        description: t('Zero confirms funding sources strictly equal allocation'),
        quota: report.diff,
        emphasize: true,
      },
    ]
  }, [report, t])

  const formatAmount = useCallback(
    (quota: number) =>
      formatQuotaWithCurrency(quota, {
        locale,
        digitsLarge: 4,
        digitsSmall: 6,
        abbreviate: false,
      }),
    [locale]
  )

  const columns = useMemo<StaticDataTableColumn<ReconcileRow>[]>(() => {
    const base: StaticDataTableColumn<ReconcileRow>[] = [
      {
        id: 'label',
        header: t('Accounting Item'),
        cell: (row) => (
          <div className='min-w-0'>
            <div
              className={cn(
                'flex items-center gap-1.5',
                row.emphasize ? 'font-semibold' : 'font-medium'
              )}
            >
              <span>{row.label}</span>
              {row.tooltip && (
                <Tooltip>
                  <TooltipTrigger
                    render={
                      <button
                        type='button'
                        className='text-muted-foreground hover:text-foreground inline-flex'
                        aria-label={row.tooltip}
                      />
                    }
                  >
                    <HelpCircle className='size-3.5' aria-hidden='true' />
                  </TooltipTrigger>
                  <TooltipContent>{row.tooltip}</TooltipContent>
                </Tooltip>
              )}
            </div>
            <div className='text-muted-foreground text-xs'>
              {row.description}
            </div>
          </div>
        ),
      },
      {
        id: 'currency',
        header: t('Amount'),
        className: 'text-right',
        cellClassName: 'text-right tabular-nums',
        cell: (row) => {
          let className: string | undefined
          if (row.id === 'diff' && row.quota !== 0) {
            className = 'text-destructive font-semibold'
          } else if (row.emphasize) {
            className = 'font-semibold'
          }
          return <span className={className}>{formatAmount(row.quota)}</span>
        },
      },
    ]

    if (showTechnicalDetails) {
      return [
        {
          id: 'side',
          header: t('Term'),
          className: 'w-20',
          cell: (row) => (
            <span className='font-mono text-xs font-semibold'>{row.side}</span>
          ),
        },
        ...base,
        {
          id: 'quota',
          header: t('Quota Units'),
          className: 'text-right',
          cellClassName: 'text-right font-mono text-xs tabular-nums',
          cell: (row) => formatNumber(row.quota, locale),
        },
      ]
    }
    return base
  }, [formatAmount, locale, showTechnicalDetails, t])

  const sectionGroups: {
    key: ReconcileRow['section']
    heading: string
    items: ReconcileRow[]
  }[] = useMemo(
    () => [
      {
        key: 'inflow',
        heading: t('Funding Sources (Total Inflow)'),
        items: rows.filter((r) => r.section === 'inflow'),
      },
      {
        key: 'outflow',
        heading: t('Fund Allocation (Balances & Usage)'),
        items: rows.filter((r) => r.section === 'outflow'),
      },
      {
        key: 'check',
        heading: t('Verification Result'),
        items: rows.filter((r) => r.section === 'check'),
      },
    ],
    [rows, t]
  )

  return (
    <TooltipProvider>
      <Card>
        <CardHeader className='flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between'>
          <div className='space-y-1'>
            <div className='flex flex-wrap items-center gap-2'>
              <CardTitle className='text-base'>
                {props.title ?? t('Account Balance Verification')}
              </CardTitle>
              {isBalanced ? (
                <StatusBadge
                  variant='success'
                  icon={CheckCircle2}
                  label={t('Accounts Balanced')}
                  copyable={false}
                />
              ) : (
                <StatusBadge
                  variant='danger'
                  icon={AlertTriangle}
                  label={t('Diff: {{diff}}', {
                    diff: formatNumber(report.diff, locale),
                  })}
                  copyable={false}
                />
              )}
            </div>
            <p className='text-muted-foreground text-xs'>
              {t(
                'Verifies that total funding sources strictly equal remaining balances, API usage, and pending profit.'
              )}
            </p>
          </div>
          <div className='flex shrink-0 flex-wrap items-center gap-2'>
            <Button
              type='button'
              size='sm'
              variant='ghost'
              onClick={() => setShowTechnicalDetails((prev) => !prev)}
            >
              {showTechnicalDetails ? (
                <ChevronUp className='size-3.5' aria-hidden='true' />
              ) : (
                <ChevronDown className='size-3.5' aria-hidden='true' />
              )}
              {t('Technical Details')}
            </Button>
            {props.actions}
          </div>
        </CardHeader>

        <CardContent className='space-y-4'>
          {!isBalanced && (
            <Alert variant='destructive'>
              <AlertTriangle className='size-4' aria-hidden='true' />
              <AlertTitle>{t('Non-zero reconciliation difference')}</AlertTitle>
              <AlertDescription>
                {t(
                  'If streaming requests are currently in flight (pre-consumed but not yet settled), a temporary difference may appear. Please refresh after in-flight requests complete.'
                )}
              </AlertDescription>
            </Alert>
          )}

          {report.batch_update_warning && (
            <Alert>
              <Info className='size-4' aria-hidden='true' />
              <AlertTitle>{t('Batch update mode is enabled')}</AlertTitle>
              <AlertDescription>
                {t(
                  'BATCH_UPDATE_ENABLED is active on the server; wallet snapshots may lag by up to 5 seconds.'
                )}
              </AlertDescription>
            </Alert>
          )}

          {/* Desktop table view */}
          <div className='hidden md:block'>
            <StaticDataTable
              columns={columns}
              data={rows}
              getRowKey={(row) => row.id}
              getRowClassName={(row) =>
                row.emphasize ? 'bg-muted/30' : undefined
              }
            />
          </div>

          {/* Mobile stacked card view (< md) so USD amounts are immediately visible without horizontal scrolling */}
          <div className='space-y-4 md:hidden'>
            {sectionGroups.map((group) => (
              <div key={group.key} className='space-y-2'>
                <div className='text-muted-foreground text-xs font-semibold'>
                  {group.heading}
                </div>
                <div className='divide-y rounded-lg border'>
                  {group.items.map((row) => (
                    <div
                      key={row.id}
                      className={cn(
                        'flex items-start justify-between gap-3 px-3 py-2.5',
                        row.emphasize && 'bg-muted/30'
                      )}
                    >
                      <div className='min-w-0 flex-1'>
                        <div className='flex flex-wrap items-center gap-1.5 text-sm'>
                          {showTechnicalDetails && (
                            <span className='bg-muted rounded px-1 py-0.5 font-mono text-[10px] font-semibold'>
                              {row.side}
                            </span>
                          )}
                          <span
                            className={
                              row.emphasize ? 'font-semibold' : 'font-medium'
                            }
                          >
                            {row.label}
                          </span>
                        </div>
                        <p className='text-muted-foreground mt-0.5 text-xs'>
                          {row.description}
                        </p>
                      </div>
                      <div className='shrink-0 text-right tabular-nums'>
                        <div
                          className={cn(
                            'text-sm font-semibold',
                            row.id === 'diff' &&
                              row.quota !== 0 &&
                              'text-destructive'
                          )}
                        >
                          {formatAmount(row.quota)}
                        </div>
                        {showTechnicalDetails && (
                          <div className='text-muted-foreground font-mono text-[11px]'>
                            {formatNumber(row.quota, locale)} {t('Quota')}
                          </div>
                        )}
                      </div>
                    </div>
                  ))}
                </div>
              </div>
            ))}
          </div>

          <div className='text-muted-foreground grid gap-2 rounded-lg border px-4 py-3 text-xs sm:grid-cols-4'>
            <div>
              <div>{t('Settled Profit')}</div>
              <div className='text-foreground mt-0.5 font-medium tabular-nums'>
                {formatQuotaWithCurrency(report.settled_profit_quota, { locale })}
              </div>
            </div>
            <div>
              <div className='flex items-center gap-1'>
                <span>{t('Reversed Profit')}</span>
                <Tooltip>
                  <TooltipTrigger
                    render={
                      <button
                        type='button'
                        className='text-muted-foreground hover:text-foreground inline-flex'
                        aria-label={t(
                          'Profit automatically reversed when a customer async task fails or is refunded.'
                        )}
                      />
                    }
                  >
                    <HelpCircle className='size-3.5' aria-hidden='true' />
                  </TooltipTrigger>
                  <TooltipContent>
                    {t(
                      'Profit automatically reversed when a customer async task fails or is refunded.'
                    )}
                  </TooltipContent>
                </Tooltip>
              </div>
              <div className='text-foreground mt-0.5 font-medium tabular-nums'>
                {formatQuotaWithCurrency(report.reversed_profit_quota, { locale })}
              </div>
            </div>
            <div>
              <div>{t('Customers Retail Consumed')}</div>
              <div className='text-foreground mt-0.5 font-medium tabular-nums'>
                {formatQuotaWithCurrency(report.sub_users_retail_consumed, {
                  locale,
                })}
              </div>
            </div>
            <div>
              <div>{t('Computed At')}</div>
              <div className='text-foreground mt-0.5 font-medium tabular-nums'>
                {formatTimestampToDate(report.computed_at)}
              </div>
            </div>
          </div>
        </CardContent>
      </Card>
    </TooltipProvider>
  )
}
