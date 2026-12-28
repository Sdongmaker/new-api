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
import { AlertTriangle } from 'lucide-react'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { CopyButton } from '@/components/copy-button'
import { Dialog } from '@/components/dialog'
import { MultiSelect, type Option } from '@/components/multi-select'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'
import { useSystemConfig } from '@/hooks/use-system-config'
import { toIntlLocale } from '@/i18n/languages'
import { formatQuotaWithCurrency } from '@/lib/currency'
import { formatNumber } from '@/lib/format'
import { getServerErrorMessage } from '@/lib/server-error-message'

import {
  approveAdminAgentApplication,
  getAdminReservedPrefixes,
  listAdminPlatformGroups,
  listPlatformPricingModels,
} from '../api'
import { AGENT_QUERY_KEYS } from '../constants'
import {
  extractAgentServerConflict,
  generateIdempotencyKey,
  parseQuotaFromInput,
  shouldRetryAgentReadQuery,
  validateHttpsLogoUrl,
  validateSubdomainPrefix,
} from '../lib/helpers'
import { parsePositiveDecimal } from '../lib/pricing'
import type { AgentApplicationRow } from '../types'

interface ApproveApplicationDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  application: AgentApplicationRow | null
}

export function ApproveApplicationDialog(props: ApproveApplicationDialogProps) {
  if (!props.open || !props.application) return null
  return (
    <ApproveApplicationDialogContent
      key={`approve-app-${props.application.id}`}
      open={props.open}
      onOpenChange={props.onOpenChange}
      application={props.application}
    />
  )
}

