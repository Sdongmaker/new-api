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
import { Eye } from 'lucide-react'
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
  Sheet,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
} from '@/components/ui/sheet'
import { useDebounce } from '@/hooks/use-debounce'
import { formatTimestampToDate } from '@/lib/format'

import { getAdminReservedPrefixes, listAdminAgentAuditLogs } from '../api'
import { JsonDiffViewer } from '../components/json-diff-viewer'
import { ServerPagination } from '../components/server-pagination'
import { AGENT_QUERY_KEYS } from '../constants'
import type { AgentAuditLog } from '../types'

interface AdminAuditLogsDrawerProps {
  open: boolean
  onOpenChange: (open: boolean) => void
}

export function AdminAuditLogsDrawer(props: AdminAuditLogsDrawerProps) {
  const { t } = useTranslation()
  const [page, setPage] = useState(1)
  const [pageSize, setPageSize] = useState(20)
  const [agentIdInput, setAgentIdInput] = useState('')
  const [actionFilter, setActionFilter] = useState('')
  const debouncedAgentId = useDebounce(agentIdInput, 300)
  const debouncedActionFilter = useDebounce(actionFilter, 300)
  const [selectedLog, setSelectedLog] = useState<AgentAuditLog | null>(null)

  const parsedAgentId = Number(debouncedAgentId)
  const queryParams = {
    p: page,
    page_size: pageSize,
    agent_id:
      Number.isInteger(parsedAgentId) && parsedAgentId > 0
        ? parsedAgentId
        : undefined,
    action: debouncedActionFilter.trim() || undefined,
  }

  const auditQuery = useQuery({
    queryKey: AGENT_QUERY_KEYS.adminAuditLogs(queryParams),
    queryFn: () => listAdminAgentAuditLogs(queryParams),
    enabled: props.open,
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
        id: 'agent_id',
        header: t('Agent ID'),
        cellClassName: 'font-mono text-xs',
        cell: (row) => (row.agent_id > 0 ? `#${row.agent_id}` : '-'),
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
        id: 'ip',
        header: t('IP'),
        cellClassName: 'font-mono text-xs',
        cell: (row) => row.ip || '-',
      },
      {
        id: 'diff',
        header: t('Diff'),
        className: 'w-16 text-right',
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
      <Sheet open={props.open} onOpenChange={props.onOpenChange}>
        <SheetContent side='right' className='w-full sm:max-w-4xl'>
          <SheetHeader>
            <SheetTitle>{t('Global Agent Audit Logs')}</SheetTitle>
            <SheetDescription>
              {t('Immutable audit trail across all agents and administrators.')}
            </SheetDescription>
          </SheetHeader>

          <div className='min-h-0 flex-1 space-y-4 overflow-y-auto px-4 pb-6'>
            <div className='flex flex-wrap gap-2'>
              <Input
                className='w-36'
                type='number'
                min={1}
                value={agentIdInput}
                onChange={(e) => {
                  setAgentIdInput(e.target.value)
                  setPage(1)
                }}
                placeholder={t('Agent ID')}
              />
              <Input
                className='w-56'
                value={actionFilter}
                onChange={(e) => {
                  setActionFilter(e.target.value)
                  setPage(1)
                }}
                placeholder={t('Action (e.g. agent.fund)')}
              />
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
        </SheetContent>
      </Sheet>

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

interface ReservedPrefixesDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
}

export function ReservedPrefixesDialog(props: ReservedPrefixesDialogProps) {
  const { t } = useTranslation()
  const query = useQuery({
    queryKey: AGENT_QUERY_KEYS.adminReservedPrefixes,
    queryFn: getAdminReservedPrefixes,
    enabled: props.open,
  })

  return (
    <Dialog
      open={props.open}
      onOpenChange={props.onOpenChange}
      title={t('Reserved Subdomain Prefixes')}
      description={t(
        'Read-only blocklist protecting existing production sites and infrastructure subdomains.'
      )}
      contentClassName='sm:max-w-2xl'
      contentHeight='min(65vh, 520px)'
      bodyClassName='space-y-4'
    >
      {query.isLoading && <LoadingState />}
      {!query.isLoading && query.isError && (
        <ErrorState onRetry={() => void query.refetch()} />
      )}
      {!query.isLoading && !query.isError && query.data && (
        <>
          <div className='bg-muted/40 grid gap-2 rounded-lg border p-3 text-xs sm:grid-cols-2'>
            <div>
              <span className='text-muted-foreground'>{t('Root Domain')}: </span>
              <code className='font-mono font-medium'>
                {query.data.root_domain}
              </code>
            </div>
            <div>
              <span className='text-muted-foreground'>
                {t('Primary Domain')}:{' '}
              </span>
              <code className='font-mono font-medium'>
                {query.data.primary_domain}
              </code>
            </div>
          </div>

          <div className='space-y-2'>
            <h4 className='text-sm font-semibold'>
              {t('Environment Configured ({{count}})', {
                count: query.data.env_configured.length,
              })}
            </h4>
            {query.data.env_configured.length === 0 ? (
              <p className='text-muted-foreground text-xs'>
                {t('No additional prefixes configured via AGENT_RESERVED_PREFIXES.')}
              </p>
            ) : (
              <div className='flex flex-wrap gap-1.5'>
                {query.data.env_configured.map((prefix) => (
                  <Badge key={prefix} variant='secondary' className='font-mono'>
                    {prefix}
                  </Badge>
                ))}
              </div>
            )}
          </div>

          <div className='space-y-2'>
            <h4 className='text-sm font-semibold'>
              {t('Built-in Reserved Prefixes ({{count}})', {
                count: query.data.builtin.length,
              })}
            </h4>
            <div className='flex flex-wrap gap-1.5'>
              {query.data.builtin.map((prefix) => (
                <Badge key={prefix} variant='outline' className='font-mono'>
                  {prefix}
                </Badge>
              ))}
            </div>
          </div>
        </>
      )}
    </Dialog>
  )
}
