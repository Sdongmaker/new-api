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
  keepPreviousData,
  useMutation,
  useQuery,
  useQueryClient,
} from '@tanstack/react-query'
import {
  ArrowDownLeft,
  ArrowUpRight,
  Ban,
  CheckCircle2,
  Edit3,
  FileText,
  KeyRound,
  Plus,
  RefreshCw,
  Search,
} from 'lucide-react'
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
import { useDebounce } from '@/hooks/use-debounce'
import { toIntlLocale } from '@/i18n/languages'
import { formatQuotaWithCurrency } from '@/lib/currency'
import { formatNumber } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'

import {
  listAgentPricingTemplates,
  listAgentSubUsers,
  updateAgentSubUser,
} from '../api'
import { ServerPagination } from '../components/server-pagination'
import {
  AGENT_QUERY_KEYS,
  SUB_USER_STATUS,
  SUB_USER_STATUS_META,
} from '../constants'
import {
  formatTemplateDisplayName,
  shouldRetryAgentReadQuery,
} from '../lib/helpers'
import type { AgentSubUserRow } from '../types'
import {
  SubUserFormDialog,
  SubUserLogsDrawer,
  SubUserQuotaDialog,
  SubUserResetPasswordDialog,
} from './sub-user-dialogs'

interface AgentSubUsersTabProps {
  readOnly: boolean
}

