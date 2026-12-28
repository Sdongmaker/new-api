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
import { keepPreviousData, useQuery } from '@tanstack/react-query'
import { AlertTriangle, Eye, RefreshCw } from 'lucide-react'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { CopyButton } from '@/components/copy-button'
import {
  StaticDataTable,
  type StaticDataTableColumn,
} from '@/components/data-table'
import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { StatusBadge } from '@/components/status-badge'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
} from '@/components/ui/sheet'
import { useDebounce } from '@/hooks/use-debounce'
import { toIntlLocale } from '@/i18n/languages'
import { formatQuotaWithCurrency } from '@/lib/currency'
import { formatTimestampToDate } from '@/lib/format'

import { listAgentProfits } from '../api'
import { ServerPagination } from '../components/server-pagination'
import { AGENT_QUERY_KEYS, PROFIT_STATUS_META } from '../constants'
import { shouldRetryAgentReadQuery } from '../lib/helpers'
import { formatRatioNumber, parsePricingSnapshot } from '../lib/pricing'
import type { AgentProfitRecord } from '../types'

function parseDateToUnix(value: string, endOfDay: boolean): number | undefined {
  if (!value) return undefined
  const suffix = endOfDay ? 'T23:59:59' : 'T00:00:00'
  const ms = new Date(`${value}${suffix}`).getTime()
  return Number.isFinite(ms) ? Math.floor(ms / 1000) : undefined
}

