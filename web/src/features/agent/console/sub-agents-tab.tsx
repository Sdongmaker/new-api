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
import {
  ArrowDownLeft,
  ArrowUpRight,
  Edit3,
  ExternalLink,
  MoreHorizontal,
  Plus,
  RefreshCw,
  Scale,
  Search,
  Tag,
} from 'lucide-react'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { CopyButton } from '@/components/copy-button'
import {
  StaticDataTable,
  type StaticDataTableColumn,
} from '@/components/data-table'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { StatusBadge } from '@/components/status-badge'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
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
import { formatNumber } from '@/lib/format'
import { useAuthStore } from '@/stores/auth-store'

import { getSubAgentReconcile, listSubAgents } from '../api'
import { ReconcilePanel } from '../components/reconcile-panel'
import { ServerPagination } from '../components/server-pagination'
import {
  AGENT_LEVEL,
  AGENT_LEVEL_META,
  AGENT_QUERY_KEYS,
  AGENT_STATUS,
  AGENT_STATUS_META,
} from '../constants'
import {
  extractRootDomainFromSubdomainUrl,
  isSafeHttpsUrl,
  shouldRetryAgentReadQuery,
} from '../lib/helpers'
import { formatRatioNumber } from '../lib/pricing'
import type { SubAgentRow } from '../types'
import {
  CreateSubAgentDialog,
  EditSubAgentDialog,
  SubAgentQuotaDialog,
} from './sub-agent-dialogs'
import { SubAgentWholesaleDrawer } from './sub-agent-wholesale-drawer'

interface AgentSubAgentsTabProps {
  readOnly: boolean
  directSubAgentCount?: number
}

