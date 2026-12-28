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
import { Link, useLocation } from '@tanstack/react-router'
import {
  AlertCircle,
  AlertTriangle,
  CheckCircle2,
  Clock,
  ExternalLink,
  RefreshCw,
  Store,
  Trash2,
  Undo2,
} from 'lucide-react'
import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { CopyButton } from '@/components/copy-button'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { StatusBadge } from '@/components/status-badge'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Label } from '@/components/ui/label'
import { TitledCard } from '@/components/ui/titled-card'
import { formatTimestampToDate } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'
import { useSystemConfigStore } from '@/stores/system-config-store'

import {
  abandonAgentApplicationPendingOrders,
  getAgentApplicationEligibility,
  listMyAgentApplications,
  withdrawAgentApplication,
} from '../api'
import {
  AGENT_APPLICATION_STATUS,
  AGENT_APPLICATION_STATUS_META,
  AGENT_LEVEL,
  AGENT_LEVEL_META,
  AGENT_QUERY_KEYS,
  AGENT_STATUS,
  AGENT_STATUS_META,
} from '../constants'
import { isSafeHttpsUrl, resolvePreferredAgentOrigin } from '../lib/helpers'
import { ApplyAgentDialog } from './apply-agent-dialog'

interface ApplyAgentCardProps {
  onRefreshPage?: () => void
}

function formatCooldownRemaining(
  cooldownUntil: number,
  t: (key: string, opts?: Record<string, unknown>) => string
): string {
  const nowSec = Math.floor(Date.now() / 1000)
  const remainingSec = Math.max(0, cooldownUntil - nowSec)
  const hours = Math.floor(remainingSec / 3600)
  const minutes = Math.max(1, Math.ceil((remainingSec % 3600) / 60))
  if (hours > 0) {
    return t('{{hours}}h {{minutes}}m remaining', { hours, minutes })
  }
  return t('{{minutes}}m remaining', { minutes })
}

const PENDING_ORDER_EXPIRY_RETRY_DELAYS_MS = [3000, 10000, 25000] as const

function formatPendingOrderCountdown(
  blockingUntil: number,
  nowSec: number,
  t: (key: string, opts?: Record<string, unknown>) => string
): string {
  const remainingSec = Math.max(0, blockingUntil - nowSec)
  if (remainingSec <= 0) {
    return t('Expiring shortly...')
  }
  if (remainingSec >= 3600) {
    const totalMinutes = Math.ceil(remainingSec / 60)
    const hours = Math.floor(totalMinutes / 60)
    const minutes = totalMinutes % 60
    return t('{{hours}}h {{minutes}}m remaining', { hours, minutes })
  }
  const minutes = Math.floor(remainingSec / 60)
  const seconds = remainingSec % 60
  if (minutes > 0) {
    return t('{{minutes}}m {{seconds}}s remaining', { minutes, seconds })
  }
  return t('{{seconds}}s remaining', { seconds })
}

function formatPendingOrdersCountSummary(
  topUpCount: number,
  subCount: number,
  t: (key: string, opts?: Record<string, unknown>) => string
): string | null {
  if (topUpCount > 0 && subCount > 0) {
    return t(
      'Pending orders: {{topUpCount}} top-up, {{subCount}} subscription',
      { topUpCount, subCount }
    )
  }
  if (topUpCount > 0) {
    return t('Pending top-up orders: {{count}}', { count: topUpCount })
  }
  if (subCount > 0) {
    return t('Pending subscription orders: {{count}}', { count: subCount })
  }
  return null
}

function formatAbandonOrdersDialogDesc(
  topUpCount: number,
  subCount: number,
  t: (key: string, opts?: Record<string, unknown>) => string
): string {
  if (topUpCount > 0 && subCount > 0) {
    return t(
      'This will mark {{topUpCount}} pending top-up order(s) and {{subCount}} pending subscription order(s) as expired so you can submit an agent application.',
      { topUpCount, subCount }
    )
  }
  if (topUpCount > 0) {
    return t(
      'This will mark {{count}} pending top-up order(s) as expired so you can submit an agent application.',
      { count: topUpCount }
    )
  }
  if (subCount > 0) {
    return t(
      'This will mark {{count}} pending subscription order(s) as expired so you can submit an agent application.',
      { count: subCount }
    )
  }
  return t(
    'This will mark your pending unpaid orders as expired so you can submit an agent application.'
  )
}

