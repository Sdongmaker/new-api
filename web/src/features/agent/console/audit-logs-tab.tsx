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
import { Eye, RefreshCw } from 'lucide-react'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import {
  StaticDataTable,
  type StaticDataTableColumn,
} from '@/components/data-table'
import { Dialog } from '@/components/dialog'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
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
import { formatTimestampToDate } from '@/lib/format'

import { listAgentAuditLogs } from '../api'
import { JsonDiffViewer } from '../components/json-diff-viewer'
import { ServerPagination } from '../components/server-pagination'
import { AGENT_AUDIT_ACTION_KEYS, AGENT_QUERY_KEYS } from '../constants'
import {
  formatAuditActionLabel,
  formatAuditActorRole,
  formatAuditTargetLabel,
  shouldRetryAgentReadQuery,
} from '../lib/helpers'
import type { AgentAuditLog } from '../types'

function parseDateToUnix(value: string, endOfDay: boolean): number | undefined {
  if (!value) return undefined
  const suffix = endOfDay ? 'T23:59:59' : 'T00:00:00'
  const ms = new Date(`${value}${suffix}`).getTime()
  return Number.isFinite(ms) ? Math.floor(ms / 1000) : undefined
}

export function AgentAuditLogsTab() {
  const { t } = useTranslation()
  const [page, setPage] = useState(1)
  const [pageSize, setPageSize] = useState(20)
  const [actionFilter, setActionFilter] = useState('all')
  const [startDate, setStartDate] = useState('')
  const [endDate, setEndDate] = useState('')
  const [selectedLog, setSelectedLog] = useState<AgentAuditLog | null>(null)

  const actionFilterItems = useMemo<Record<string, string>>(() => {
    const items: Record<string, string> = { all: t('All Actions') }
    for (const actionKey of AGENT_AUDIT_ACTION_KEYS) {
      items[actionKey] = formatAuditActionLabel(actionKey, t)
    }
    return items
  }, [t])

  const queryParams = {
    p: page,
    page_size: pageSize,
    action: actionFilter !== 'all' ? actionFilter : undefined,
    start_timestamp: parseDateToUnix(startDate, false),
    end_timestamp: parseDateToUnix(endDate, true),
  }

  const auditQuery = useQuery({
    queryKey: AGENT_QUERY_KEYS.auditLogs(queryParams),
    queryFn: () => listAgentAuditLogs(queryParams),
    placeholderData: keepPreviousData,
    retry: shouldRetryAgentReadQuery,
  })

  const columns = useMemo<StaticDataTableColumn<AgentAuditLog>[]>(
    () => [
      {
        id: 'created_at',
        header: t('Time'),
        cellClassName: 'text-xs tabular-nums whitespace-nowrap',
        cell: (row) => formatTimestampToDate(row.created_at),
      },
      {
        id: 'actor',
        header: t('Actor'),
        cell: (row) => (
          <div className='flex flex-wrap items-center gap-1 text-xs'>
            <span className='font-medium'>{row.actor_username || '-'}</span>
            <Badge variant='outline' className='px-1.5 py-0 text-[10px]'>
              {formatAuditActorRole(row.actor_role, t)}
            </Badge>
          </div>
        ),
      },
      {
        id: 'ip',
        header: t('Real IP'),
        cellClassName: 'font-mono text-xs',
        cell: (row) => row.ip || '-',
      },
      {
        id: 'action',
        header: t('Action'),
        cellClassName: 'text-xs font-medium',
        cell: (row) => (
          <span title={row.action}>{formatAuditActionLabel(row.action, t)}</span>
        ),
      },
      {
        id: 'target',
        header: t('Target'),
        cellClassName: 'text-xs',
        cell: (row) => (
          <span title={`${row.target_type}:${row.target_id || '-'}`}>
            {formatAuditTargetLabel(row, t)}
          </span>
        ),
      },
      {
        id: 'diff',
        header: t('Change Details'),
        className: 'w-24 text-right whitespace-nowrap',
        cellClassName: 'text-right',
        cell: (row) => (
          <Button
            type='button'
            size='icon'
            variant='ghost'
            aria-label={t('Inspect snapshot')}
            onClick={() => setSelectedLog(row)}
          >
            <Eye className='size-4' />
          </Button>
        ),
      },
    ],
    [t]
  )

  return (
    <>
      <div className='space-y-4'>
        <div className='flex flex-wrap items-center gap-2'>
          <Select
            value={actionFilter}
            items={actionFilterItems}
            onValueChange={(v) => {
              if (!v) return
              setActionFilter(v)
              setPage(1)
            }}
          >
            <SelectTrigger className='w-56'>
              <SelectValue>
                {actionFilterItems[actionFilter] ?? t('All Actions')}
              </SelectValue>
            </SelectTrigger>
            <SelectContent>
              <SelectItem value='all'>{t('All Actions')}</SelectItem>
              {AGENT_AUDIT_ACTION_KEYS.map((actionKey) => (
                <SelectItem key={actionKey} value={actionKey}>
                  {formatAuditActionLabel(actionKey, t)}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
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
            onClick={() => void auditQuery.refetch()}
            disabled={auditQuery.isFetching}
          >
            <RefreshCw
              className={
                auditQuery.isFetching ? 'size-3.5 animate-spin' : 'size-3.5'
              }
              aria-hidden='true'
            />
            {t('Refresh')}
          </Button>
        </div>

        {auditQuery.isLoading && <LoadingState />}
        {!auditQuery.isLoading && auditQuery.isError && (
          <ErrorState onRetry={() => void auditQuery.refetch()} />
        )}
        {!auditQuery.isLoading && !auditQuery.isError && (
          <div
            className={
              auditQuery.isPlaceholderData
                ? 'space-y-4 opacity-60 transition-opacity'
                : 'space-y-4'
            }
          >
            <StaticDataTable
              columns={columns}
              data={auditQuery.data?.items ?? []}
              getRowKey={(row) => row.id}
              emptyContent={t('No audit logs found')}
            />
            <ServerPagination
              page={page}
              pageSize={pageSize}
              total={auditQuery.data?.total ?? 0}
              onPageChange={setPage}
              onPageSizeChange={setPageSize}
            />
          </div>
        )}
      </div>

      <Dialog
        open={Boolean(selectedLog)}
        onOpenChange={(open) => {
          if (!open) setSelectedLog(null)
        }}
        title={t('Change Details')}
        description={
          selectedLog
            ? `${formatAuditActionLabel(selectedLog.action, t)} · ${formatAuditTargetLabel(selectedLog, t)} · ${formatTimestampToDate(selectedLog.created_at)}`
            : ''
        }
        contentClassName='sm:max-w-3xl'
      >
        <JsonDiffViewer
          beforeJson={selectedLog?.before_json}
          afterJson={selectedLog?.after_json}
        />
      </Dialog>
    </>
  )
}
