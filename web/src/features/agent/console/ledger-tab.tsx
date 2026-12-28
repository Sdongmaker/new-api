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
import { Download, RefreshCw } from 'lucide-react'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { CopyButton } from '@/components/copy-button'
import {
  StaticDataTable,
  type StaticDataTableColumn,
} from '@/components/data-table'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { StatusBadge } from '@/components/status-badge'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { useDebounce } from '@/hooks/use-debounce'
import { toIntlLocale } from '@/i18n/languages'
import { formatQuotaWithCurrency } from '@/lib/currency'
import { formatNumber, formatTimestampToDate } from '@/lib/format'

import { listAgentLedger } from '../api'
import { ServerPagination } from '../components/server-pagination'
import { AGENT_QUERY_KEYS, LEDGER_TYPE_META } from '../constants'
import {
  buildLedgerCsv,
  downloadTextFile,
  formatAgentLedgerRemark,
  shouldRetryAgentReadQuery,
} from '../lib/helpers'
import type { AgentLedger } from '../types'

function parseDateToUnix(value: string, endOfDay: boolean): number | undefined {
  if (!value) return undefined
  const suffix = endOfDay ? 'T23:59:59' : 'T00:00:00'
  const ms = new Date(`${value}${suffix}`).getTime()
  return Number.isFinite(ms) ? Math.floor(ms / 1000) : undefined
}