export function AgentSubAgentsTab(props: AgentSubAgentsTabProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const agentInfo = useAuthStore((s) => s.auth.user?.agent_info)

  const parentLevel = agentInfo?.level ?? AGENT_LEVEL.L1
  const allowCreateSubAgent = Boolean(agentInfo?.allow_create_sub_agent)
  const maxSubAgents = agentInfo?.max_sub_agents ?? 0
  const rootDomain = extractRootDomainFromSubdomainUrl(
    agentInfo?.subdomain_url,
    agentInfo?.subdomain_prefix
  )

  const [page, setPage] = useState(1)
  const [pageSize, setPageSize] = useState(20)
  const [keyword, setKeyword] = useState('')
  const [statusFilter, setStatusFilter] = useState('all')
  const debouncedKeyword = useDebounce(keyword, 300)

  const [createOpen, setCreateOpen] = useState(false)
  const [editingSubAgent, setEditingSubAgent] = useState<SubAgentRow | null>(
    null
  )
  const [quotaTarget, setQuotaTarget] = useState<{
    subAgent: SubAgentRow
    mode: 'transfer' | 'recall'
  } | null>(null)
  const [wholesaleTarget, setWholesaleTarget] = useState<SubAgentRow | null>(
    null
  )
  const [reconcileTarget, setReconcileTarget] = useState<SubAgentRow | null>(
    null
  )

  const statusFilterItems = useMemo<Record<string, string>>(
    () => ({
      all: t('All Statuses'),
      [String(AGENT_STATUS.ACTIVE)]: t('Active'),
      [String(AGENT_STATUS.SUSPENDED)]: t('Suspended'),
      [String(AGENT_STATUS.DISABLED)]: t('Disabled'),
    }),
    [t]
  )

  const queryParams = {
    p: page,
    page_size: pageSize,
    status: statusFilter !== 'all' ? Number(statusFilter) : undefined,
    keyword: debouncedKeyword.trim() || undefined,
  }

  const subAgentsQuery = useQuery({
    queryKey: AGENT_QUERY_KEYS.subAgents(queryParams),
    queryFn: () => listSubAgents(queryParams),
    placeholderData: keepPreviousData,
    retry: shouldRetryAgentReadQuery,
  })

  const reconcileQuery = useQuery({
    queryKey: AGENT_QUERY_KEYS.subAgentReconcile(reconcileTarget?.id ?? 0),
    queryFn: () => getSubAgentReconcile(reconcileTarget?.id ?? 0),
    enabled: Boolean(reconcileTarget && reconcileTarget.id > 0),
    retry: shouldRetryAgentReadQuery,
  })

  const currentCount =
    props.directSubAgentCount ??
    (statusFilter === 'all' && !debouncedKeyword.trim()
      ? (subAgentsQuery.data?.total ?? 0)
      : 0)

  const canCreate =
    !props.readOnly &&
    parentLevel < AGENT_LEVEL.L3 &&
    allowCreateSubAgent &&
    currentCount < maxSubAgents

  let createDisabledReason: string | null = null
  if (props.readOnly) {
    createDisabledReason = t('Agent account is paused')
  } else if (!allowCreateSubAgent) {
    createDisabledReason = t('Sub-agent creation is disabled for your account')
  } else if (currentCount >= maxSubAgents) {
    createDisabledReason = t('Sub-agent quota reached ({{used}} / {{max}})', {
      used: currentCount,
      max: maxSubAgents,
    })
  }

  const columns = useMemo<StaticDataTableColumn<SubAgentRow>[]>(
    () => [
      {
        id: 'agent',
        header: t('Sub-Agent'),
        cell: (row) => {
          const levelMeta = AGENT_LEVEL_META[row.level] ?? AGENT_LEVEL_META[2]
          return (
            <div className='min-w-0'>
              <div className='flex items-center gap-1.5'>
                <StatusBadge
                  variant={levelMeta.variant}
                  label={t(levelMeta.labelKey)}
                  copyable={false}
                />
                <span className='font-mono text-xs font-semibold'>
                  {row.code}
                </span>
                <span className='max-w-32 truncate font-medium'>
                  {row.name}
                </span>
              </div>
              <div className='text-muted-foreground text-xs'>
                @{row.username || `#${row.user_id}`}
              </div>
            </div>
          )
        },
      },
      {
        id: 'subdomain',
        header: t('Dedicated Domain'),
        cell: (row) => (
          <div className='flex items-center gap-1'>
            {isSafeHttpsUrl(row.subdomain_url) ? (
              <a
                href={row.subdomain_url}
                target='_blank'
                rel='noopener noreferrer'
                className='bg-muted hover:text-primary inline-flex max-w-44 items-center gap-1 truncate rounded px-1.5 py-0.5 font-mono text-xs underline-offset-2 hover:underline'
              >
                <span className='truncate'>{row.subdomain_url}</span>
                <ExternalLink className='size-3 shrink-0' aria-hidden='true' />
              </a>
            ) : (
              <code className='bg-muted max-w-44 truncate rounded px-1.5 py-0.5 font-mono text-xs'>
                {row.subdomain_url}
              </code>
            )}
            <CopyButton
              value={row.subdomain_url}
              size='sm'
              tooltip={t('Copy domain')}
            />
          </div>
        ),
      },
      {
        id: 'status',
        header: t('Status'),
        cell: (row) => {
          const eff = row.effective_status || row.status
          const isCascaded = eff !== row.status
          const meta = AGENT_STATUS_META[eff]
          let statusLabel = t(meta?.labelKey ?? 'Unknown')
          if (isCascaded) {
            statusLabel =
              eff === AGENT_STATUS.DISABLED
                ? t('Disabled (via Parent)')
                : t('Suspended (via Parent)')
          }
          return (
            <StatusBadge
              variant={meta?.variant ?? 'neutral'}
              label={statusLabel}
              copyable={false}
            />
          )
        },
      },
      {
        id: 'wholesale',
        header: t('Wholesale Ratio'),
        className: 'text-right',
        cellClassName: 'text-right font-mono text-xs tabular-nums',
        cell: (row) => `${formatRatioNumber(row.default_wholesale_ratio)}x`,
      },
      {
        id: 'wallet',
        header: t('Wallet / Recallable'),
        className: 'text-right',
        cellClassName: 'text-right tabular-nums text-xs',
        cell: (row) => (
          <div>
            <div className='font-medium'>
              {formatQuotaWithCurrency(row.wallet_quota, { locale })}
            </div>
            <div className='text-muted-foreground text-[11px]'>
              {t('Recallable')}:{' '}
              {formatQuotaWithCurrency(row.max_recallable_quota, { locale })}
            </div>
          </div>
        ),
      },
      {
        id: 'counts',
        header: t('Customers'),
        className: 'text-right',
        cellClassName: 'text-right tabular-nums text-xs',
        cell: (row) => (
          <div className='flex flex-col items-end gap-1'>
            <span>{formatNumber(row.direct_sub_user_count, locale)}</span>
            {parentLevel === AGENT_LEVEL.L1 && (
              <Badge variant='outline' className='text-[10px] font-normal'>
                {t('L3: {{count}}', {
                  count: formatNumber(row.direct_sub_agent_count, locale),
                })}
              </Badge>
            )}
          </div>
        ),
      },
      {
        id: 'override_profit',
        header: t('Override Profit'),
        className: 'text-right',
        cellClassName: 'text-right tabular-nums text-xs',
        cell: (row) => (
          <div>
            <div className='text-success font-medium'>
              {formatQuotaWithCurrency(row.settled_override_profit, { locale })}
            </div>
            <div className='text-warning text-[11px]'>
              {t('Pending')}:{' '}
              {formatQuotaWithCurrency(row.pending_override_profit, { locale })}
            </div>
          </div>
        ),
      },
      {
        id: 'actions',
        header: t('Actions'),
        className: 'text-right',
        cellClassName: 'text-right',
        cell: (row) => (
          <div className='flex items-center justify-end gap-1'>
            <Button
              type='button'
              size='sm'
              variant='ghost'
              disabled={props.readOnly}
              onClick={() =>
                setQuotaTarget({ subAgent: row, mode: 'transfer' })
              }
            >
              <ArrowUpRight className='size-3.5' aria-hidden='true' />
              {t('Allocate')}
            </Button>
            <Button
              type='button'
              size='sm'
              variant='ghost'
              disabled={props.readOnly}
              onClick={() => setQuotaTarget({ subAgent: row, mode: 'recall' })}
            >
              <ArrowDownLeft className='size-3.5' aria-hidden='true' />
              {t('Recall')}
            </Button>
            <DropdownMenu>
              <DropdownMenuTrigger
                render={
                  <Button
                    type='button'
                    size='icon'
                    variant='ghost'
                    aria-label={t('More actions')}
                    title={t('More actions')}
                  />
                }
              >
                <MoreHorizontal className='size-4' aria-hidden='true' />
              </DropdownMenuTrigger>
              <DropdownMenuContent align='end'>
                <DropdownMenuItem onClick={() => setWholesaleTarget(row)}>
                  <Tag className='size-3.5' aria-hidden='true' />
                  {t('Wholesale Price')}
                </DropdownMenuItem>
                <DropdownMenuItem
                  disabled={props.readOnly}
                  onClick={() => setEditingSubAgent(row)}
                >
                  <Edit3 className='size-3.5' aria-hidden='true' />
                  {t('Edit')}
                </DropdownMenuItem>
                <DropdownMenuItem onClick={() => setReconcileTarget(row)}>
                  <Scale className='size-3.5' aria-hidden='true' />
                  {t('Reconcile')}
                </DropdownMenuItem>
              </DropdownMenuContent>
            </DropdownMenu>
          </div>
        ),
      },
    ],
    [locale, parentLevel, props.readOnly, t]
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
                placeholder={t('Search name, code, or prefix...')}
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
                <SelectItem value={String(AGENT_STATUS.ACTIVE)}>
                  {t('Active')}
                </SelectItem>
                <SelectItem value={String(AGENT_STATUS.SUSPENDED)}>
                  {t('Suspended')}
                </SelectItem>
                <SelectItem value={String(AGENT_STATUS.DISABLED)}>
                  {t('Disabled')}
                </SelectItem>
              </SelectContent>
            </Select>

            <Button
              type='button'
              variant='outline'
              size='sm'
              onClick={() => void subAgentsQuery.refetch()}
              disabled={subAgentsQuery.isFetching}
            >
              <RefreshCw
                className={
                  subAgentsQuery.isFetching
                    ? 'size-3.5 animate-spin'
                    : 'size-3.5'
                }
                aria-hidden='true'
              />
              {t('Refresh')}
            </Button>
          </div>

          <div className='flex flex-wrap items-center gap-2'>
            {allowCreateSubAgent && (
              <Badge variant='secondary' className='font-mono text-xs tabular-nums'>
                {t('Quota: {{used}} / {{max}}', {
                  used: formatNumber(currentCount, locale),
                  max: formatNumber(maxSubAgents, locale),
                })}
              </Badge>
            )}
            <Button
              type='button'
              size='sm'
              disabled={!canCreate}
              title={createDisabledReason ?? undefined}
              onClick={() => setCreateOpen(true)}
            >
              <Plus className='size-4' aria-hidden='true' />
              {t('Create Sub-Agent')}
            </Button>
          </div>
        </div>

        {createDisabledReason && !props.readOnly && (
          <p className='text-muted-foreground text-xs'>{createDisabledReason}</p>
        )}

        {subAgentsQuery.isLoading && <LoadingState />}
        {!subAgentsQuery.isLoading && subAgentsQuery.isError && (
          <ErrorState onRetry={() => void subAgentsQuery.refetch()} />
        )}
        {!subAgentsQuery.isLoading && !subAgentsQuery.isError && (
          <div
            className={
              subAgentsQuery.isPlaceholderData
                ? 'space-y-4 opacity-60 transition-opacity'
                : 'space-y-4'
            }
          >
            <p className='text-muted-foreground text-xs md:hidden'>
              {t('Swipe horizontally to view wallet balances and sub-agent actions')}
            </p>
            <StaticDataTable
              columns={columns}
              data={subAgentsQuery.data?.items ?? []}
              getRowKey={(row) => row.id}
              emptyContent={t('No sub-agents found')}
            />
            <ServerPagination
              page={page}
              pageSize={pageSize}
              total={subAgentsQuery.data?.total ?? 0}
              onPageChange={setPage}
              onPageSizeChange={setPageSize}
            />
          </div>
        )}
      </div>

      <CreateSubAgentDialog
        open={createOpen}
        onOpenChange={setCreateOpen}
        parentLevel={parentLevel}
        parentMaxSubAgents={maxSubAgents}
        rootDomain={rootDomain}
      />

      <EditSubAgentDialog
        open={Boolean(editingSubAgent)}
        onOpenChange={(open) => {
          if (!open) setEditingSubAgent(null)
        }}
        subAgent={editingSubAgent}
        parentLevel={parentLevel}
        parentMaxSubAgents={maxSubAgents}
      />

      <SubAgentQuotaDialog
        open={Boolean(quotaTarget)}
        onOpenChange={(open) => {
          if (!open) setQuotaTarget(null)
        }}
        subAgent={quotaTarget?.subAgent ?? null}
        mode={quotaTarget?.mode ?? 'transfer'}
      />

      <SubAgentWholesaleDrawer
        open={Boolean(wholesaleTarget)}
        onOpenChange={(open) => {
          if (!open) setWholesaleTarget(null)
        }}
        subAgent={wholesaleTarget}
        readOnly={props.readOnly}
      />

      <Sheet
        open={Boolean(reconcileTarget)}
        onOpenChange={(open) => {
          if (!open) setReconcileTarget(null)
        }}
      >
        <SheetContent side='right' className='w-full sm:max-w-3xl'>
          <SheetHeader>
            <SheetTitle>{t('Sub-Agent Reconciliation Report')}</SheetTitle>
            <SheetDescription>
              {reconcileTarget
                ? `${reconcileTarget.name} (${reconcileTarget.code})`
                : ''}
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
                <ReconcilePanel
                  report={reconcileQuery.data}
                  actions={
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
                  }
                />
              )}
          </div>
        </SheetContent>
      </Sheet>
    </>
  )
}
