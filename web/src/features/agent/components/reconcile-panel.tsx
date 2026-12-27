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
import { AlertTriangle, CheckCircle2, Info } from 'lucide-react'
import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import {
  StaticDataTable,
  type StaticDataTableColumn,
} from '@/components/data-table'
import { StatusBadge } from '@/components/status-badge'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { toIntlLocale } from '@/i18n/languages'
import { formatQuotaWithCurrency } from '@/lib/currency'
import { formatNumber, formatTimestampToDate } from '@/lib/format'

import type { AgentReconcileReport } from '../types'

interface ReconcileRow {
  id: string
  side: string
  label: string
  description: string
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

  const rows = useMemo<ReconcileRow[]>(() => {
    const agentOnlineFunded = report.agent_online_funded ?? 0
    const subUsersOnlineTopUp = report.sub_users_online_topup ?? 0
    const lhsTotal =
      report.lhs_total ??
      report.platform_net_funded + agentOnlineFunded + subUsersOnlineTopUp
    return [
      {
        id: 'lhs1',
        side: 'LHS-1',
        label: t('Platform Net Funded'),
        description: t('Initial balance + platform funds - platform deductions'),
        quota: report.platform_net_funded,
      },
      {
        id: 'lhs2',
        side: 'LHS-2',
        label: t('Agent Online Self-Funding'),
        description: t('Direct online top-ups into the agent wallet'),
        quota: agentOnlineFunded,
      },
      {
        id: 'lhs3',
        side: 'LHS-3',
        label: t('Customers Online Top-Up'),
        description: t('Direct online top-ups by customers on the agent portal'),
        quota: subUsersOnlineTopUp,
      },
      {
        id: 'lhs_total',
        side: 'LHS',
        label: t('LHS Sum (LHS-1 to LHS-3)'),
        description: t('Total funds injected into this agent domain'),
        quota: lhsTotal,
        emphasize: true,
      },
      {
        id: 'rhs1',
        side: 'RHS-1',
        label: t('Agent Wallet Balance'),
        description: t('Current agent wallet quota including settled profit'),
        quota: report.agent_wallet_quota,
      },
      {
        id: 'rhs2',
        side: 'RHS-2',
        label: t('Sub-Users Total Wallet Balance'),
        description: t('Sum of remaining wallet balances across all customers'),
        quota: report.sub_users_wallet_quota,
      },
      {
        id: 'rhs3',
        side: 'RHS-3',
        label: t('Agent Self Net Consumed'),
        description: t('Agent direct API usage since agent activation'),
        quota: report.agent_self_net_consumed,
      },
      {
        id: 'rhs4',
        side: 'RHS-4',
        label: t('Customers Net Consumed (Wholesale)'),
        description: t('Total wholesale cost of pending and settled usage'),
        quota: report.sub_users_wholesale_consumed,
      },
      {
        id: 'rhs5',
        side: 'RHS-5',
        label: t('Pending Profit'),
        description: t('Unsettled profit awaiting batch settlement'),
        quota: report.pending_profit_quota,
      },
      {
        id: 'rhs_total',
        side: 'RHS',
        label: t('RHS Sum (RHS-1 to RHS-5)'),
        description: t('Should strictly equal LHS Sum'),
        quota: report.rhs_total,
        emphasize: true,
      },
      {
        id: 'diff',
        side: 'DIFF',
        label: t('Reconciliation Diff (LHS - RHS)'),
        description: t('Zero confirms exact accounting balance'),
        quota: report.diff,
        emphasize: true,
      },
    ]
  }, [report, t])

  const columns = useMemo<StaticDataTableColumn<ReconcileRow>[]>(
    () => [
      {
        id: 'side',
        header: t('Term'),
        className: 'w-20',
        cell: (row) => (
          <span className='font-mono text-xs font-semibold'>{row.side}</span>
        ),
      },
      {
        id: 'label',
        header: t('Item'),
        cell: (row) => (
          <div className='min-w-0'>
            <div className={row.emphasize ? 'font-semibold' : 'font-medium'}>
              {row.label}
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
          return (
            <span className={className}>
              {formatQuotaWithCurrency(row.quota, {
                locale,
                digitsLarge: 4,
                digitsSmall: 6,
                abbreviate: false,
              })}
            </span>
          )
        },
      },
      {
        id: 'quota',
        header: t('Quota Units'),
        className: 'text-right',
        cellClassName: 'text-right font-mono text-xs tabular-nums',
        cell: (row) => formatNumber(row.quota, locale),
      },
    ],
    [locale, t]
  )

  return (
    <Card>
      <CardHeader className='flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between'>
        <div className='space-y-1'>
          <div className='flex flex-wrap items-center gap-2'>
            <CardTitle className='text-base'>
              {props.title ?? t('Identity Reconciliation')}
            </CardTitle>
            {isBalanced ? (
              <StatusBadge
                variant='success'
                icon={CheckCircle2}
                label={t('Balanced (diff = 0)')}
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
              'LHS Total (Platform Funded + Online Top-Ups) = Agent Wallet + Customers Wallet + Agent Self Consumed + Customers Wholesale Consumed + Pending Profit'
            )}
          </p>
        </div>
        {props.actions && (
          <div className='flex shrink-0 flex-wrap items-center gap-2'>
            {props.actions}
          </div>
        )}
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

        <StaticDataTable
          columns={columns}
          data={rows}
          getRowKey={(row) => row.id}
          getRowClassName={(row) =>
            row.emphasize ? 'bg-muted/30' : undefined
          }
        />

        <div className='text-muted-foreground grid gap-2 rounded-lg border px-4 py-3 text-xs sm:grid-cols-4'>
          <div>
            <div>{t('Settled Profit')}</div>
            <div className='text-foreground mt-0.5 font-medium tabular-nums'>
              {formatQuotaWithCurrency(report.settled_profit_quota, { locale })}
            </div>
          </div>
          <div>
            <div>{t('Reversed Profit')}</div>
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
  )
}
