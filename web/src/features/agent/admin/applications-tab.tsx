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
import { Check, RefreshCw, Search, X } from 'lucide-react'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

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
import { formatTimestampToDate } from '@/lib/format'

import { listAdminAgentApplications } from '../api'
import { ServerPagination } from '../components/server-pagination'
import {
  AGENT_APPLICATION_STATUS,
  AGENT_APPLICATION_STATUS_META,
  AGENT_QUERY_KEYS,
} from '../constants'
import { shouldRetryAgentReadQuery } from '../lib/helpers'
import type { AgentApplicationRow } from '../types'
import { ApproveApplicationDialog } from './approve-application-dialog'
import { RejectApplicationDialog } from './reject-application-dialog'

interface AdminAgentApplicationsTabProps {
  isRoot: boolean
}

export function AdminAgentApplicationsTab(
  props: AdminAgentApplicationsTabProps
) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)

  const [page, setPage] = useState(1)
  const [pageSize, setPageSize] = useState(20)
  const [statusFilter, setStatusFilter] = useState<string>('all')
  const [keyword, setKeyword] = useState('')
  const debouncedKeyword = useDebounce(keyword, 300)

  const [approvingApp, setApprovingApp] =
    useState<AgentApplicationRow | null>(null)
  const [rejectingApp, setRejectingApp] =
    useState<AgentApplicationRow | null>(null)

  const queryParams = {
    p: page,
    page_size: pageSize,
    status: statusFilter !== 'all' ? statusFilter : undefined,
    keyword: debouncedKeyword.trim() || undefined,
  }

  const statusFilterItems = useMemo<Record<string, string>>(
    () => ({
      all: t('All Statuses'),
      [AGENT_APPLICATION_STATUS.PENDING]: t('Pending Review'),
      [AGENT_APPLICATION_STATUS.APPROVED]: t('Approved'),
      [AGENT_APPLICATION_STATUS.REJECTED]: t('Rejected'),
      [AGENT_APPLICATION_STATUS.WITHDRAWN]: t('Withdrawn'),
    }),
    [t]
  )

  const listQuery = useQuery({
    queryKey: AGENT_QUERY_KEYS.adminApplications(queryParams),
    queryFn: () => listAdminAgentApplications(queryParams),
    placeholderData: keepPreviousData,
    retry: shouldRetryAgentReadQuery,
  })

  const columns = useMemo<StaticDataTableColumn<AgentApplicationRow>[]>(() => {
    const baseColumns: StaticDataTableColumn<AgentApplicationRow>[] = [
      {
        id: 'applicant',
        header: t('Applicant'),
        cell: (row) => (
          <div className='min-w-0'>
            <div className='font-medium'>
              @{row.username || `#${row.user_id}`}
            </div>
            <div className='text-muted-foreground text-xs tabular-nums'>
              {t('Balance')}:{' '}
              {formatQuotaWithCurrency(row.user_quota, { locale })}
            </div>
          </div>
        ),
      },
      {
        id: 'desired',
        header: t('Desired Name & Prefix'),
        cell: (row) => {
          const conflicts =
            row.status === AGENT_APPLICATION_STATUS.PENDING
              ? row.conflicts
              : undefined
          const hasAnyConflict = Boolean(
            conflicts?.prefix || conflicts?.name || conflicts?.brand_name
          )
          return (
            <div className='min-w-0 space-y-1'>
              <div className='truncate font-medium'>{row.desired_name}</div>
              {row.desired_brand_name &&
                row.desired_brand_name !== row.desired_name && (
                  <div className='text-muted-foreground truncate text-xs'>
                    {t('Brand')}: {row.desired_brand_name}
                  </div>
                )}
              <code className='bg-muted rounded px-1.5 py-0.5 font-mono text-xs'>
                {row.desired_prefix}
              </code>
              {hasAnyConflict && (
                <div className='flex flex-wrap gap-1 pt-0.5'>
                  {conflicts?.prefix && (
                    <StatusBadge
                      variant='danger'
                      label={t('Prefix conflict')}
                      copyable={false}
                    />
                  )}
                  {conflicts?.name && (
                    <StatusBadge
                      variant='danger'
                      label={t('Name conflict')}
                      copyable={false}
                    />
                  )}
                  {conflicts?.brand_name && (
                    <StatusBadge
                      variant='danger'
                      label={t('Brand conflict')}
                      copyable={false}
                    />
                  )}
                </div>
              )}
            </div>
          )
        },
      },
      {
        id: 'contact',
        header: t('Contact & Description'),
        cell: (row) => (
          <div className='max-w-xs space-y-0.5 text-xs'>
            <div className='font-medium break-all'>{row.contact_info}</div>
            {row.apply_reason && (
              <p className='text-muted-foreground line-clamp-2 whitespace-pre-wrap'>
                {row.apply_reason}
              </p>
            )}
          </div>
        ),
      },
      {
        id: 'status',
        header: t('Status'),
        cell: (row) => {
          const meta = AGENT_APPLICATION_STATUS_META[row.status]
          return (
            <div className='space-y-1'>
              <StatusBadge
                variant={meta?.variant ?? 'neutral'}
                label={t(meta?.labelKey ?? row.status)}
                copyable={false}
              />
              {row.review_remark && (
                <div className='text-muted-foreground max-w-44 truncate text-xs'>
                  {row.review_remark}
                </div>
              )}
            </div>
          )
        },
      },
      {
        id: 'created_at',
        header: t('Submitted At'),
        cellClassName: 'text-xs tabular-nums whitespace-nowrap',
        cell: (row) => {
          const cooldownUntil = row.cooldown_until ?? 0
          const showCooldown =
            row.status === AGENT_APPLICATION_STATUS.REJECTED &&
            cooldownUntil > 0
          const cooldownExpired =
            showCooldown && cooldownUntil <= Math.floor(Date.now() / 1000)
          return (
            <div>
              <div>{formatTimestampToDate(row.created_at)}</div>
              {row.reviewed_at > 0 && (
                <div className='text-muted-foreground'>
                  {t('Reviewed')}: {formatTimestampToDate(row.reviewed_at)}
                </div>
              )}
              {showCooldown && (
                <div
                  className={
                    cooldownExpired
                      ? 'text-muted-foreground/70'
                      : 'text-warning font-medium'
                  }
                >
                  {cooldownExpired
                    ? t('Cooldown ended')
                    : t('Cooldown until')}
                  : {formatTimestampToDate(cooldownUntil)}
                </div>
              )}
            </div>
          )
        },
      },
    ]

    if (props.isRoot) {
      baseColumns.push({
        id: 'actions',
        header: t('Actions'),
        className: 'text-right',
        cellClassName: 'text-right',
        cell: (row) => {
          if (row.status !== AGENT_APPLICATION_STATUS.PENDING) {
            return (
              <span className='text-muted-foreground text-xs'>
                {row.approved_agent_code || '-'}
              </span>
            )
          }
          return (
            <div className='flex items-center justify-end gap-1'>
              <Button
                type='button'
                size='sm'
                variant='default'
                onClick={() => setApprovingApp(row)}
              >
                <Check className='size-3.5' aria-hidden='true' />
                {t('Approve')}
              </Button>
              <Button
                type='button'
                size='sm'
                variant='outline'
                onClick={() => setRejectingApp(row)}
              >
                <X className='size-3.5' aria-hidden='true' />
                {t('Reject')}
              </Button>
            </div>
          )
        },
      })
    }

    return baseColumns
  }, [locale, props.isRoot, t])

  return (
    <>
      <div className='space-y-4'>
        <div className='flex flex-wrap items-center gap-2'>
          <div className='relative w-full max-w-xs'>
            <Search
              className='text-muted-foreground pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2'
              aria-hidden='true'
            />
            <Input
              className='pl-8'
              value={keyword}
              onChange={(e) => {
                setKeyword(e.target.value)
                setPage(1)
              }}
              placeholder={t('Search applicant, brand, prefix, or contact...')}
            />
          </div>

          <Select
            value={statusFilter}
            items={statusFilterItems}
            onValueChange={(v) => {
              if (!v) return
              setStatusFilter(v)
              setPage(1)
            }}
          >
            <SelectTrigger className='w-44'>
              <SelectValue>
                {statusFilterItems[statusFilter] ?? t('All Statuses')}
              </SelectValue>
            </SelectTrigger>
            <SelectContent>
              <SelectItem value='all'>{t('All Statuses')}</SelectItem>
              <SelectItem value={AGENT_APPLICATION_STATUS.PENDING}>
                {t('Pending Review')}
              </SelectItem>
              <SelectItem value={AGENT_APPLICATION_STATUS.APPROVED}>
                {t('Approved')}
              </SelectItem>
              <SelectItem value={AGENT_APPLICATION_STATUS.REJECTED}>
                {t('Rejected')}
              </SelectItem>
              <SelectItem value={AGENT_APPLICATION_STATUS.WITHDRAWN}>
                {t('Withdrawn')}
              </SelectItem>
            </SelectContent>
          </Select>

          <Button
            type='button'
            variant='outline'
            size='sm'
            onClick={() => void listQuery.refetch()}
            disabled={listQuery.isFetching}
          >
            <RefreshCw
              className={
                listQuery.isFetching ? 'size-3.5 animate-spin' : 'size-3.5'
              }
              aria-hidden='true'
            />
            {t('Refresh')}
          </Button>
        </div>

        {listQuery.isLoading && <LoadingState />}
        {!listQuery.isLoading && listQuery.isError && (
          <ErrorState onRetry={() => void listQuery.refetch()} />
        )}
        {!listQuery.isLoading && !listQuery.isError && (
          <div
            className={
              listQuery.isPlaceholderData
                ? 'space-y-4 opacity-60 transition-opacity'
                : 'space-y-4'
            }
          >
            <StaticDataTable
              columns={columns}
              data={listQuery.data?.items ?? []}
              getRowKey={(row) => row.id}
              emptyContent={t('No agent applications found')}
            />
            <ServerPagination
              page={page}
              pageSize={pageSize}
              total={listQuery.data?.total ?? 0}
              onPageChange={setPage}
              onPageSizeChange={setPageSize}
            />
          </div>
        )}
      </div>

      <ApproveApplicationDialog
        open={Boolean(approvingApp)}
        onOpenChange={(open) => {
          if (!open) setApprovingApp(null)
        }}
        application={approvingApp}
      />

      <RejectApplicationDialog
        open={Boolean(rejectingApp)}
        onOpenChange={(open) => {
          if (!open) setRejectingApp(null)
        }}
        application={rejectingApp}
      />
    </>
  )
}
