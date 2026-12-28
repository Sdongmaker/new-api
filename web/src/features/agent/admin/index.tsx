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
  ClipboardList,
  Edit3,
  MoreHorizontal,
  Plus,
  RefreshCw,
  RotateCcw,
  Scale,
  Search,
  ShieldBan,
  Tag,
  Wallet,
} from 'lucide-react'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { CopyButton } from '@/components/copy-button'
import {
  StaticDataTable,
  type StaticDataTableColumn,
} from '@/components/data-table'
import { ErrorState } from '@/components/error-state'
import { SectionPageLayout } from '@/components/layout'
import { LoadingState } from '@/components/loading-state'
import { StatusBadge } from '@/components/status-badge'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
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
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { useDebounce } from '@/hooks/use-debounce'
import { toIntlLocale } from '@/i18n/languages'
import { formatQuotaWithCurrency } from '@/lib/currency'
import { formatNumber } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import {
  listAdminAgentApplications,
  listAdminAgents,
  updateAdminAgent,
} from '../api'
import { ServerPagination } from '../components/server-pagination'
import {
  AGENT_APPLICATION_STATUS,
  AGENT_LEVEL,
  AGENT_LEVEL_META,
  AGENT_QUERY_KEYS,
  AGENT_STATUS,
  AGENT_STATUS_META,
} from '../constants'
import { shouldRetryAgentReadQuery } from '../lib/helpers'
import { formatRatioNumber } from '../lib/pricing'
import type { AdminAgentSummary } from '../types'
import { AgentFormDialog } from './agent-form-dialog'
import { AgentFundDialog } from './agent-fund-dialog'
import { AdminAgentApplicationsTab } from './applications-tab'
import {
  AdminAuditLogsDrawer,
  ReservedPrefixesDialog,
} from './audit-logs-drawer'
import { AdminReconcileDrawer } from './reconcile-drawer'
import { WholesaleRulesDrawer } from './wholesale-rules-drawer'