function ApproveApplicationDialogContent(props: {
  open: boolean
  onOpenChange: (open: boolean) => void
  application: AgentApplicationRow
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const queryClient = useQueryClient()
  const { currency } = useSystemConfig()
  const quotaPerUnit = currency.quotaPerUnit || 500000

  const [name, setName] = useState(() => props.application.desired_name)
  const [brandName, setBrandName] = useState(
    () =>
      props.application.desired_brand_name?.trim() ||
      props.application.desired_name
  )
  const [subdomainPrefix, setSubdomainPrefix] = useState(
    () => props.application.desired_prefix
  )
  const [contactInfo, setContactInfo] = useState(
    () => props.application.contact_info
  )
  const [defaultWholesaleRatio, setDefaultWholesaleRatio] = useState('1.0')
  const [allowedModels, setAllowedModels] = useState<string[]>([])
  const [allowedGroups, setAllowedGroups] = useState<string[]>([])
  const [defaultSubUserGroup, setDefaultSubUserGroup] = useState('default')
  const [maxSubUsers, setMaxSubUsers] = useState('500')
  const [logoUrl, setLogoUrl] = useState(
    () => props.application.desired_logo_url || ''
  )
  const [allowSelfRegister, setAllowSelfRegister] = useState(true)
  const [allowSubOnlineTopUp, setAllowSubOnlineTopUp] = useState(true)
  const [allowSelfOnlineTopUp, setAllowSelfOnlineTopUp] = useState(true)
  const [allowCreateSubAgent, setAllowCreateSubAgent] = useState(false)
  const [maxSubAgents, setMaxSubAgents] = useState('0')
  const [enforceApiHostIsolation, setEnforceApiHostIsolation] = useState(false)
  const [reviewRemark, setReviewRemark] = useState('')
  const [fundUnit, setFundUnit] = useState<'usd' | 'quota'>('usd')
  const [initialFundInput, setInitialFundInput] = useState('')
  const [idempotencyKey, setIdempotencyKey] = useState(() =>
    generateIdempotencyKey(`app-${props.application.id}`)
  )
  const [formError, setFormError] = useState<string | null>(null)
  const [fieldErrors, setFieldErrors] = useState<{
    name?: string
    brandName?: string
    subdomainPrefix?: string
  }>({})

  const rotateIdempotencyKey = () => {
    setIdempotencyKey(generateIdempotencyKey(`app-${props.application.id}`))
  }

  const reservedQuery = useQuery({
    queryKey: AGENT_QUERY_KEYS.adminReservedPrefixes,
    queryFn: getAdminReservedPrefixes,
    enabled: props.open,
    staleTime: 5 * 60 * 1000,
    retry: shouldRetryAgentReadQuery,
  })

  const modelsQuery = useQuery({
    queryKey: AGENT_QUERY_KEYS.platformPricingModels,
    queryFn: listPlatformPricingModels,
    enabled: props.open,
    staleTime: 5 * 60 * 1000,
    retry: shouldRetryAgentReadQuery,
  })

  const groupsQuery = useQuery({
    queryKey: AGENT_QUERY_KEYS.adminPlatformGroups,
    queryFn: listAdminPlatformGroups,
    enabled: props.open,
    staleTime: 5 * 60 * 1000,
    retry: shouldRetryAgentReadQuery,
  })

  const reservedData = reservedQuery.data
  const platformModels = useMemo(
    () => modelsQuery.data ?? [],
    [modelsQuery.data]
  )
  const platformGroups = useMemo(
    () => groupsQuery.data ?? [],
    [groupsQuery.data]
  )

  const referenceLoading =
    reservedQuery.isLoading || modelsQuery.isLoading || groupsQuery.isLoading
  const referenceError =
    reservedQuery.isError || modelsQuery.isError || groupsQuery.isError

  const retryReferenceQueries = () => {
    if (reservedQuery.isError) void reservedQuery.refetch()
    if (modelsQuery.isError) void modelsQuery.refetch()
    if (groupsQuery.isError) void groupsQuery.refetch()
  }

  const handleAllowedGroupsChange = (nextGroups: string[]) => {
    setAllowedGroups(nextGroups)
    if (
      nextGroups.length > 0 &&
      !nextGroups.includes(defaultSubUserGroup.trim() || 'default')
    ) {
      setDefaultSubUserGroup(nextGroups[0])
    }
  }

  const modelOptions = useMemo<Option[]>(
    () =>
      platformModels.map((m) => ({
        label: m.model_name,
        value: m.model_name,
      })),
    [platformModels]
  )

  const groupOptions = useMemo<Option[]>(
    () =>
      platformGroups.map((g) => ({
        label: g,
        value: g,
      })),
    [platformGroups]
  )

  const rootDomain = reservedData?.root_domain ?? ''
  const prefixCheck = validateSubdomainPrefix(
    subdomainPrefix,
    reservedData?.merged ?? []
  )
  const parsedInitialFund = initialFundInput.trim()
    ? parseQuotaFromInput(initialFundInput, fundUnit, quotaPerUnit)
    : 0

  const approveMutation = useMutation({
    mutationFn: async () => {
      if (!name.trim()) {
        throw new Error(t('Agent name is required'))
      }
      if (!prefixCheck.valid) {
        throw new Error(t(prefixCheck.errorKey ?? 'Invalid subdomain prefix'))
      }
      const parsedRatio = parsePositiveDecimal(defaultWholesaleRatio)
      if (parsedRatio === null || parsedRatio < 0.000001 || parsedRatio > 100) {
        throw new Error(t('Wholesale ratio must be between 0.000001 and 100'))
      }
      if (logoUrl.trim().length > 512) {
        throw new Error(t('Logo URL exceeds the maximum allowed length'))
      }
      if (!validateHttpsLogoUrl(logoUrl)) {
        throw new Error(t('Logo URL must be a valid HTTPS URL'))
      }
      const trimmedDefaultGroup = defaultSubUserGroup.trim() || 'default'
      if (trimmedDefaultGroup.length > 64) {
        throw new Error(
          t('Default sub-user group exceeds the maximum allowed length')
        )
      }
      if (
        allowedGroups.length > 0 &&
        !allowedGroups.includes(trimmedDefaultGroup)
      ) {
        throw new Error(
          t('Default sub-user group must be included in allowed groups')
        )
      }
      const parsedMaxSub = Number(maxSubUsers)
      if (!Number.isInteger(parsedMaxSub) || parsedMaxSub <= 0) {
        throw new Error(t('Max sub-users must be a positive integer'))
      }
      let resolvedMaxSubAgents = 0
      if (allowCreateSubAgent) {
        const parsedMaxSubAgents = Number(maxSubAgents)
        if (
          !Number.isInteger(parsedMaxSubAgents) ||
          parsedMaxSubAgents < 1 ||
          parsedMaxSubAgents > 100
        ) {
          throw new Error(t('Max sub-agents must be between 1 and 100'))
        }
        resolvedMaxSubAgents = parsedMaxSubAgents
      }
      if (parsedInitialFund === null || parsedInitialFund < 0) {
        throw new Error(t('Please enter a valid initial fund amount'))
      }

      return approveAdminAgentApplication(props.application.id, {
        name: name.trim(),
        subdomain_prefix: prefixCheck.normalized,
        brand_name: brandName.trim() || name.trim(),
        logo_url: logoUrl.trim(),
        contact_info: contactInfo.trim(),
        default_wholesale_ratio: defaultWholesaleRatio.trim(),
        allowed_models: allowedModels,
        allowed_groups: allowedGroups,
        default_sub_user_group: trimmedDefaultGroup,
        max_sub_users: parsedMaxSub,
        allow_self_register: allowSelfRegister ? 1 : 0,
        allow_sub_online_topup: allowSubOnlineTopUp,
        allow_self_online_topup: allowSelfOnlineTopUp,
        allow_create_sub_agent: allowCreateSubAgent ? 1 : 0,
        max_sub_agents: resolvedMaxSubAgents,
        enforce_api_host_isolation: enforceApiHostIsolation ? 1 : 0,
        review_remark: reviewRemark.trim(),
        initial_fund_quota: parsedInitialFund > 0 ? parsedInitialFund : 0,
        idempotency_key: parsedInitialFund > 0 ? idempotencyKey : undefined,
      })
    },
    meta: { errorToast: false },
    onSuccess: (res) => {
      toast.success(
        t('Application approved and portal {{url}} activated', {
          url: res.agent.subdomain_url,
        })
      )
      void queryClient.invalidateQueries({ queryKey: AGENT_QUERY_KEYS.all })
      props.onOpenChange(false)
    },
    onError: (err) => {
      const msg = getServerErrorMessage(
        err,
        t('Failed to approve application')
      )
      setFormError(msg)
      const conflict = extractAgentServerConflict(err, msg)
      if (conflict?.field === 'subdomain_prefix') {
        setFieldErrors((prev) => ({
          ...prev,
          subdomainPrefix: conflict.message,
        }))
      } else if (conflict?.field === 'name') {
        setFieldErrors((prev) => ({ ...prev, name: conflict.message }))
      } else if (conflict?.field === 'brand_name') {
        setFieldErrors((prev) => ({ ...prev, brandName: conflict.message }))
      }
    },
  })

  const locked = approveMutation.isPending
  const submittedEffectiveBrand = (
    props.application.desired_brand_name?.trim() ||
    props.application.desired_name
  )
    .trim()
    .toLowerCase()
  const activeConflicts = {
    prefix:
      Boolean(props.application.conflicts?.prefix) &&
      subdomainPrefix.trim().toLowerCase() ===
        props.application.desired_prefix.trim().toLowerCase(),
    name:
      Boolean(props.application.conflicts?.name) &&
      name.trim().toLowerCase() ===
        props.application.desired_name.trim().toLowerCase(),
    brandName:
      Boolean(props.application.conflicts?.brand_name) &&
      (brandName.trim() || name.trim()).toLowerCase() ===
        submittedEffectiveBrand,
  }
  const conflictLabels: string[] = []
  if (activeConflicts.prefix) conflictLabels.push(t('Subdomain Prefix'))
  if (activeConflicts.name) conflictLabels.push(t('Agent Name'))
  if (activeConflicts.brandName) conflictLabels.push(t('White-Label Brand Name'))

  return (
    <Dialog
      open={props.open}
      onOpenChange={props.onOpenChange}
      title={t('Approve Agent Application')}
      description={t(
        'Confirm final subdomain prefix, wholesale pricing, allowed models, and optional initial funding.'
      )}
      contentClassName='sm:max-w-2xl'
      contentHeight='min(76vh, 680px)'
      bodyClassName='space-y-4'
      footer={
        <>
          <Button
            type='button'
            variant='outline'
            onClick={() => props.onOpenChange(false)}
            disabled={locked}
          >
            {t('Cancel')}
          </Button>
          <Button
            type='button'
            onClick={() => {
              setFormError(null)
              setFieldErrors({})
              approveMutation.mutate()
            }}
            disabled={locked || referenceLoading || referenceError}
          >
            {locked ? t('Approving...') : t('Approve & Activate Agent')}
          </Button>
        </>
      }
    >
      {referenceError && (
        <div className='bg-destructive/10 text-destructive border-destructive/30 flex items-center justify-between gap-2 rounded-md border px-3 py-2 text-sm'>
          <span>
            {t(
              'Failed to load platform configuration (reserved prefixes, models, or groups). Please retry before approving.'
            )}
          </span>
          <Button
            type='button'
            size='sm'
            variant='outline'
            onClick={retryReferenceQueries}
          >
            {t('Retry')}
          </Button>
        </div>
      )}

      {conflictLabels.length > 0 && (
        <Alert variant='destructive'>
          <AlertTriangle className='size-4' aria-hidden='true' />
          <AlertTitle>{t('Existing Agent Conflict Detected')}</AlertTitle>
          <AlertDescription>
            {t(
              'The submitted {{fields}} already conflicts with an existing agent. Please adjust before approving.',
              { fields: conflictLabels.join(' / ') }
            )}
          </AlertDescription>
        </Alert>
      )}

      {formError && (
        <div className='bg-destructive/10 text-destructive border-destructive/30 rounded-md border px-3 py-2 text-sm'>
          {formError}
        </div>
      )}

      <div className='bg-muted/40 space-y-1.5 rounded-lg border px-3.5 py-2.5 text-xs'>
        <div className='flex flex-wrap items-center justify-between gap-2'>
          <div>
            <span className='text-muted-foreground'>{t('Applicant')}: </span>
            <span className='font-medium'>
              @{props.application.username || `#${props.application.user_id}`}
            </span>
            {props.application.email && (
              <span className='text-muted-foreground ml-1.5'>
                ({props.application.email})
              </span>
            )}
          </div>
          <div className='tabular-nums'>
            <span className='text-muted-foreground'>
              {t('Current Balance')}:{' '}
            </span>
            <span className='font-medium'>
              {formatQuotaWithCurrency(props.application.user_quota, {
                locale,
              })}
            </span>
          </div>
        </div>
        {props.application.apply_reason && (
          <p className='text-muted-foreground whitespace-pre-wrap'>
            {t('Business Description')}: {props.application.apply_reason}
          </p>
        )}
      </div>

      <div className='grid gap-4 sm:grid-cols-2'>
        <div className='space-y-1.5'>
          <Label htmlFor='approve-agent-name'>{t('Agent Name')}</Label>
          <Input
            id='approve-agent-name'
            maxLength={64}
            disabled={locked}
            aria-invalid={Boolean(fieldErrors.name || activeConflicts.name)}
            value={name}
            onChange={(e) => {
              setName(e.target.value)
              setFieldErrors((prev) =>
                prev.name ? { ...prev, name: undefined } : prev
              )
            }}
          />
          {fieldErrors.name && (
            <p className='text-destructive text-xs'>{fieldErrors.name}</p>
          )}
        </div>

        <div className='space-y-1.5'>
          <Label htmlFor='approve-brand-name'>
            {t('White-Label Brand Name')}
          </Label>
          <Input
            id='approve-brand-name'
            maxLength={64}
            disabled={locked}
            aria-invalid={Boolean(
              fieldErrors.brandName || activeConflicts.brandName
            )}
            value={brandName}
            onChange={(e) => {
              setBrandName(e.target.value)
              setFieldErrors((prev) =>
                prev.brandName ? { ...prev, brandName: undefined } : prev
              )
            }}
          />
          {fieldErrors.brandName && (
            <p className='text-destructive text-xs'>{fieldErrors.brandName}</p>
          )}
        </div>

        <div className='space-y-1.5 sm:col-span-2'>
          <Label htmlFor='approve-prefix'>{t('Final Subdomain Prefix')}</Label>
          <div className='flex items-center gap-2'>
            <Input
              id='approve-prefix'
              maxLength={32}
              disabled={locked}
              aria-invalid={Boolean(
                fieldErrors.subdomainPrefix ||
                  activeConflicts.prefix ||
                  (subdomainPrefix.trim() && !prefixCheck.valid)
              )}
              value={subdomainPrefix}
              onChange={(e) => {
                setSubdomainPrefix(e.target.value.toLowerCase())
                setFieldErrors((prev) =>
                  prev.subdomainPrefix
                    ? { ...prev, subdomainPrefix: undefined }
                    : prev
                )
              }}
            />
            {rootDomain && (
              <span className='text-muted-foreground shrink-0 font-mono text-xs'>
                .{rootDomain}
              </span>
            )}
          </div>
          {fieldErrors.subdomainPrefix && (
            <p className='text-destructive text-xs'>
              {fieldErrors.subdomainPrefix}
            </p>
          )}
          {!fieldErrors.subdomainPrefix &&
            subdomainPrefix.trim() &&
            !prefixCheck.valid && (
              <p className='text-destructive text-xs'>
                {t(prefixCheck.errorKey ?? 'Invalid subdomain prefix')}
              </p>
            )}
          <p className='text-muted-foreground text-xs'>
            {t('Dedicated portal URL')}:{' '}
            <code className='font-mono'>
              https://{prefixCheck.normalized || '<prefix>'}
              {rootDomain ? `.${rootDomain}` : ''}
            </code>
          </p>
        </div>

        <div className='space-y-1.5'>
          <Label htmlFor='approve-wholesale-ratio'>
            {t('Default Wholesale Ratio')}
          </Label>
          <Input
            id='approve-wholesale-ratio'
            type='number'
            step='0.01'
            min='0.000001'
            max='100'
            disabled={locked}
            value={defaultWholesaleRatio}
            onChange={(e) => setDefaultWholesaleRatio(e.target.value)}
          />
          <p className='text-muted-foreground text-xs'>
            {t('Stacks on top of upstream group_ratio (e.g. 0.8 = 80%).')}
          </p>
          {parsePositiveDecimal(defaultWholesaleRatio) === 1 && (
            <p className='text-warning text-xs'>
              {t(
                'Confirm agreed wholesale discount rate before approving (1.0 = no discount).'
              )}
            </p>
          )}
        </div>

        <div className='space-y-1.5'>
          <Label htmlFor='approve-max-sub-users'>{t('Max Sub-Users')}</Label>
          <Input
            id='approve-max-sub-users'
            type='number'
            min={1}
            disabled={locked}
            value={maxSubUsers}
            onChange={(e) => setMaxSubUsers(e.target.value)}
          />
        </div>

        <div className='space-y-1.5 sm:col-span-2'>
          <Label>{t('Allowed Models (Empty = All Enabled Models)')}</Label>
          <MultiSelect
            options={modelOptions}
            selected={allowedModels}
            onChange={setAllowedModels}
            allowCreate
            disabled={locked}
            maxVisibleChips={8}
            placeholder={t('Select or type allowed models...')}
          />
        </div>

        <div className='space-y-1.5'>
          <Label>{t('Allowed Groups (Empty = Default)')}</Label>
          <MultiSelect
            options={groupOptions}
            selected={allowedGroups}
            onChange={handleAllowedGroupsChange}
            allowCreate
            disabled={locked}
            placeholder={t('Select allowed groups...')}
          />
        </div>

        <div className='space-y-1.5'>
          <Label htmlFor='approve-default-group'>
            {t('Default Sub-User Group')}
          </Label>
          <Input
            id='approve-default-group'
            maxLength={64}
            disabled={locked}
            value={defaultSubUserGroup}
            onChange={(e) => setDefaultSubUserGroup(e.target.value)}
          />
        </div>

        <div className='space-y-1.5'>
          <Label htmlFor='approve-contact-info'>{t('Contact Info')}</Label>
          <Input
            id='approve-contact-info'
            maxLength={255}
            disabled={locked}
            value={contactInfo}
            onChange={(e) => setContactInfo(e.target.value)}
          />
        </div>

        <div className='space-y-1.5'>
          <Label htmlFor='approve-logo-url'>{t('Logo URL (HTTPS)')}</Label>
          <Input
            id='approve-logo-url'
            maxLength={512}
            disabled={locked}
            value={logoUrl}
            onChange={(e) => setLogoUrl(e.target.value)}
            placeholder='https://example.com/logo.png'
          />
        </div>

        <div className='flex items-center justify-between rounded-lg border px-3 py-2'>
          <div>
            <Label htmlFor='approve-self-reg'>
              {t('Allow Self-Registration')}
            </Label>
            <p className='text-muted-foreground text-xs'>
              {t('Permit customers to sign up on the agent subdomain.')}
            </p>
          </div>
          <Switch
            id='approve-self-reg'
            disabled={locked}
            checked={allowSelfRegister}
            onCheckedChange={setAllowSelfRegister}
          />
        </div>

        <div className='flex items-center justify-between rounded-lg border px-3 py-2'>
          <div>
            <Label htmlFor='approve-host-iso'>
              {t('Enforce API Host Isolation')}
            </Label>
            <p className='text-muted-foreground text-xs'>
              {t('Require sub-user API keys to call the agent subdomain.')}
            </p>
          </div>
          <Switch
            id='approve-host-iso'
            disabled={locked}
            checked={enforceApiHostIsolation}
            onCheckedChange={setEnforceApiHostIsolation}
          />
        </div>

        <div className='flex items-center justify-between rounded-lg border px-3 py-2'>
          <div>
            <Label htmlFor='approve-sub-online-topup'>
              {t('Allow Customer Online Top-Up')}
            </Label>
            <p className='text-muted-foreground text-xs'>
              {t(
                'Allow customers on this agent subdomain to top up online via platform payment channels.'
              )}
            </p>
          </div>
          <Switch
            id='approve-sub-online-topup'
            disabled={locked}
            checked={allowSubOnlineTopUp}
            onCheckedChange={setAllowSubOnlineTopUp}
          />
        </div>

        <div className='flex items-center justify-between rounded-lg border px-3 py-2'>
          <div>
            <Label htmlFor='approve-self-online-topup'>
              {t('Allow Agent Online Self-Funding')}
            </Label>
            <p className='text-muted-foreground text-xs'>
              {t(
                'Allow this agent to fund their own wallet online via platform payment channels.'
              )}
            </p>
          </div>
          <Switch
            id='approve-self-online-topup'
            disabled={locked}
            checked={allowSelfOnlineTopUp}
            onCheckedChange={setAllowSelfOnlineTopUp}
          />
        </div>

        <div className='grid gap-3 rounded-lg border p-3 sm:col-span-2 sm:grid-cols-2 sm:items-center'>
          <div className='flex items-center justify-between gap-2'>
            <div>
              <Label htmlFor='approve-allow-sub-agents'>
                {t('Allow Creating Sub-Agents')}
              </Label>
              <p className='text-muted-foreground text-xs'>
                {t('Permit this agent to create and manage direct sub-agents.')}
              </p>
            </div>
            <Switch
              id='approve-allow-sub-agents'
              disabled={locked}
              checked={allowCreateSubAgent}
              onCheckedChange={(checked) => {
                setAllowCreateSubAgent(checked)
                if (checked && Number(maxSubAgents) <= 0) {
                  setMaxSubAgents('10')
                }
              }}
            />
          </div>
          {allowCreateSubAgent && (
            <div className='space-y-1.5'>
              <Label htmlFor='approve-max-sub-agents'>
                {t('Max Direct Sub-Agents')}
              </Label>
              <Input
                id='approve-max-sub-agents'
                type='number'
                min={1}
                max={100}
                disabled={locked}
                value={maxSubAgents}
                onChange={(e) => setMaxSubAgents(e.target.value)}
              />
              <p className='text-muted-foreground text-xs'>
                {t('Allowed range: 1–{{max}}', { max: 100 })}
              </p>
            </div>
          )}
        </div>

        <div className='space-y-2 rounded-lg border p-3 sm:col-span-2'>
          <div className='flex items-center justify-between'>
            <Label htmlFor='approve-initial-fund'>
              {t('Initial Platform Fund (Optional)')}
            </Label>
            <div className='flex gap-1'>
              <Button
                type='button'
                size='sm'
                variant={fundUnit === 'usd' ? 'secondary' : 'ghost'}
                className='h-6 px-2 text-xs'
                disabled={locked}
                onClick={() => {
                  if (fundUnit !== 'usd') {
                    setFundUnit('usd')
                    rotateIdempotencyKey()
                  }
                }}
              >
                USD
              </Button>
              <Button
                type='button'
                size='sm'
                variant={fundUnit === 'quota' ? 'secondary' : 'ghost'}
                className='h-6 px-2 text-xs'
                disabled={locked}
                onClick={() => {
                  if (fundUnit !== 'quota') {
                    setFundUnit('quota')
                    rotateIdempotencyKey()
                  }
                }}
              >
                {t('Quota')}
              </Button>
            </div>
          </div>
          <Input
            id='approve-initial-fund'
            type='number'
            min='0'
            step={fundUnit === 'usd' ? '0.01' : '1'}
            disabled={locked}
            value={initialFundInput}
            onChange={(e) => {
              setInitialFundInput(e.target.value)
              rotateIdempotencyKey()
            }}
            placeholder={t('Leave blank for 0')}
          />
          {parsedInitialFund !== null && parsedInitialFund > 0 && (
            <>
              <p className='text-muted-foreground text-xs tabular-nums'>
                {t('Converted')}:{' '}
                <strong className='text-foreground'>
                  {formatQuotaWithCurrency(parsedInitialFund, { locale })}
                </strong>{' '}
                ({formatNumber(parsedInitialFund, locale)} {t('Quota')})
              </p>
              <div className='bg-muted/30 flex items-center justify-between gap-2 rounded-md border px-2.5 py-1.5 text-xs'>
                <div className='min-w-0'>
                  <span className='text-muted-foreground'>
                    {t('Idempotency Key')}:{' '}
                  </span>
                  <code className='font-mono break-all'>{idempotencyKey}</code>
                </div>
                <CopyButton
                  value={idempotencyKey}
                  size='sm'
                  tooltip={t('Copy')}
                />
              </div>
            </>
          )}
        </div>

        <div className='space-y-1.5 sm:col-span-2'>
          <Label htmlFor='approve-review-remark'>
            {t('Approval Remark (Optional)')}
          </Label>
          <Textarea
            id='approve-review-remark'
            rows={2}
            maxLength={255}
            disabled={locked}
            value={reviewRemark}
            onChange={(e) => setReviewRemark(e.target.value)}
            placeholder={t('Optional note shown to the applicant')}
          />
        </div>
      </div>
    </Dialog>
  )
}