export function ApplyAgentCard(props: ApplyAgentCardProps) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const locationHash = useLocation({ select: (l) => l.hash })
  const user = useAuthStore((s) => s.auth.user)
  const agentSite = useSystemConfigStore((s) => s.config.agentSite)
  const systemConfigLoading = useSystemConfigStore((s) => s.loading)
  const cardRef = useRef<HTMLDivElement>(null)
  const autoRefetchedUntilRef = useRef<number>(0)

  const [applyOpen, setApplyOpen] = useState(false)
  const [withdrawTargetId, setWithdrawTargetId] = useState<number | null>(null)
  const [abandonOpen, setAbandonOpen] = useState(false)
  const [confirmUnpaidChecked, setConfirmUnpaidChecked] = useState(false)
  const [failedLogoUrl, setFailedLogoUrl] = useState<string | null>(null)
  const [nowSec, setNowSec] = useState<number>(() =>
    Math.floor(Date.now() / 1000)
  )

  const isExistingAgent = !agentSite && Boolean(user?.agent_info?.is_agent)
  const isEligibleCandidate =
    !systemConfigLoading &&
    !agentSite &&
    user?.role === ROLE.USER &&
    !user?.agent_info?.is_agent &&
    !user?.agent_info?.is_sub_user

  const eligibilityQuery = useQuery({
    queryKey: AGENT_QUERY_KEYS.applicationEligibility,
    queryFn: getAgentApplicationEligibility,
    enabled: isEligibleCandidate,
    retry: false,
    meta: { errorToast: false },
  })

  const mineQuery = useQuery({
    queryKey: AGENT_QUERY_KEYS.myApplications,
    queryFn: listMyAgentApplications,
    enabled: isEligibleCandidate && Boolean(eligibilityQuery.data?.enabled),
    retry: false,
  })

  const withdrawMutation = useMutation({
    mutationFn: (id: number) => withdrawAgentApplication(id),
    meta: { errorToast: false },
    onSuccess: () => {
      toast.success(t('Agent application withdrawn'))
      setWithdrawTargetId(null)
      void queryClient.invalidateQueries({
        queryKey: AGENT_QUERY_KEYS.applicationEligibility,
      })
      void queryClient.invalidateQueries({
        queryKey: AGENT_QUERY_KEYS.myApplications,
      })
    },
    onError: (err) => {
      handleServerError(err, t('Failed to withdraw application'))
    },
  })

  const abandonMutation = useMutation({
    mutationFn: abandonAgentApplicationPendingOrders,
    meta: { errorToast: false },
    onSuccess: () => {
      toast.success(
        t('Pending unpaid orders have been expired. You can now apply.')
      )
      setAbandonOpen(false)
      setConfirmUnpaidChecked(false)
      void queryClient.invalidateQueries({
        queryKey: AGENT_QUERY_KEYS.applicationEligibility,
      })
    },
    onError: (err) => {
      handleServerError(err, t('Failed to abandon unpaid orders'))
    },
  })

  const pendingOrdersBlockingUntil =
    eligibilityQuery.data?.pending_orders_blocking_until ?? 0
  const isPendingOrderBlockedRaw =
    Boolean(eligibilityQuery.data?.enabled) &&
    !eligibilityQuery.data?.eligible &&
    (eligibilityQuery.data?.reason_code === 'PENDING_TOP_UP' ||
      eligibilityQuery.data?.reason_code === 'PENDING_SUBSCRIPTION_ORDER')

  useEffect(() => {
    if (!isPendingOrderBlockedRaw || pendingOrdersBlockingUntil <= 0) {
      return
    }

    let intervalId: number | undefined
    const retryTimeoutIds: number[] = []

    const scheduleExpiryRefetches = () => {
      if (autoRefetchedUntilRef.current === pendingOrdersBlockingUntil) {
        return
      }
      autoRefetchedUntilRef.current = pendingOrdersBlockingUntil
      const invalidate = () => {
        void queryClient.invalidateQueries({
          queryKey: AGENT_QUERY_KEYS.applicationEligibility,
        })
      }
      invalidate()
      for (const delayMs of PENDING_ORDER_EXPIRY_RETRY_DELAYS_MS) {
        retryTimeoutIds.push(window.setTimeout(invalidate, delayMs))
      }
    }

    const tick = () => {
      const currentSec = Math.floor(Date.now() / 1000)
      setNowSec(currentSec)
      if (currentSec >= pendingOrdersBlockingUntil) {
        if (intervalId !== undefined) {
          window.clearInterval(intervalId)
          intervalId = undefined
        }
        scheduleExpiryRefetches()
      }
    }

    tick()
    if (Math.floor(Date.now() / 1000) < pendingOrdersBlockingUntil) {
      intervalId = window.setInterval(tick, 1000)
    }

    return () => {
      if (intervalId !== undefined) {
        window.clearInterval(intervalId)
      }
      for (const id of retryTimeoutIds) {
        window.clearTimeout(id)
      }
    }
  }, [isPendingOrderBlockedRaw, pendingOrdersBlockingUntil, queryClient])

  useEffect(() => {
    const normalizedHash = locationHash.replace(/^#/, '')
    if (normalizedHash === 'apply-agent') {
      cardRef.current?.scrollIntoView?.({
        behavior: 'smooth',
        block: 'start',
      })
    }
  }, [locationHash, isExistingAgent, eligibilityQuery.data?.enabled])

  if (isExistingAgent && user?.agent_info) {
    const agentInfo = user.agent_info
    const subdomainUrl = resolvePreferredAgentOrigin(agentInfo)
    const isSafeSiteLink = isSafeHttpsUrl(subdomainUrl)
    const statusCode =
      agentInfo.effective_status ??
      agentInfo.agent_status ??
      AGENT_STATUS.ACTIVE
    const statusMeta =
      AGENT_STATUS_META[statusCode] ?? AGENT_STATUS_META[AGENT_STATUS.ACTIVE]
    const levelCode = agentInfo.level ?? AGENT_LEVEL.L1
    const levelMeta = AGENT_LEVEL_META[levelCode] ?? AGENT_LEVEL_META[1]
    const isActive = statusCode === AGENT_STATUS.ACTIVE
    const isSuspended = statusCode === AGENT_STATUS.SUSPENDED
    const isDisabled = statusCode === AGENT_STATUS.DISABLED

    let cardTitle = t('Active Agent Account')
    let cardDescription = t(
      'Your agent portal is active. Manage pricing, customers, and branding in the Agent Console.'
    )
    let cardIconTone: 'success' | 'warning' | 'destructive' = 'success'
    if (isSuspended) {
      cardTitle = t('Agent Account Suspended')
      cardDescription = t(
        'Your agent account is currently suspended. Your subdomain is unavailable, and the Agent Console is in read-only mode.'
      )
      cardIconTone = 'warning'
    } else if (isDisabled) {
      cardTitle = t('Agent Account Disabled')
      cardDescription = t(
        'Your agent account has been disabled. Please contact the platform administrator if you need assistance.'
      )
      cardIconTone = 'destructive'
    }

    return (
      <div id='apply-agent' ref={cardRef} className='scroll-mt-6'>
        <TitledCard
          title={cardTitle}
          description={cardDescription}
          icon={<Store className='h-4 w-4' />}
          iconTone={cardIconTone}
          disableHoverEffect
        >
          <div className='space-y-4'>
            <div className='flex flex-wrap items-center gap-2'>
              {agentInfo.agent_brand_name && (
                <span className='text-sm font-semibold'>
                  {agentInfo.agent_brand_name}
                </span>
              )}
              <StatusBadge
                variant={levelMeta.variant}
                label={t(levelMeta.labelKey)}
                copyable={false}
              />
              {agentInfo.agent_code && (
                <StatusBadge
                  variant='neutral'
                  label={agentInfo.agent_code}
                  copyText={agentInfo.agent_code}
                />
              )}
              <StatusBadge
                variant={statusMeta.variant}
                label={t(statusMeta.labelKey)}
                copyable={false}
              />
            </div>

            {subdomainUrl && (
              <div className='bg-muted/40 flex flex-wrap items-center justify-between gap-2 rounded-lg border px-3 py-2.5'>
                <div className='min-w-0 flex-1 space-y-0.5'>
                  <p className='text-muted-foreground text-xs'>
                    {t('Dedicated Subdomain')}
                  </p>
                  <code className='block truncate font-mono text-xs sm:text-sm'>
                    {subdomainUrl}
                  </code>
                </div>
                <div className='flex shrink-0 items-center gap-1.5'>
                  <CopyButton
                    value={subdomainUrl}
                    variant='outline'
                    size='sm'
                    tooltip={t('Copy domain')}
                  />
                  {isActive && isSafeSiteLink && (
                    <Button
                      variant='outline'
                      size='sm'
                      render={
                        <a
                          href={subdomainUrl}
                          target='_blank'
                          rel='noopener noreferrer'
                        />
                      }
                    >
                      <ExternalLink className='size-3.5' aria-hidden='true' />
                      {t('Open Site')}
                    </Button>
                  )}
                </div>
              </div>
            )}

            {!isDisabled && (
              <div className='flex flex-wrap items-center justify-end gap-2'>
                <Button
                  size='sm'
                  render={
                    <Link to='/agent/$tab' params={{ tab: 'overview' }} />
                  }
                >
                  <Store className='size-4' aria-hidden='true' />
                  {t('Open Agent Console')}
                </Button>
              </div>
            )}
          </div>
        </TitledCard>
      </div>
    )
  }

  if (!isEligibleCandidate) {
    return null
  }
  if (eligibilityQuery.isLoading || eligibilityQuery.isError) {
    return null
  }
  const eligibility = eligibilityQuery.data
  if (!eligibility || !eligibility.enabled) {
    return null
  }

  const applications = mineQuery.data ?? []
  const latestApp = applications[0] ?? null
  const pendingApp = applications.find(
    (item) => item.status === AGENT_APPLICATION_STATUS.PENDING
  )
  const approvedApp = applications.find(
    (item) => item.status === AGENT_APPLICATION_STATUS.APPROVED
  )
  const latestRejected =
    !pendingApp && latestApp?.status === AGENT_APPLICATION_STATUS.REJECTED
      ? latestApp
      : null

  const rootDomain = eligibility.root_domain
  const inCooldown =
    eligibility.reason_code === 'REJECT_COOLDOWN' &&
    Boolean(eligibility.cooldown_until)
  const isPendingOrderBlocked =
    !eligibility.eligible &&
    (eligibility.reason_code === 'PENDING_TOP_UP' ||
      eligibility.reason_code === 'PENDING_SUBSCRIPTION_ORDER')
  const pendingTopUpCount = eligibility.pending_top_up_count ?? 0
  const pendingSubOrderCount = eligibility.pending_subscription_order_count ?? 0
  const pendingCountSummary = formatPendingOrdersCountSummary(
    pendingTopUpCount,
    pendingSubOrderCount,
    t
  )
  const canAbandonPendingOrders = Boolean(
    eligibility.can_abandon_pending_orders
  )

  const handleRefresh = () => {
    if (props.onRefreshPage) {
      props.onRefreshPage()
      return
    }
    window.location.reload()
  }

  return (
    <div id='apply-agent' ref={cardRef} className='scroll-mt-6'>
      <TitledCard
        title={t('Become an Agent')}
        description={t(
          'Apply for a dedicated white-label portal, wholesale pricing, and sub-user management.'
        )}
        icon={<Store className='h-4 w-4' />}
        iconTone='chart-2'
        disableHoverEffect
      >
        <div className='space-y-4'>
          {mineQuery.isLoading && <LoadingState />}

          {!mineQuery.isLoading && mineQuery.isError && (
            <div className='space-y-3'>
              {inCooldown && eligibility.cooldown_until && (
                <Alert variant='destructive'>
                  <Clock className='size-4' aria-hidden='true' />
                  <AlertTitle>{t('Reapplication Cooldown Active')}</AlertTitle>
                  <AlertDescription>
                    {t('You can reapply after {{time}}', {
                      time: formatTimestampToDate(eligibility.cooldown_until),
                    })}{' '}
                    ({formatCooldownRemaining(eligibility.cooldown_until, t)})
                  </AlertDescription>
                </Alert>
              )}
              <ErrorState onRetry={() => void mineQuery.refetch()} />
            </div>
          )}

          {!mineQuery.isLoading && !mineQuery.isError && (
            <>
              {approvedApp && (
                <Alert>
                  <CheckCircle2 className='size-4' aria-hidden='true' />
                  <AlertTitle>{t('Application Approved')}</AlertTitle>
                  <AlertDescription className='space-y-2'>
                    <p>
                      {t(
                        'Your agent account is now active. Refresh the page to open the Agent Console.'
                      )}
                    </p>
                    {approvedApp.approved_subdomain_url && (
                      <div className='flex flex-wrap items-center gap-1.5'>
                        <code className='bg-muted rounded px-1.5 py-0.5 font-mono text-xs'>
                          {approvedApp.approved_subdomain_url}
                        </code>
                        <CopyButton
                          value={approvedApp.approved_subdomain_url}
                          size='sm'
                          tooltip={t('Copy domain')}
                        />
                      </div>
                    )}
                    <div>
                      <Button type='button' size='sm' onClick={handleRefresh}>
                        <RefreshCw className='size-3.5' aria-hidden='true' />
                        {t('Refresh Page')}
                      </Button>
                    </div>
                  </AlertDescription>
                </Alert>
              )}

              {!approvedApp && pendingApp && (
                <div className='bg-muted/30 space-y-3 rounded-lg border p-3.5'>
                  <div className='flex flex-wrap items-center justify-between gap-2'>
                    <div className='flex items-center gap-2'>
                      <span className='font-medium'>
                        {pendingApp.desired_name}
                      </span>
                      <StatusBadge
                        variant={AGENT_APPLICATION_STATUS_META.pending.variant}
                        label={t(
                          AGENT_APPLICATION_STATUS_META.pending.labelKey
                        )}
                        copyable={false}
                      />
                    </div>
                    <Button
                      type='button'
                      variant='outline'
                      size='sm'
                      onClick={() => setWithdrawTargetId(pendingApp.id)}
                      disabled={withdrawMutation.isPending}
                    >
                      <Undo2 className='size-3.5' aria-hidden='true' />
                      {t('Withdraw Application')}
                    </Button>
                  </div>
                  <dl className='grid gap-1.5 text-xs sm:grid-cols-2'>
                    {pendingApp.desired_brand_name &&
                      pendingApp.desired_brand_name !==
                        pendingApp.desired_name && (
                        <div>
                          <dt className='text-muted-foreground'>
                            {t('White-Label Brand Name')}
                          </dt>
                          <dd className='font-medium'>
                            {pendingApp.desired_brand_name}
                          </dd>
                        </div>
                      )}
                    <div>
                      <dt className='text-muted-foreground'>
                        {t('Desired Subdomain')}
                      </dt>
                      <dd className='font-mono'>
                        https://{pendingApp.desired_prefix}
                        {rootDomain ? `.${rootDomain}` : ''}
                      </dd>
                    </div>
                    <div>
                      <dt className='text-muted-foreground'>
                        {t('Contact Information')}
                      </dt>
                      <dd className='break-all'>{pendingApp.contact_info}</dd>
                    </div>
                    {pendingApp.desired_logo_url &&
                      isSafeHttpsUrl(pendingApp.desired_logo_url) && (
                        <div className='sm:col-span-2'>
                          <dt className='text-muted-foreground'>
                            {t('Logo URL (HTTPS)')}
                          </dt>
                          <dd className='mt-0.5 flex items-center gap-2'>
                            {failedLogoUrl !== pendingApp.desired_logo_url && (
                              <img
                                src={pendingApp.desired_logo_url}
                                alt={t('Logo preview')}
                                referrerPolicy='no-referrer'
                                className='h-6 w-6 shrink-0 rounded border object-contain'
                                onError={() =>
                                  setFailedLogoUrl(
                                    pendingApp.desired_logo_url ?? null
                                  )
                                }
                              />
                            )}
                            <span className='truncate font-mono text-xs'>
                              {pendingApp.desired_logo_url}
                            </span>
                          </dd>
                        </div>
                      )}
                    <div>
                      <dt className='text-muted-foreground'>
                        {t('Submitted At')}
                      </dt>
                      <dd className='tabular-nums'>
                        {formatTimestampToDate(pendingApp.created_at)}
                      </dd>
                    </div>
                    {pendingApp.apply_reason && (
                      <div className='sm:col-span-2'>
                        <dt className='text-muted-foreground'>
                          {t('Business Description')}
                        </dt>
                        <dd className='whitespace-pre-wrap'>
                          {pendingApp.apply_reason}
                        </dd>
                      </div>
                    )}
                  </dl>
                </div>
              )}

              {!approvedApp &&
                !pendingApp &&
                (latestRejected || inCooldown) && (
                  <Alert variant='destructive'>
                    <AlertCircle className='size-4' aria-hidden='true' />
                    <AlertTitle>
                      {latestRejected
                        ? t('Previous Application Rejected')
                        : t('Reapplication Cooldown Active')}
                    </AlertTitle>
                    <AlertDescription className='space-y-1.5'>
                      {latestRejected?.review_remark && (
                        <p>
                          {t('Rejection Reason')}:{' '}
                          {latestRejected.review_remark}
                        </p>
                      )}
                      {latestRejected && latestRejected.reviewed_at > 0 && (
                        <p className='text-xs opacity-90'>
                          {t('Reviewed At')}:{' '}
                          {formatTimestampToDate(latestRejected.reviewed_at)}
                        </p>
                      )}
                      {inCooldown && eligibility.cooldown_until && (
                        <p className='flex items-center gap-1 text-xs font-medium'>
                          <Clock className='size-3.5' aria-hidden='true' />
                          {t('You can reapply after {{time}}', {
                            time: formatTimestampToDate(
                              eligibility.cooldown_until
                            ),
                          })}{' '}
                          (
                          {formatCooldownRemaining(
                            eligibility.cooldown_until,
                            t
                          )}
                          )
                        </p>
                      )}
                    </AlertDescription>
                  </Alert>
                )}

              {!approvedApp &&
                !pendingApp &&
                !eligibility.eligible &&
                !inCooldown &&
                isPendingOrderBlocked && (
                  <Alert className='text-foreground border-amber-500/40 bg-amber-500/5 dark:border-amber-400/30 dark:bg-amber-400/10'>
                    <Clock
                      className='size-4 text-amber-600 dark:text-amber-400'
                      aria-hidden='true'
                    />
                    <AlertTitle>{t('Unpaid Orders Pending')}</AlertTitle>
                    <AlertDescription className='space-y-2.5'>
                      <p>
                        {t(
                          eligibility.reason ??
                            'You have recent unpaid top-up orders. Wait for them to expire automatically, or abandon unpaid orders below if you have not paid.'
                        )}
                      </p>
                      {pendingCountSummary && (
                        <p className='text-foreground/90 text-xs font-medium'>
                          {pendingCountSummary}
                        </p>
                      )}
                      {pendingOrdersBlockingUntil > 0 && (
                        <p className='flex flex-wrap items-center gap-1.5 text-xs font-medium tabular-nums'>
                          <Clock
                            className='size-3.5 shrink-0'
                            aria-hidden='true'
                          />
                          <span>
                            {t('Automatic unlock at {{time}}', {
                              time: formatTimestampToDate(
                                pendingOrdersBlockingUntil
                              ),
                            })}
                          </span>
                          <span className='text-muted-foreground'>
                            (
                            {formatPendingOrderCountdown(
                              pendingOrdersBlockingUntil,
                              nowSec,
                              t
                            )}
                            )
                          </span>
                        </p>
                      )}
                      {canAbandonPendingOrders && (
                        <div className='pt-0.5'>
                          <Button
                            type='button'
                            variant='outline'
                            size='sm'
                            onClick={() => {
                              setConfirmUnpaidChecked(false)
                              setAbandonOpen(true)
                            }}
                            disabled={abandonMutation.isPending}
                          >
                            <Trash2 className='size-3.5' aria-hidden='true' />
                            {t('Abandon Unpaid Orders')}
                          </Button>
                        </div>
                      )}
                    </AlertDescription>
                  </Alert>
                )}

              {!approvedApp &&
                !pendingApp &&
                !eligibility.eligible &&
                !inCooldown &&
                !isPendingOrderBlocked && (
                  <Alert>
                    <AlertCircle className='size-4' aria-hidden='true' />
                    <AlertTitle>{t('Currently Not Eligible')}</AlertTitle>
                    <AlertDescription>
                      {t(
                        eligibility.reason ?? 'Account is not eligible to apply'
                      )}
                    </AlertDescription>
                  </Alert>
                )}

              {!approvedApp && !pendingApp && eligibility.eligible && (
                <div className='flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between'>
                  <p className='text-muted-foreground text-xs sm:text-sm'>
                    {t(
                      'Your account meets all requirements. Once approved by an administrator, your dedicated subdomain will be activated immediately.'
                    )}
                  </p>
                  <Button
                    type='button'
                    size='sm'
                    className='shrink-0'
                    onClick={() => setApplyOpen(true)}
                  >
                    <Store className='size-4' aria-hidden='true' />
                    {latestRejected
                      ? t('Reapply as Agent')
                      : t('Apply to Become an Agent')}
                  </Button>
                </div>
              )}
            </>
          )}
        </div>
      </TitledCard>

      <ApplyAgentDialog
        open={applyOpen}
        onOpenChange={setApplyOpen}
        rootDomain={rootDomain}
        reservedPrefixes={eligibility.reserved_prefixes}
      />

      <ConfirmDialog
        open={withdrawTargetId !== null}
        onOpenChange={(open) => {
          if (!open) setWithdrawTargetId(null)
        }}
        title={t('Withdraw Agent Application')}
        desc={t(
          'Are you sure you want to withdraw your pending application? You can submit a new application later.'
        )}
        confirmText={t('Withdraw')}
        destructive
        isLoading={withdrawMutation.isPending}
        handleConfirm={() => {
          if (withdrawTargetId !== null) {
            withdrawMutation.mutate(withdrawTargetId)
          }
        }}
      />

      <ConfirmDialog
        open={abandonOpen}
        onOpenChange={(open) => {
          if (!open && !abandonMutation.isPending) {
            setAbandonOpen(false)
            setConfirmUnpaidChecked(false)
          }
        }}
        className='max-w-[calc(100vw-2rem)] sm:max-w-md'
        title={t('Abandon Unpaid Orders')}
        desc={formatAbandonOrdersDialogDesc(
          pendingTopUpCount,
          pendingSubOrderCount,
          t
        )}
        confirmText={
          abandonMutation.isPending ? t('Processing...') : t('Confirm Abandon')
        }
        destructive
        disabled={!confirmUnpaidChecked || abandonMutation.isPending}
        isLoading={abandonMutation.isPending}
        handleConfirm={() => {
          if (confirmUnpaidChecked) {
            abandonMutation.mutate()
          }
        }}
      >
        <div className='space-y-3'>
          <div className='flex items-start gap-2.5 rounded-lg border border-amber-500/40 bg-amber-500/10 p-3 text-xs leading-relaxed text-amber-950 dark:border-amber-400/30 dark:bg-amber-400/10 dark:text-amber-200'>
            <AlertTriangle
              className='mt-0.5 size-4 shrink-0 text-amber-600 dark:text-amber-400'
              aria-hidden='true'
            />
            <p>
              {t(
                'If you have already completed payment via WeChat Pay, Alipay, or bank card, DO NOT confirm. Please wait for payment confirmation instead—abandoning a paid order will mark it as expired.'
              )}
            </p>
          </div>
          <div className='flex items-start gap-2.5 rounded-md border p-3'>
            <Checkbox
              id='confirm-abandon-unpaid-orders'
              checked={confirmUnpaidChecked}
              disabled={abandonMutation.isPending}
              onCheckedChange={(checked) =>
                setConfirmUnpaidChecked(checked === true)
              }
              className='mt-0.5'
            />
            <Label
              htmlFor='confirm-abandon-unpaid-orders'
              className='cursor-pointer text-xs leading-snug font-normal sm:text-sm'
            >
              {t(
                'I confirm that I have not paid and agree to expire the pending orders above'
              )}
            </Label>
          </div>
        </div>
      </ConfirmDialog>
    </div>
  )
}
