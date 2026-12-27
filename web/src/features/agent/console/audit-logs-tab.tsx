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
import { useDebounce } from '@/hooks/use-debounce'
import { formatTimestampToDate } from '@/lib/format'

import { listAgentAuditLogs } from '../api'
import { JsonDiffViewer } from '../components/json-diff-viewer'
import { ServerPagination } from '../components/server-pagination'
import { AGENT_QUERY_KEYS } from '../constants'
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
  const [actionFilter, setActionFilter] = useState('')
  const debouncedActionFilter = useDebounce(actionFilter, 300)
  const [startDate, setStartDate] = useState('')
  const [endDate, setEndDate] = useState('')
  const [selectedLog, setSelectedLog] = useState<AgentAuditLog | null>(null)

  const queryParams = {
    p: page,
    page_size: pageSize,
    action: debouncedActionFilter.trim() || undefined,
    start_timestamp: parseDateToUnix(startDate, false),
    end_timestamp: parseDateToUnix(endDate, true),
  }

  const auditQuery = useQuery({
    queryKey: AGENT_QUERY_KEYS.auditLogs(queryParams),
    queryFn: () => listAgentAuditLogs(queryParams),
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
          <div className='text-xs'>
            <span className='font-medium'>{row.actor_username || '-'}</span>{' '}
            <Badge variant='outline' className='text-[10px]'>
              {row.actor_role}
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
        cellClassName: 'font-mono text-xs',
        cell: (row) => row.action,
      },
      {
        id: 'target',
        header: t('Target'),
        cellClassName: 'font-mono text-xs',
        cell: (row) => `${row.target_type}:${row.target_id || '-'}`,
      },
      {
        id: 'diff',
        header: t('Diff'),
        className: 'w-20 text-right',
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
          <Input
            className='w-56'
            value={actionFilter}
            onChange={(e) => {
              setActionFilter(e.target.value)
              setPage(1)
            }}
            placeholder={t('Filter action (e.g. sub_user.transfer)')}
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
          <>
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
          </>
        )}
      </div>

      <Dialog
        open={Boolean(selectedLog)}
        onOpenChange={(open) => {
          if (!open) setSelectedLog(null)
        }}
        title={t('Audit Snapshot Diff')}
        description={
          selectedLog
            ? `${selectedLog.action} · ${selectedLog.target_type}:${selectedLog.target_id} · ${formatTimestampToDate(selectedLog.created_at)}`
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