export function AgentLedgerTab() {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)

  const [page, setPage] = useState(1)
  const [pageSize, setPageSize] = useState(20)
  const [typeFilter, setTypeFilter] = useState('all')
  const [subUserIdInput, setSubUserIdInput] = useState('')
  const debouncedSubUserId = useDebounce(subUserIdInput, 300)
  const [startDate, setStartDate] = useState('')
  const [endDate, setEndDate] = useState('')

  const typeFilterItems = useMemo<Record<string, string>>(() => {
    const items: Record<string, string> = { all: t('All Ledger Types') }
    for (const [key, meta] of Object.entries(LEDGER_TYPE_META)) {
      items[key] = t(meta.labelKey)
    }
    return items
  }, [t])

  const parsedSubUserId = Number(debouncedSubUserId)
  const queryParams = {
    p: page,
    page_size: pageSize,
    type: typeFilter !== 'all' ? typeFilter : undefined,
    sub_user_id:
      Number.isInteger(parsedSubUserId) && parsedSubUserId > 0
        ? parsedSubUserId
        : undefined,
    start_timestamp: parseDateToUnix(startDate, false),
    end_timestamp: parseDateToUnix(endDate, true),
  }

  const ledgerQuery = useQuery({
    queryKey: AGENT_QUERY_KEYS.ledger(queryParams),
    queryFn: () => listAgentLedger(queryParams),
    placeholderData: keepPreviousData,
    retry: shouldRetryAgentReadQuery,
  })

  const handleExportCsv = () => {
    const items = ledgerQuery.data?.items ?? []
    if (items.length === 0) {
      toast.info(t('No ledger records to export'))
      return
    }
    const csv = buildLedgerCsv(items)
    const stamp = new Date().toISOString().slice(0, 10)
    downloadTextFile(`agent-ledger-${stamp}.csv`, csv)
    toast.success(
      t('Exported {{count}} ledger records to CSV', { count: items.length })
    )
  }

  const columns = useMemo<StaticDataTableColumn<AgentLedger>[]>(
    () => [
      {
        id: 'created_at',
        header: t('Time'),
        cellClassName: 'text-xs tabular-nums whitespace-nowrap',
        cell: (row) => formatTimestampToDate(row.created_at),
      },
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
        id: 'sub_user',
        header: t('Customer / Agent'),
        cellClassName: 'text-xs',
        cell: (row) => {
          if (row.related_agent_id && row.related_agent_id > 0) {
            if (row.related_agent_name || row.related_agent_code) {
              return (
                <span>
                  <span className='font-medium'>
                    {row.related_agent_name || `#${row.related_agent_id}`}
                  </span>
                  {row.related_agent_code && (
                    <>
                      {' '}
                      <span className='text-muted-foreground font-mono'>
                        ({row.related_agent_code})
                      </span>
                    </>
                  )}
                </span>
              )
            }
            return (
              <span className='font-mono'>
                {t('Agent')} #{row.related_agent_id}
              </span>
            )
          }
          if (row.sub_user_id <= 0) return '-'
          if (row.sub_username) {
            return (
              <span>
                <span className='font-medium'>{row.sub_username}</span>{' '}
                <span className='text-muted-foreground font-mono'>
                  (#{row.sub_user_id})
                </span>
              </span>
            )
          }
          return <span className='font-mono'>#{row.sub_user_id}</span>
        },
      },
      {
        id: 'amount',
        header: t('Amount'),
        className: 'text-right',
        cellClassName: 'text-right tabular-nums text-xs',
        cell: (row) => (
          <div>
            <div className='font-medium'>
              {formatQuotaWithCurrency(row.amount, { locale })}
            </div>
            <div className='text-muted-foreground font-mono text-[11px]'>
              {formatNumber(row.amount, locale)}
            </div>
          </div>
        ),
      },
      {
        id: 'agent_balance',
        header: t('Agent Before -> After'),
        cellClassName: 'text-xs tabular-nums whitespace-nowrap',
        cell: (row) =>
          row.type === 'sub_online_topup'
            ? '-'
            : `${formatQuotaWithCurrency(row.agent_quota_before, { locale })} -> ${formatQuotaWithCurrency(row.agent_quota_after, { locale })}`,
      },
      {
        id: 'sub_balance',
        header: t('Counterparty Before -> After'),
        cellClassName: 'text-xs tabular-nums whitespace-nowrap',
        cell: (row) => {
          if (row.type === 'parent_fund' || row.type === 'parent_recall') {
            return '-'
          }
          if (
            row.sub_user_id > 0 ||
            row.type === 'transfer_to_sub_agent' ||
            row.type === 'recall_from_sub_agent'
          ) {
            return `${formatQuotaWithCurrency(row.sub_quota_before, { locale })} -> ${formatQuotaWithCurrency(row.sub_quota_after, { locale })}`
          }
          return '-'
        },
      },
      {
        id: 'idempotency_key',
        header: t('Reference No.'),
        cell: (row) => (
          <div className='flex items-center gap-1'>
            <code className='max-w-36 truncate font-mono text-xs'>
              {row.idempotency_key}
            </code>
            <CopyButton
              value={row.idempotency_key}
              size='sm'
              tooltip={t('Copy')}
            />
          </div>
        ),
      },
      {
        id: 'remark',
        header: t('Remark'),
        cellClassName: 'text-xs',
        cell: (row) => formatAgentLedgerRemark(row.remark, t),
      },
    ],
    [locale, t]
  )

  return (
    <div className='space-y-4'>
      <div className='flex flex-wrap items-center justify-between gap-2'>
        <div className='flex flex-wrap items-center gap-2'>
          <Select
            value={typeFilter}
            items={typeFilterItems}
            onValueChange={(v) => {
              if (!v) return
              setTypeFilter(v)
              setPage(1)
            }}
          >
            <SelectTrigger className='w-48'>
              <SelectValue>
                {typeFilterItems[typeFilter] ?? t('All Ledger Types')}
              </SelectValue>
            </SelectTrigger>
            <SelectContent>
              <SelectItem value='all'>{t('All Ledger Types')}</SelectItem>
              {Object.entries(LEDGER_TYPE_META).map(([key, meta]) => (
                <SelectItem key={key} value={key}>
                  {t(meta.labelKey)}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>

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
            onClick={() => void ledgerQuery.refetch()}
            disabled={ledgerQuery.isFetching}
          >
            <RefreshCw
              className={
                ledgerQuery.isFetching ? 'size-3.5 animate-spin' : 'size-3.5'
              }
              aria-hidden='true'
            />
            {t('Refresh')}
          </Button>
        </div>

        <Button
          type='button'
          size='sm'
          variant='outline'
          onClick={handleExportCsv}
        >
          <Download className='size-3.5' aria-hidden='true' />
          {t('Export CSV')}
        </Button>
      </div>

      {ledgerQuery.isLoading && <LoadingState />}
      {!ledgerQuery.isLoading && ledgerQuery.isError && (
        <ErrorState onRetry={() => void ledgerQuery.refetch()} />
      )}
      {!ledgerQuery.isLoading && !ledgerQuery.isError && (
        <div
          className={
            ledgerQuery.isPlaceholderData
              ? 'space-y-4 opacity-60 transition-opacity'
              : 'space-y-4'
          }
        >
          <StaticDataTable
            columns={columns}
            data={ledgerQuery.data?.items ?? []}
            getRowKey={(row) => row.id}
            emptyContent={t('No ledger entries found')}
          />
          <ServerPagination
            page={page}
            pageSize={pageSize}
            total={ledgerQuery.data?.total ?? 0}
            onPageChange={setPage}
            onPageSizeChange={setPageSize}
          />
        </div>
      )}
    </div>
  )
}