export function AdminAgentsPage() {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const queryClient = useQueryClient()
  const userRole = useAuthStore((s) => s.auth.user?.role ?? ROLE.GUEST)
  const isRoot = userRole >= ROLE.SUPER_ADMIN

  const [activeTab, setActiveTab] = useState<'agents' | 'applications'>(
    'agents'
  )
  const [page, setPage] = useState(1)
  const [pageSize, setPageSize] = useState(20)
  const [keyword, setKeyword] = useState('')
  const [statusFilter, setStatusFilter] = useState<string>('all')
  const [levelFilter, setLevelFilter] = useState<string>('all')
  const debouncedKeyword = useDebounce(keyword, 300)

  const [formOpen, setFormOpen] = useState(false)
  const [editingAgent, setEditingAgent] = useState<AdminAgentSummary | null>(
    null
  )
  const [fundingAgent, setFundingAgent] = useState<AdminAgentSummary | null>(
    null
  )
  const [wholesaleAgent, setWholesaleAgent] =
    useState<AdminAgentSummary | null>(null)
  const [reconcileAgent, setReconcileAgent] =
    useState<AdminAgentSummary | null>(null)
  const [resetPortalAgent, setResetPortalAgent] =
    useState<AdminAgentSummary | null>(null)
  const [auditOpen, setAuditOpen] = useState(false)
  const [reservedOpen, setReservedOpen] = useState(false)

  const resetPortalMutation = useMutation({
    mutationFn: (agentId: number) =>
      updateAdminAgent(agentId, { reset_portal_config: true }),
    meta: { errorToast: false },
    onSuccess: () => {
      toast.success(t('Agent portal appearance reset to default'))
      setResetPortalAgent(null)
      void queryClient.invalidateQueries({ queryKey: AGENT_QUERY_KEYS.all })
    },
    onError: (err) => {
      handleServerError(err, t('Failed to reset portal appearance'))
    },
  })

  const queryParams = {
    p: page,
    page_size: pageSize,
    status: statusFilter !== 'all' ? Number(statusFilter) : undefined,
    level: levelFilter !== 'all' ? Number(levelFilter) : undefined,
    keyword: debouncedKeyword.trim() || undefined,
  }

  const listQuery = useQuery({
    queryKey: AGENT_QUERY_KEYS.adminList(queryParams),
    queryFn: () => listAdminAgents(queryParams),
    enabled: activeTab === 'agents',
    placeholderData: keepPreviousData,
    retry: shouldRetryAgentReadQuery,
  })

  const piggybackedPendingCount = listQuery.data?.pending_applications_count
  const needsFallbackPendingBadge =
    activeTab !== 'agents' ||
    (listQuery.isSuccess && piggybackedPendingCount === undefined)

  const pendingBadgeQuery = useQuery({
    queryKey: AGENT_QUERY_KEYS.adminApplicationsPendingCount,
    queryFn: () =>
      listAdminAgentApplications({
        p: 1,
        page_size: 1,
        status: AGENT_APPLICATION_STATUS.PENDING,
      }),
    enabled: needsFallbackPendingBadge,
    retry: shouldRetryAgentReadQuery,
  })

  const fallbackPendingCount = pendingBadgeQuery.data?.pending_count
  let pendingApplicationsCount = 0
  if (
    piggybackedPendingCount !== undefined &&
    fallbackPendingCount !== undefined
  ) {
    pendingApplicationsCount =
      pendingBadgeQuery.dataUpdatedAt > listQuery.dataUpdatedAt
        ? fallbackPendingCount
        : piggybackedPendingCount
  } else {
    pendingApplicationsCount =
      piggybackedPendingCount ?? fallbackPendingCount ?? 0
  }

  const statusFilterItems = useMemo<Record<string, string>>(
    () => ({
      all: t('All Statuses'),
      [String(AGENT_STATUS.ACTIVE)]: t('Active'),
      [String(AGENT_STATUS.SUSPENDED)]: t('Suspended'),
      [String(AGENT_STATUS.DISABLED)]: t('Disabled'),
    }),
    [t]
  )

  const levelFilterItems = useMemo<Record<string, string>>(
    () => ({
      all: t('All Levels'),
      [String(AGENT_LEVEL.L1)]: t('L1'),
      [String(AGENT_LEVEL.L2)]: t('L2'),
      [String(AGENT_LEVEL.L3)]: t('L3'),
    }),
    [t]
  )

  const columns = useMemo<StaticDataTableColumn<AdminAgentSummary>[]>(
    () => [
      {
        id: 'code',
        header: t('Code / Agent'),
        cell: (row) => {
          const level = row.level ?? AGENT_LEVEL.L1
          const levelMeta = AGENT_LEVEL_META[level] ?? AGENT_LEVEL_META[1]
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
                <span className='max-w-36 truncate font-medium'>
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
        id: 'parent',
        header: t('Parent Agent'),
        cellClassName: 'text-xs',
        cell: (row) => {
          const level = row.level ?? AGENT_LEVEL.L1
          if (level <= 1 || !row.parent_agent_id) {
            return (
              <Badge variant='outline' className='text-[10px] font-normal'>
                {t('Platform')}
              </Badge>
            )
          }
          return (
            <div className='min-w-0'>
              <div className='max-w-28 truncate font-medium'>
                {row.parent_name || `#${row.parent_agent_id}`}
              </div>
              {row.parent_code && (
                <div className='text-muted-foreground font-mono text-[11px]'>
                  {row.parent_code}
                </div>
              )}
            </div>
          )
        },
      },
      {
        id: 'subdomain',
        header: t('Dedicated Domain'),
        cell: (row) => (
          <div className='flex items-center gap-1'>
            <code className='bg-muted max-w-40 truncate rounded px-1.5 py-0.5 text-xs'>
              {row.subdomain_url}
            </code>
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
          const effStatus = row.effective_status ?? row.status
          const isCascaded = effStatus !== row.status
          const meta = AGENT_STATUS_META[effStatus]
          let statusLabel = t(meta?.labelKey ?? 'Unknown')
          if (isCascaded) {
            statusLabel =
              effStatus === AGENT_STATUS.DISABLED
                ? t('Disabled (via Parent)')
                : t('Suspended (via Parent)')
          }
          return (
            <div className='flex flex-col items-start gap-1'>
              <StatusBadge
                variant={meta?.variant ?? 'neutral'}
                label={statusLabel}
                copyable={false}
              />
              {row.allow_sub_online_topup === false && (
                <Badge variant='secondary' className='text-[10px] font-normal'>
                  {t('Online Top-Up Off')}
                </Badge>
              )}
            </div>
          )
        },
      },
      {
        id: 'wallet',
        header: t('Wallet Balance'),
        className: 'text-right',
        cellClassName: 'text-right tabular-nums',
        cell: (row) => (
          <div>
            <div className='font-medium'>
              {formatQuotaWithCurrency(row.wallet_quota, { locale })}
            </div>
            <div className='text-muted-foreground font-mono text-[11px]'>
              {formatNumber(row.wallet_quota, locale)}
            </div>
          </div>
        ),
      },
      {
        id: 'sub_users',
        header: t('Sub-Users'),
        className: 'text-right',
        cellClassName: 'text-right tabular-nums text-xs',
        cell: (row) => {
          const level = row.level ?? AGENT_LEVEL.L1
          const directSubAgents = row.direct_sub_agent_count ?? 0
          return (
            <div className='flex flex-col items-end gap-1'>
              <span>
                {formatNumber(row.sub_user_count, locale)} /{' '}
                {formatNumber(row.max_sub_users, locale)}
              </span>
              {level < AGENT_LEVEL.L3 &&
                (directSubAgents > 0 || (row.allow_create_sub_agent ?? 0) !== 0) && (
                  <Badge variant='outline' className='text-[10px] font-normal'>
                    {t('Sub-Agents: {{count}}', {
                      count: formatNumber(directSubAgents, locale),
                    })}
                  </Badge>
                )}
            </div>
          )
        },
      },
      {
        id: 'profits',
        header: t('Pending / Settled Profit'),
        className: 'text-right',
        cellClassName: 'text-right tabular-nums text-xs',
        cell: (row) => (
          <div>
            <div className='text-warning'>
              {formatQuotaWithCurrency(row.pending_profit_quota, { locale })}
            </div>
            <div className='text-success'>
              {formatQuotaWithCurrency(row.settled_profit_quota, { locale })}
            </div>
          </div>
        ),
      },
      {
        id: 'wholesale_ratio',
        header: t('Wholesale Ratio'),
        className: 'text-right',
        cellClassName: 'text-right font-mono text-xs tabular-nums',
        cell: (row) => `${formatRatioNumber(row.default_wholesale_ratio)}x`,
      },
      {
        id: 'actions',
        header: t('Actions'),
        className: 'text-right',
        cellClassName: 'text-right',
        cell: (row) => {
          const isLevel1 = (row.level ?? AGENT_LEVEL.L1) === AGENT_LEVEL.L1
          return isRoot ? (
            <div className='flex items-center justify-end gap-1'>
              <Button
                type='button'
                size='sm'
                variant='ghost'
                title={t('Edit Agent')}
                onClick={() => {
                  setEditingAgent(row)
                  setFormOpen(true)
                }}
              >
                <Edit3 className='size-3.5' aria-hidden='true' />
                {t('Edit')}
              </Button>
              {isLevel1 && (
                <Button
                  type='button'
                  size='sm'
                  variant='ghost'
                  title={t('Fund / Deduct')}
                  onClick={() => setFundingAgent(row)}
                >
                  <Wallet className='size-3.5' aria-hidden='true' />
                  {t('Fund')}
                </Button>
              )}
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
                  <DropdownMenuItem onClick={() => setWholesaleAgent(row)}>
                    <Tag className='size-3.5' aria-hidden='true' />
                    {t('Wholesale')}
                  </DropdownMenuItem>
                  <DropdownMenuItem onClick={() => setReconcileAgent(row)}>
                    <Scale className='size-3.5' aria-hidden='true' />
                    {t('Reconcile')}
                  </DropdownMenuItem>
                  <DropdownMenuSeparator />
                  <DropdownMenuItem
                    variant='destructive'
                    onClick={() => setResetPortalAgent(row)}
                  >
                    <RotateCcw className='size-3.5' aria-hidden='true' />
                    {t('Reset Portal')}
                  </DropdownMenuItem>
                </DropdownMenuContent>
              </DropdownMenu>
            </div>
          ) : (
            <div className='flex items-center justify-end gap-1'>
              <Button
                type='button'
                size='sm'
                variant='ghost'
                onClick={() => setWholesaleAgent(row)}
              >
                <Tag className='size-3.5' aria-hidden='true' />
                {t('Wholesale')}
              </Button>
              <Button
                type='button'
                size='sm'
                variant='ghost'
                onClick={() => setReconcileAgent(row)}
              >
                <Scale className='size-3.5' aria-hidden='true' />
                {t('Reconcile')}
              </Button>
            </div>
          )
        },
      },
    ],
    [isRoot, locale, t]
  )

  return (
    <>
      <SectionPageLayout stackActionsOnMobile>
        <SectionPageLayout.Title>
          <span className='flex items-center gap-2'>
            {t('Agent Management')}
            {!isRoot && (
              <Badge variant='secondary' className='text-xs font-normal'>
                {t('Read-Only')}
              </Badge>
            )}
          </span>
        </SectionPageLayout.Title>
        <SectionPageLayout.Actions>
          <Button
            type='button'
            variant='outline'
            size='sm'
            onClick={() => setReservedOpen(true)}
          >
            <ShieldBan className='size-4' aria-hidden='true' />
            {t('Reserved Prefixes')}
          </Button>
          <Button
            type='button'
            variant='outline'
            size='sm'
            onClick={() => setAuditOpen(true)}
          >
            <ClipboardList className='size-4' aria-hidden='true' />
            {t('Audit Logs')}
          </Button>
          {isRoot && (
            <Button
              type='button'
              size='sm'
              onClick={() => {
                setEditingAgent(null)
                setFormOpen(true)
              }}
            >
              <Plus className='size-4' aria-hidden='true' />
              {t('Create Agent')}
            </Button>
          )}
        </SectionPageLayout.Actions>

        <SectionPageLayout.Content>
          <div className='space-y-4'>
            <Tabs
              value={activeTab}
              onValueChange={(next) => {
                if (next === 'agents' || next === 'applications') {
                  setActiveTab(next)
                }
              }}
            >
              <TabsList>
                <TabsTrigger value='agents' className='px-3'>
                  {t('Agents')}
                </TabsTrigger>
                <TabsTrigger value='applications' className='px-3'>
                  <span>{t('Applications')}</span>
                  {pendingApplicationsCount > 0 && (
                    <Badge
                      variant='destructive'
                      className='ml-1 h-5 min-w-5 rounded-full px-1.5 text-[11px] tabular-nums'
                    >
                      {pendingApplicationsCount}
                    </Badge>
                  )}
                </TabsTrigger>
              </TabsList>
            </Tabs>

            {activeTab === 'applications' ? (
              <AdminAgentApplicationsTab isRoot={isRoot} />
            ) : (
              <>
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
                    <SelectTrigger className='w-40'>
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

                  <Select
                    value={levelFilter}
                    items={levelFilterItems}
                    onValueChange={(v) => {
                      if (!v) return
                      setLevelFilter(v)
                      setPage(1)
                    }}
                  >
                    <SelectTrigger className='w-36'>
                      <SelectValue>
                        {levelFilterItems[levelFilter] ?? t('All Levels')}
                      </SelectValue>
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value='all'>{t('All Levels')}</SelectItem>
                      <SelectItem value={String(AGENT_LEVEL.L1)}>
                        {t('L1')}
                      </SelectItem>
                      <SelectItem value={String(AGENT_LEVEL.L2)}>
                        {t('L2')}
                      </SelectItem>
                      <SelectItem value={String(AGENT_LEVEL.L3)}>
                        {t('L3')}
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
                        listQuery.isFetching
                          ? 'size-3.5 animate-spin'
                          : 'size-3.5'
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
                      emptyContent={t('No agents found')}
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
              </>
            )}
          </div>
        </SectionPageLayout.Content>
      </SectionPageLayout>

      <AgentFormDialog
        open={formOpen}
        onOpenChange={setFormOpen}
        agent={editingAgent}
      />

      <AgentFundDialog
        open={Boolean(fundingAgent)}
        onOpenChange={(open) => {
          if (!open) setFundingAgent(null)
        }}
        agent={fundingAgent}
      />

      <WholesaleRulesDrawer
        open={Boolean(wholesaleAgent)}
        onOpenChange={(open) => {
          if (!open) setWholesaleAgent(null)
        }}
        agent={wholesaleAgent}
        canEdit={isRoot}
      />

      <AdminReconcileDrawer
        open={Boolean(reconcileAgent)}
        onOpenChange={(open) => {
          if (!open) setReconcileAgent(null)
        }}
        agent={reconcileAgent}
        canSettle={isRoot}
      />

      <AdminAuditLogsDrawer open={auditOpen} onOpenChange={setAuditOpen} />

      <ReservedPrefixesDialog
        open={reservedOpen}
        onOpenChange={setReservedOpen}
      />

      <ConfirmDialog
        open={Boolean(resetPortalAgent)}
        onOpenChange={(open) => {
          if (!open) setResetPortalAgent(null)
        }}
        title={t('Force reset agent portal appearance?')}
        desc={t(
          'This will immediately reset portal theme, notices, home layout, and navigation preferences for "{{name}}" back to platform defaults. Audit logs will record this action.',
          { name: resetPortalAgent?.name ?? '' }
        )}
        confirmText={t('Reset Portal')}
        destructive
        isLoading={resetPortalMutation.isPending}
        handleConfirm={() => {
          if (resetPortalAgent) {
            resetPortalMutation.mutate(resetPortalAgent.id)
          }
        }}
      />
    </>
  )
}