export function AgentProfitsTab() {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)

  const [page, setPage] = useState(1)
  const [pageSize, setPageSize] = useState(20)
  const [statusFilter, setStatusFilter] = useState('all')
  const [modelName, setModelName] = useState('')
  const [subUserIdInput, setSubUserIdInput] = useState('')
  const debouncedModelName = useDebounce(modelName, 300)
  const debouncedSubUserId = useDebounce(subUserIdInput, 300)
  const [startDate, setStartDate] = useState('')
  const [endDate, setEndDate] = useState('')
  const [selectedProfit, setSelectedProfit] =
    useState<AgentProfitRecord | null>(null)

  const statusFilterItems = useMemo<Record<string, string>>(
    () => ({
      all: t('All Statuses'),
      pending: t('Pending'),
      settled: t('Settled'),
      reversed: t('Reversed'),
    }),
    [t]
  )

  const parsedSubUserId = Number(debouncedSubUserId)
  const queryParams = {
    p: page,
    page_size: pageSize,
    status: statusFilter !== 'all' ? statusFilter : undefined,
    model_name: debouncedModelName.trim() || undefined,
    sub_user_id:
      Number.isInteger(parsedSubUserId) && parsedSubUserId > 0
        ? parsedSubUserId
        : undefined,
    start_timestamp: parseDateToUnix(startDate, false),
    end_timestamp: parseDateToUnix(endDate, true),
  }

  const profitsQuery = useQuery({
    queryKey: AGENT_QUERY_KEYS.profits(queryParams),
    queryFn: () => listAgentProfits(queryParams),
    placeholderData: keepPreviousData,
    retry: shouldRetryAgentReadQuery,
  })

  const parsedSnapshot = useMemo(
    () => parsePricingSnapshot(selectedProfit?.pricing_snapshot),
    [selectedProfit]
  )

  const selectedProfitDescription = useMemo(() => {
    if (!selectedProfit) return ''
    let sourceLabel = `#${selectedProfit.sub_user_id}`
    if (selectedProfit.is_leaf_hop === 0) {
      if (selectedProfit.child_agent_name && selectedProfit.child_agent_code) {
        sourceLabel = `${selectedProfit.child_agent_name} (${selectedProfit.child_agent_code})`
      } else {
        sourceLabel =
          selectedProfit.child_agent_name ||
          selectedProfit.child_agent_code ||
          t('Sub-Agent Override')
      }
    }
    return `${selectedProfit.model_name} · ${sourceLabel} · ${formatTimestampToDate(selectedProfit.created_at)}`
  }, [selectedProfit, t])

  const columns = useMemo<StaticDataTableColumn<AgentProfitRecord>[]>(
    () => [
      {
        id: 'created_at',
        header: t('Time'),
        cellClassName: 'text-xs tabular-nums whitespace-nowrap',
        cell: (row) => formatTimestampToDate(row.created_at),
      },
      {
        id: 'model',
        header: t('Model'),
        cell: (row) => (
          <div className='flex items-center gap-1.5'>
            <span className='font-mono text-xs'>{row.model_name}</span>
            {row.is_async_task !== 0 && (
              <Badge variant='outline' className='text-[10px]'>
                {t('Async')}
              </Badge>
            )}
          </div>
        ),
      },
      {
        id: 'sub_user',
        header: t('Source'),
        cellClassName: 'text-xs',
        cell: (row) => {
          const isOverride = row.is_leaf_hop === 0
          const isAgentSelf = row.consume_source === 'agent_self'
          if (isOverride) {
            const childLabel =
              row.child_agent_name && row.child_agent_code
                ? `${row.child_agent_name} (${row.child_agent_code})`
                : row.child_agent_name ||
                  row.child_agent_code ||
                  (row.child_agent_id ? `#${row.child_agent_id}` : '-')
            return (
              <div className='space-y-0.5'>
                <div className='flex flex-wrap items-center gap-1'>
                  <Badge variant='secondary' className='text-[10px]'>
                    {t('Sub-Agent Override')}
                  </Badge>
                  {isAgentSelf && (
                    <Badge variant='outline' className='text-[10px]'>
                      {t('Sub-Agent Self-Use')}
                    </Badge>
                  )}
                </div>
                <div className='font-medium'>{childLabel}</div>
              </div>
            )
          }
          return (
            <div className='space-y-0.5'>
              <Badge variant='outline' className='text-[10px]'>
                {t('Direct Customer')}
              </Badge>
              <div className='font-mono'>#{row.sub_user_id}</div>
            </div>
          )
        },
      },
      {
        id: 'retail_quota',
        header: t('Retail Charged'),
        className: 'text-right',
        cellClassName: 'text-right tabular-nums text-xs',
        cell: (row) =>
          formatQuotaWithCurrency(row.retail_quota, {
            locale,
            digitsLarge: 4,
            digitsSmall: 6,
            abbreviate: false,
          }),
      },
      {
        id: 'wholesale_quota',
        header: t('Wholesale Cost'),
        className: 'text-right',
        cellClassName: 'text-right tabular-nums text-xs',
        cell: (row) =>
          formatQuotaWithCurrency(row.wholesale_quota, {
            locale,
            digitsLarge: 4,
            digitsSmall: 6,
            abbreviate: false,
          }),
      },
      {
        id: 'profit_quota',
        header: t('Spread Profit'),
        className: 'text-right',
        cellClassName: 'text-right tabular-nums text-xs font-semibold',
        cell: (row) => (
          <span className='text-success'>
            {formatQuotaWithCurrency(row.profit_quota, {
              locale,
              digitsLarge: 4,
              digitsSmall: 6,
              abbreviate: false,
            })}
          </span>
        ),
      },
      {
        id: 'status',
        header: t('Status'),
        cell: (row) => {
          const meta = PROFIT_STATUS_META[row.status]
          return (
            <StatusBadge
              variant={meta?.variant ?? 'neutral'}
              label={t(meta?.labelKey ?? row.status)}
              copyable={false}
            />
          )
        },
      },
      {
        id: 'inspect',
        header: t('Snapshot'),
        className: 'w-20 text-right',
        cellClassName: 'text-right',
        cell: (row) => (
          <Button
            type='button'
            size='icon'
            variant='ghost'
            aria-label={t('View pricing snapshot')}
            onClick={() => setSelectedProfit(row)}
          >
            <Eye className='size-4' />
          </Button>
        ),
      },
    ],
    [locale, t]
  )

  return (
    <>
      <div className='space-y-4'>
        <div className='flex flex-wrap items-center gap-2'>
          <Select
            value={statusFilter}
            items={statusFilterItems}
            onValueChange={(v) => {
              if (!v) return
              setStatusFilter(v)
              setPage(1)
            }}
          >
            <SelectTrigger className='w-36'>
              <SelectValue>
                {statusFilterItems[statusFilter] ?? t('All Statuses')}
              </SelectValue>
            </SelectTrigger>
            <SelectContent>
              <SelectItem value='all'>{t('All Statuses')}</SelectItem>
              <SelectItem value='pending'>{t('Pending')}</SelectItem>
              <SelectItem value='settled'>{t('Settled')}</SelectItem>
              <SelectItem value='reversed'>{t('Reversed')}</SelectItem>
            </SelectContent>
          </Select>

          <Input
            className='w-48'
            value={modelName}
            onChange={(e) => {
              setModelName(e.target.value)
              setPage(1)
            }}
            placeholder={t('Model name...')}
          />

          <Input
            className='w-36'
            type='number'
            min={1}
            value={subUserIdInput}
            onChange={(e) => {
              setSubUserIdInput(e.target.value)
              setPage(1)
            }}
            placeholder={t('Customer ID')}
          />

          <Input
            className='w-40'
            type='date'
            aria-label={t('Start Date')}
            value={startDate}
            onChange={(e) => {
              setStartDate(e.target.value)
              setPage(1)
            }}
          />

          <Input
            className='w-40'
            type='date'
            aria-label={t('End Date')}
            value={endDate}
            onChange={(e) => {
              setEndDate(e.target.value)
              setPage(1)
            }}
          />

          <Button
            type='button'
            size='sm'
            variant='outline'
            onClick={() => void profitsQuery.refetch()}
            disabled={profitsQuery.isFetching}
          >
            <RefreshCw
              className={
                profitsQuery.isFetching ? 'size-3.5 animate-spin' : 'size-3.5'
              }
              aria-hidden='true'
            />
            {t('Refresh')}
          </Button>
        </div>

        {profitsQuery.isLoading && <LoadingState />}
        {!profitsQuery.isLoading && profitsQuery.isError && (
          <ErrorState onRetry={() => void profitsQuery.refetch()} />
        )}
        {!profitsQuery.isLoading && !profitsQuery.isError && (
          <div
            className={
              profitsQuery.isPlaceholderData
                ? 'space-y-4 opacity-60 transition-opacity'
                : 'space-y-4'
            }
          >
            {(profitsQuery.data?.items ?? []).length === 0 ? (
              <EmptyState
                bordered
                className='min-h-[200px]'
                title={t('No profit records yet')}
                description={t(
                  'When your customers make API calls, your spread profit between wholesale and retail pricing will automatically settle here.'
                )}
              />
            ) : (
              <StaticDataTable
                columns={columns}
                data={profitsQuery.data?.items ?? []}
                getRowKey={(row) => row.id}
                emptyContent={t('No profit records found')}
              />
            )}
            <ServerPagination
              page={page}
              pageSize={pageSize}
              total={profitsQuery.data?.total ?? 0}
              onPageChange={setPage}
              onPageSizeChange={setPageSize}
            />
          </div>
        )}
      </div>

      <Sheet
        open={Boolean(selectedProfit)}
        onOpenChange={(open) => {
          if (!open) setSelectedProfit(null)
        }}
      >
        <SheetContent side='right' className='w-full sm:max-w-xl'>
          <SheetHeader>
            <SheetTitle>{t('Frozen Pricing Snapshot')}</SheetTitle>
            <SheetDescription>{selectedProfitDescription}</SheetDescription>
          </SheetHeader>

          {selectedProfit && (
            <div className='min-h-0 flex-1 space-y-4 overflow-y-auto px-4 pb-6 text-sm'>
              {parsedSnapshot?.floor_applied && (
                <Alert variant='destructive'>
                  <AlertTriangle className='size-4' aria-hidden='true' />
                  <AlertTitle>{t('Anti-Inversion Floor Applied')}</AlertTitle>
                  <AlertDescription>
                    {t(
                      'Retail rate was below wholesale rate at execution time, so the system floored retail to wholesale cost (zero profit).'
                    )}
                  </AlertDescription>
                </Alert>
              )}

              <div className='grid grid-cols-3 gap-2 rounded-lg border p-3 text-center'>
                <div>
                  <div className='text-muted-foreground text-xs'>
                    {t('Retail Charged')}
                  </div>
                  <div className='mt-1 font-semibold tabular-nums'>
                    {formatQuotaWithCurrency(selectedProfit.retail_quota, {
                      locale,
                      digitsLarge: 4,
                      digitsSmall: 6,
                      abbreviate: false,
                    })}
                  </div>
                </div>
                <div>
                  <div className='text-muted-foreground text-xs'>
                    {t('Wholesale Cost')}
                  </div>
                  <div className='mt-1 font-semibold tabular-nums'>
                    {formatQuotaWithCurrency(selectedProfit.wholesale_quota, {
                      locale,
                      digitsLarge: 4,
                      digitsSmall: 6,
                      abbreviate: false,
                    })}
                  </div>
                </div>
                <div>
                  <div className='text-muted-foreground text-xs'>
                    {t('Spread Profit')}
                  </div>
                  <div className='text-success mt-1 font-semibold tabular-nums'>
                    {formatQuotaWithCurrency(selectedProfit.profit_quota, {
                      locale,
                      digitsLarge: 4,
                      digitsSmall: 6,
                      abbreviate: false,
                    })}
                  </div>
                </div>
              </div>

              <div className='space-y-2 rounded-lg border p-3 text-xs'>
                <div className='flex justify-between gap-2'>
                  <span className='text-muted-foreground'>
                    {t('Upstream Group Ratio')}
                  </span>
                  <span className='font-mono'>
                    {formatRatioNumber(selectedProfit.upstream_group_ratio)}x
                  </span>
                </div>
                <div className='flex justify-between gap-2'>
                  <span className='text-muted-foreground'>
                    {t('Frozen Wholesale Ratio')}
                  </span>
                  <span className='font-mono'>
                    {formatRatioNumber(selectedProfit.wholesale_ratio)}x
                  </span>
                </div>
                <div className='flex justify-between gap-2'>
                  <span className='text-muted-foreground'>
                    {t('Frozen Retail Ratio')}
                  </span>
                  <span className='font-mono'>
                    {formatRatioNumber(selectedProfit.retail_ratio)}x
                  </span>
                </div>
                <div className='flex justify-between gap-2'>
                  <span className='text-muted-foreground'>
                    {t('Request ID')}
                  </span>
                  <div className='flex items-center gap-1'>
                    <code className='font-mono'>
                      {selectedProfit.source_request_id || '-'}
                    </code>
                    {selectedProfit.source_request_id && (
                      <CopyButton
                        value={selectedProfit.source_request_id}
                        size='sm'
                      />
                    )}
                  </div>
                </div>
                <div className='flex justify-between gap-2'>
                  <span className='text-muted-foreground'>{t('Task ID')}</span>
                  <div className='flex items-center gap-1'>
                    <code className='font-mono'>
                      {selectedProfit.source_task_id || '-'}
                    </code>
                    {selectedProfit.source_task_id && (
                      <CopyButton
                        value={selectedProfit.source_task_id}
                        size='sm'
                      />
                    )}
                  </div>
                </div>
                {selectedProfit.settlement_batch_id && (
                  <div className='flex justify-between gap-2'>
                    <span className='text-muted-foreground'>
                      {t('Settlement Batch')}
                    </span>
                    <code className='font-mono'>
                      {selectedProfit.settlement_batch_id}
                    </code>
                  </div>
                )}
                {selectedProfit.reverse_reason && (
                  <div className='flex justify-between gap-2'>
                    <span className='text-muted-foreground'>
                      {t('Reverse Reason')}
                    </span>
                    <span className='text-destructive'>
                      {selectedProfit.reverse_reason}
                    </span>
                  </div>
                )}
              </div>

              {selectedProfit.pricing_snapshot && (
                <div className='space-y-1.5'>
                  <div className='flex items-center justify-between'>
                    <span className='text-muted-foreground text-xs font-medium uppercase'>
                      {t('Raw Pricing Snapshot JSON')}
                    </span>
                    <CopyButton
                      value={selectedProfit.pricing_snapshot}
                      size='sm'
                    />
                  </div>
                  <pre className='bg-muted/50 max-h-72 overflow-auto rounded-lg border p-3 font-mono text-xs whitespace-pre-wrap break-all'>
                    {parsedSnapshot
                      ? JSON.stringify(parsedSnapshot, null, 2)
                      : selectedProfit.pricing_snapshot}
                  </pre>
                </div>
              )}
            </div>
          )}
        </SheetContent>
      </Sheet>
    </>
  )
}