export function AgentSubUsersTab(props: AgentSubUsersTabProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const queryClient = useQueryClient()

  const [page, setPage] = useState(1)
  const [pageSize, setPageSize] = useState(20)
  const [keyword, setKeyword] = useState('')
  const [statusFilter, setStatusFilter] = useState('all')
  const [templateFilter, setTemplateFilter] = useState('all')
  const debouncedKeyword = useDebounce(keyword, 300)

  const [formOpen, setFormOpen] = useState(false)
  const [editingSub, setEditingSub] = useState<AgentSubUserRow | null>(null)
  const [quotaTarget, setQuotaTarget] = useState<{
    sub: AgentSubUserRow
    mode: 'transfer' | 'recall'
  } | null>(null)
  const [resetTarget, setResetTarget] = useState<AgentSubUserRow | null>(null)
  const [logsTarget, setLogsTarget] = useState<AgentSubUserRow | null>(null)
  const [toggleTarget, setToggleTarget] = useState<AgentSubUserRow | null>(null)

  const { data: templates = [] } = useQuery({
    queryKey: AGENT_QUERY_KEYS.pricingTemplates,
    queryFn: listAgentPricingTemplates,
    retry: shouldRetryAgentReadQuery,
  })

  const templateNameMap = useMemo(() => {
    const map = new Map<number, string>()
    for (const tpl of templates) {
      map.set(tpl.id, formatTemplateDisplayName(tpl.name, t))
    }
    return map
  }, [t, templates])

  const statusFilterItems = useMemo<Record<string, string>>(
    () => ({
      all: t('All Statuses'),
      [String(SUB_USER_STATUS.ACTIVE)]: t('Active'),
      [String(SUB_USER_STATUS.DISABLED)]: t('Frozen'),
    }),
    [t]
  )

  const templateFilterItems = useMemo<Record<string, string>>(() => {
    const items: Record<string, string> = { all: t('All Templates') }
    for (const tpl of templates) {
      items[String(tpl.id)] = formatTemplateDisplayName(tpl.name, t)
    }
    return items
  }, [t, templates])

  const queryParams = {
    p: page,
    page_size: pageSize,
    status: statusFilter !== 'all' ? Number(statusFilter) : undefined,
    pricing_template_id:
      templateFilter !== 'all' ? Number(templateFilter) : undefined,
    keyword: debouncedKeyword.trim() || undefined,
  }

  const subUsersQuery = useQuery({
    queryKey: AGENT_QUERY_KEYS.subUsers(queryParams),
    queryFn: () => listAgentSubUsers(queryParams),
    placeholderData: keepPreviousData,
    retry: shouldRetryAgentReadQuery,
  })

  const toggleStatusMutation = useMutation({
    mutationFn: async (sub: AgentSubUserRow) => {
      const nextStatus =
        sub.status === SUB_USER_STATUS.ACTIVE
          ? SUB_USER_STATUS.DISABLED
          : SUB_USER_STATUS.ACTIVE
      return updateAgentSubUser(sub.user_id, { status: nextStatus })
    },
    meta: { errorToast: false },
    onSuccess: () => {
      toast.success(t('Customer status updated'))
      setToggleTarget(null)
      void queryClient.invalidateQueries({ queryKey: AGENT_QUERY_KEYS.all })
    },
    onError: (err) => {
      handleServerError(err, t('Failed to update customer status'))
    },
  })

  const columns = useMemo<StaticDataTableColumn<AgentSubUserRow>[]>(
    () => [
      {
        id: 'user',
        header: t('Customer'),
        cell: (row) => (
          <div className='min-w-0'>
            <div className='flex items-center gap-1.5'>
              <span className='font-medium'>{row.username}</span>
              <Badge variant='outline' className='text-[10px]'>
                {row.source === 'self_register'
                  ? t('Self-Reg')
                  : t('Manually Created')}
              </Badge>
            </div>
            <div className='text-muted-foreground truncate text-xs'>
              #{row.user_id}
              {row.email ? ` · ${row.email}` : ''}
              {row.remark ? ` · ${row.remark}` : ''}
            </div>
          </div>
        ),
      },
      {
        id: 'status',
        header: t('Status'),
        cell: (row) => {
          const meta = SUB_USER_STATUS_META[row.status]
          return (
            <StatusBadge
              variant={meta?.variant ?? 'neutral'}
              label={t(meta?.labelKey ?? 'Unknown')}
              copyable={false}
            />
          )
        },
      },
      {
        id: 'template',
        header: t('Pricing Template'),
        cellClassName: 'text-xs',
        cell: (row) =>
          row.pricing_template_id > 0
            ? (templateNameMap.get(row.pricing_template_id) ??
              `#${row.pricing_template_id}`)
            : t('Default'),
      },
      {
        id: 'balance',
        header: t('Balance / Used'),
        className: 'text-right',
        cellClassName: 'text-right tabular-nums text-xs',
        cell: (row) => (
          <div>
            <div className='font-medium'>
              {formatQuotaWithCurrency(row.quota, { locale })}
            </div>
            <div className='text-muted-foreground'>
              {t('Used')}: {formatQuotaWithCurrency(row.used_quota, { locale })}
            </div>
          </div>
        ),
      },
      {
        id: 'limits',
        header: t('Daily / Total Limit'),
        className: 'text-right',
        cellClassName: 'text-right tabular-nums text-xs',
        cell: (row) => (
          <div>
            <div>
              {row.daily_quota_limit > 0
                ? formatQuotaWithCurrency(row.daily_quota_limit, { locale })
                : t('Unlimited')}
            </div>
            <div className='text-muted-foreground'>
              {row.total_quota_limit > 0
                ? formatQuotaWithCurrency(row.total_quota_limit, { locale })
                : t('Unlimited')}
            </div>
          </div>
        ),
      },
      {
        id: 'requests',
        header: t('Requests'),
        className: 'text-right',
        cellClassName: 'text-right tabular-nums text-xs',
        cell: (row) => formatNumber(row.request_count, locale),
      },
      {
        id: 'actions',
        header: t('Actions'),
        className: 'text-right',
        cellClassName: 'text-right',
        cell: (row) => {
          const isActive = row.status === SUB_USER_STATUS.ACTIVE
          return (
            <div className='flex flex-wrap items-center justify-end gap-1'>
              <Button
                type='button'
                size='sm'
                variant='ghost'
                disabled={props.readOnly}
                onClick={() => setQuotaTarget({ sub: row, mode: 'transfer' })}
              >
                <ArrowUpRight className='size-3.5' aria-hidden='true' />
                {t('Allocate Quota')}
              </Button>
              <Button
                type='button'
                size='sm'
                variant='ghost'
                disabled={props.readOnly}
                onClick={() => setQuotaTarget({ sub: row, mode: 'recall' })}
              >
                <ArrowDownLeft className='size-3.5' aria-hidden='true' />
                {t('Recall')}
              </Button>
              <Button
                type='button'
                size='sm'
                variant='ghost'
                disabled={props.readOnly}
                onClick={() => {
                  setEditingSub(row)
                  setFormOpen(true)
                }}
              >
                <Edit3 className='size-3.5' aria-hidden='true' />
                {t('Policy')}
              </Button>
              <Button
                type='button'
                size='icon'
                variant='ghost'
                disabled={props.readOnly}
                title={t('Reset Password')}
                aria-label={t('Reset Password')}
                onClick={() => setResetTarget(row)}
              >
                <KeyRound className='size-3.5' />
              </Button>
              <Button
                type='button'
                size='icon'
                variant='ghost'
                title={t('Consumption Logs')}
                aria-label={t('Consumption Logs')}
                onClick={() => setLogsTarget(row)}
              >
                <FileText className='size-3.5' />
              </Button>
              <Button
                type='button'
                size='icon'
                variant='ghost'
                disabled={props.readOnly}
                title={isActive ? t('Freeze Customer') : t('Enable Customer')}
                aria-label={
                  isActive ? t('Freeze Customer') : t('Enable Customer')
                }
                onClick={() => setToggleTarget(row)}
              >
                {isActive ? (
                  <Ban className='text-destructive size-3.5' />
                ) : (
                  <CheckCircle2 className='text-success size-3.5' />
                )}
              </Button>
            </div>
          )
        },
      },
    ],
    [locale, props.readOnly, t, templateNameMap]
  )

  return (
    <>
      <div className='space-y-4'>
        <div className='flex flex-wrap items-center justify-between gap-2'>
          <div className='flex flex-wrap items-center gap-2'>
            <div className='relative w-60'>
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
                placeholder={t('Search username or remark...')}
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
              <SelectTrigger className='w-36'>
                <SelectValue>
                  {statusFilterItems[statusFilter] ?? t('All Statuses')}
                </SelectValue>
              </SelectTrigger>
              <SelectContent>
                <SelectItem value='all'>{t('All Statuses')}</SelectItem>
                <SelectItem value={String(SUB_USER_STATUS.ACTIVE)}>
                  {t('Active')}
                </SelectItem>
                <SelectItem value={String(SUB_USER_STATUS.DISABLED)}>
                  {t('Frozen')}
                </SelectItem>
              </SelectContent>
            </Select>

            <Select
              value={templateFilter}
              items={templateFilterItems}
              onValueChange={(v) => {
                if (!v) return
                setTemplateFilter(v)
                setPage(1)
              }}
            >
              <SelectTrigger className='w-44'>
                <SelectValue>
                  {templateFilterItems[templateFilter] ?? t('All Templates')}
                </SelectValue>
              </SelectTrigger>
              <SelectContent>
                <SelectItem value='all'>{t('All Templates')}</SelectItem>
                {templates.map((tpl) => (
                  <SelectItem key={tpl.id} value={String(tpl.id)}>
                    {formatTemplateDisplayName(tpl.name, t)}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>

            <Button
              type='button'
              variant='outline'
              size='sm'
              onClick={() => void subUsersQuery.refetch()}
              disabled={subUsersQuery.isFetching}
            >
              <RefreshCw
                className={
                  subUsersQuery.isFetching ? 'size-3.5 animate-spin' : 'size-3.5'
                }
                aria-hidden='true'
              />
              {t('Refresh')}
            </Button>
          </div>

          <Button
            type='button'
            size='sm'
            disabled={props.readOnly}
            onClick={() => {
              setEditingSub(null)
              setFormOpen(true)
            }}
          >
            <Plus className='size-4' aria-hidden='true' />
            {t('Create Customer')}
          </Button>
        </div>

        {subUsersQuery.isLoading && <LoadingState />}
        {!subUsersQuery.isLoading && subUsersQuery.isError && (
          <ErrorState onRetry={() => void subUsersQuery.refetch()} />
        )}
        {!subUsersQuery.isLoading && !subUsersQuery.isError && (
          <div
            className={
              subUsersQuery.isPlaceholderData
                ? 'space-y-4 opacity-60 transition-opacity'
                : 'space-y-4'
            }
          >
            <p className='text-muted-foreground text-xs md:hidden'>
              {t('Swipe horizontally to view limits and customer actions')}
            </p>
            <StaticDataTable
              columns={columns}
              data={subUsersQuery.data?.items ?? []}
              getRowKey={(row) => row.user_id}
              emptyContent={t('No customers found')}
            />
            <ServerPagination
              page={page}
              pageSize={pageSize}
              total={subUsersQuery.data?.total ?? 0}
              onPageChange={setPage}
              onPageSizeChange={setPageSize}
            />
          </div>
        )}
      </div>

      <SubUserFormDialog
        open={formOpen}
        onOpenChange={setFormOpen}
        subUser={editingSub}
        templates={templates}
      />

      <SubUserQuotaDialog
        open={Boolean(quotaTarget)}
        onOpenChange={(open) => {
          if (!open) setQuotaTarget(null)
        }}
        subUser={quotaTarget?.sub ?? null}
        mode={quotaTarget?.mode ?? 'transfer'}
      />

      <SubUserResetPasswordDialog
        open={Boolean(resetTarget)}
        onOpenChange={(open) => {
          if (!open) setResetTarget(null)
        }}
        subUser={resetTarget}
      />

      <SubUserLogsDrawer
        open={Boolean(logsTarget)}
        onOpenChange={(open) => {
          if (!open) setLogsTarget(null)
        }}
        subUser={logsTarget}
      />

      <ConfirmDialog
        open={Boolean(toggleTarget)}
        onOpenChange={(open) => {
          if (!open) setToggleTarget(null)
        }}
        title={
          toggleTarget?.status === SUB_USER_STATUS.ACTIVE
            ? t('Freeze Customer')
            : t('Enable Customer')
        }
        desc={
          toggleTarget?.status === SUB_USER_STATUS.ACTIVE
            ? t(
                'Freezing @{{username}} blocks login and API calls until re-enabled.',
                { username: toggleTarget?.username ?? '' }
              )
            : t('Re-enable @{{username}} to restore login and API access.', {
                username: toggleTarget?.username ?? '',
              })
        }
        destructive={toggleTarget?.status === SUB_USER_STATUS.ACTIVE}
        confirmText={
          toggleTarget?.status === SUB_USER_STATUS.ACTIVE
            ? t('Freeze')
            : t('Enable')
        }
        isLoading={toggleStatusMutation.isPending}
        handleConfirm={() => {
          if (toggleTarget) toggleStatusMutation.mutate(toggleTarget)
        }}
      />
    </>
  )
}
