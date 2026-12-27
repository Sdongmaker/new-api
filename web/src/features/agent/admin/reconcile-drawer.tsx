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
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { RefreshCw, Zap } from 'lucide-react'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ConfirmDialog } from '@/components/confirm-dialog'
import {
  StaticDataTable,
  type StaticDataTableColumn,
} from '@/components/data-table'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { StatusBadge } from '@/components/status-badge'
import { Button } from '@/components/ui/button'
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
} from '@/components/ui/sheet'
import { toIntlLocale } from '@/i18n/languages'
import { formatQuotaWithCurrency } from '@/lib/currency'
import { formatTimestampToDate } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'

import { getAdminAgentReconcile, settleAdminAgentProfitNow } from '../api'
import { ReconcilePanel } from '../components/reconcile-panel'
import { AGENT_QUERY_KEYS, LEDGER_TYPE_META } from '../constants'
import { formatAgentLedgerRemark } from '../lib/helpers'
import type { AdminAgentSummary, AgentLedger } from '../types'

interface AdminReconcileDrawerProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  agent: AdminAgentSummary | null
  canSettle: boolean
}

export function AdminReconcileDrawer(props: AdminReconcileDrawerProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const queryClient = useQueryClient()
  const [confirmSettleOpen, setConfirmSettleOpen] = useState(false)
  const agentId = props.agent?.id ?? 0

  const reconcileQuery = useQuery({
    queryKey: AGENT_QUERY_KEYS.adminReconcile(agentId),
    queryFn: () => getAdminAgentReconcile(agentId),
    enabled: props.open && agentId > 0,
  })

  const settleMutation = useMutation({
    mutationFn: () => settleAdminAgentProfitNow(agentId),
    meta: { errorToast: false },
    onSuccess: (res) => {
      setConfirmSettleOpen(false)
      toast.success(
        t('Settled {{count}} profit records ({{amount}})', {
          count: res.settled_records,
          amount: formatQuotaWithCurrency(res.settled_profit, { locale }),
        })
      )
      void queryClient.invalidateQueries({ queryKey: AGENT_QUERY_KEYS.all })
    },
    onError: (err) => {
      handleServerError(err, t('Failed to settle due profits'))
    },
  })

  const ledgerColumns = useMemo<StaticDataTableColumn<AgentLedger>[]>(
    () => [
      {
        id: 'type',
        header: t('Type'),
        cell: (row) => {
          const meta = LEDGER_TYPE_META[row.type]
          return (
            <StatusBadge
              variant={meta?.variant ?? 'neutral'}
              label={t(meta?.labelKey ?? row.type)}
              copyable={false}
            />
          )
        },
      },
      {
        id: 'amount',
        header: t('Amount'),
        className: 'text-right',
        cellClassName: 'text-right tabular-nums font-medium',
        cell: (row) => formatQuotaWithCurrency(row.amount, { locale }),
      },
      {
        id: 'agent_balance',
        header: t('Agent Balance'),
        cellClassName: 'text-xs tabular-nums whitespace-nowrap',
        cell: (row) =>
          row.type === 'sub_online_topup'
            ? '-'
            : `${formatQuotaWithCurrency(row.agent_quota_before, { locale })} -> ${formatQuotaWithCurrency(row.agent_quota_after, { locale })}`,
      },
      {
        id: 'remark',
        header: t('Remark'),
        cellClassName: 'text-xs',
        cell: (row) => formatAgentLedgerRemark(row.remark, t),
      },
      {
        id: 'created_at',
        header: t('Time'),
        cellClassName: 'text-xs tabular-nums whitespace-nowrap',
        cell: (row) => formatTimestampToDate(row.created_at),
      },
    ],
    [locale, t]
  )

  return (
    <>
      <Sheet open={props.open} onOpenChange={props.onOpenChange}>
        <SheetContent side='right' className='w-full sm:max-w-3xl'>
          <SheetHeader>
            <SheetTitle>{t('Agent Reconciliation Report')}</SheetTitle>
            <SheetDescription>
              {props.agent ? `${props.agent.name} (${props.agent.code})` : ''}
            </SheetDescription>
          </SheetHeader>

          <div className='min-h-0 flex-1 space-y-4 overflow-y-auto px-4 pb-6'>
            {reconcileQuery.isLoading && <LoadingState />}
            {!reconcileQuery.isLoading && reconcileQuery.isError && (
              <ErrorState onRetry={() => void reconcileQuery.refetch()} />
            )}
            {!reconcileQuery.isLoading &&
              !reconcileQuery.isError &&
              reconcileQuery.data && (
                <>
                  <ReconcilePanel
                    report={reconcileQuery.data.reconcile}
                    actions={
                      <>
                        <Button
                          type='button'
                          size='sm'
                          variant='outline'
                          onClick={() => void reconcileQuery.refetch()}
                          disabled={reconcileQuery.isFetching}
                        >
                          <RefreshCw
                            className={
                              reconcileQuery.isFetching
                                ? 'size-3.5 animate-spin'
                                : 'size-3.5'
                            }
                            aria-hidden='true'
                          />
                          {t('Refresh')}
                        </Button>
                        {props.canSettle && (
                          <Button
                            type='button'
                            size='sm'
                            onClick={() => setConfirmSettleOpen(true)}
                            disabled={settleMutation.isPending}
                          >
                            <Zap className='size-3.5' aria-hidden='true' />
                            {t('Settle Due Profit Now')}
                          </Button>
                        )}
                      </>
                    }
                  />

                  <div className='space-y-2'>
                    <h4 className='text-sm font-semibold'>
                      {t('Recent Ledger Entries')}
                    </h4>
                    <StaticDataTable
                      columns={ledgerColumns}
                      data={reconcileQuery.data.recent_ledgers}
                      getRowKey={(row) => row.id}
                      emptyContent={t('No ledger entries yet')}
                    />
                  </div>
                </>
              )}
          </div>
        </SheetContent>
      </Sheet>

      <ConfirmDialog
        open={confirmSettleOpen}
        onOpenChange={setConfirmSettleOpen}
        title={t('Settle Due Profits Now')}
        desc={t(
          'This will immediately batch-settle all eligible pending profit records for this agent into their wallet.'
        )}
        confirmText={t('Settle Now')}
        isLoading={settleMutation.isPending}
        handleConfirm={() => settleMutation.mutate()}
      />
    </>
  )
}
