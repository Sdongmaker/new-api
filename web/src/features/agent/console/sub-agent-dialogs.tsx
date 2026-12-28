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

import { ConfirmDialog } from '@/components/confirm-dialog'
import { CopyButton } from '@/components/copy-button'
import { Dialog } from '@/components/dialog'
import { ErrorState } from '@/components/error-state'
import { MultiSelect, type Option } from '@/components/multi-select'
import { PasswordInput } from '@/components/password-input'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'
import { useSystemConfig } from '@/hooks/use-system-config'
import { toIntlLocale } from '@/i18n/languages'
import { formatQuotaWithCurrency } from '@/lib/currency'
import { formatNumber } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'
import { getServerErrorMessage } from '@/lib/server-error-message'
import { useAuthStore } from '@/stores/auth-store'

import {
  createSubAgent,
  getAgentPricingCatalog,
  listAgentUsableGroups,
  recallSubAgentQuota,
  transferSubAgentQuota,
  updateSubAgent,
} from '../api'
import { AGENT_LEVEL, AGENT_QUERY_KEYS, AGENT_STATUS } from '../constants'
import {
  extractAgentServerConflict,
  generateIdempotencyKey,
  normalizeSubdomainPrefixInput,
  parseQuotaFromInput,
  shouldRetryAgentReadQuery,
  validateHttpsLogoUrl,
  validateSubdomainPrefix,
} from '../lib/helpers'
import { formatRatioNumber, parsePositiveDecimal } from '../lib/pricing'
import type { SubAgentRow } from '../types'

const BUILTIN_RESERVED_PREFIXES = [
  'www',
  'api',
  'admin',
  'root',
  'new',
  'mail',
  'smtp',
  'ftp',
  'cdn',
  'static',
  'assets',
  'status',
  'docs',
  'support',
  'help',
  'billing',
  'pay',
  'auth',
  'oauth',
  'login',
] as const

interface CreateSubAgentDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  parentLevel: number
  parentMaxSubAgents?: number
  rootDomain: string
}

export function CreateSubAgentDialog(props: CreateSubAgentDialogProps) {
  if (!props.open) return null
  return <CreateSubAgentDialogContent key='create-sub-agent' {...props} />
}

function CreateSubAgentDialogContent(props: CreateSubAgentDialogProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const queryClient = useQueryClient()
  const { currency } = useSystemConfig()
  const quotaPerUnit = currency.quotaPerUnit || 500000
  const storeMaxSubAgents = useAuthStore(
    (s) => s.auth.user?.agent_info?.max_sub_agents
  )
  const effectiveParentMaxSubAgents =
    props.parentMaxSubAgents ?? storeMaxSubAgents ?? 0
  const maxAllowedChildSubAgents = Math.min(
    Math.max(0, effectiveParentMaxSubAgents),
    100
  )
  const canGrantSubAgents = props.parentLevel === AGENT_LEVEL.L1

  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const [email, setEmail] = useState('')
  const [name, setName] = useState('')
  const [brandName, setBrandName] = useState('')
  const [subdomainPrefix, setSubdomainPrefix] = useState('')
  const [contactInfo, setContactInfo] = useState('')
  const [logoUrl, setLogoUrl] = useState('')
  const [defaultWholesaleRatio, setDefaultWholesaleRatio] = useState('')
  const [allowedModels, setAllowedModels] = useState<string[]>([])
  const [allowedGroups, setAllowedGroups] = useState<string[]>([])
  const [defaultSubUserGroup, setDefaultSubUserGroup] = useState('default')
  const [maxSubUsers, setMaxSubUsers] = useState('500')
  const [allowCreateSubAgent, setAllowCreateSubAgent] = useState(false)
  const [maxSubAgents, setMaxSubAgents] = useState('0')
  const [allowSubOnlineTopUp, setAllowSubOnlineTopUp] = useState(true)
  const [allowSelfOnlineTopUp, setAllowSelfOnlineTopUp] = useState(true)
  const [initialTransferUsd, setInitialTransferUsd] = useState('')
  const [idempotencyKey, setIdempotencyKey] = useState(() =>
    generateIdempotencyKey('subag-init')
  )
  const [remark, setRemark] = useState('')
  const [formError, setFormError] = useState<string | null>(null)
  const [fieldErrors, setFieldErrors] = useState<{
    name?: string
    brandName?: string
    subdomainPrefix?: string
  }>({})

  const catalogQuery = useQuery({
    queryKey: AGENT_QUERY_KEYS.pricingCatalog,
    queryFn: getAgentPricingCatalog,
    enabled: props.open,
    staleTime: 60 * 1000,
    retry: shouldRetryAgentReadQuery,
  })
  const catalog = catalogQuery.data

  const groupsQuery = useQuery({
    queryKey: AGENT_QUERY_KEYS.agentUsableGroups,
    queryFn: listAgentUsableGroups,
    enabled: props.open,
    staleTime: 5 * 60 * 1000,
    retry: shouldRetryAgentReadQuery,
  })
  const usableGroups = useMemo(
    () => groupsQuery.data ?? [],
    [groupsQuery.data]
  )
  const referenceLoadError = catalogQuery.isError || groupsQuery.isError
  const catalogUnavailable =
    catalogQuery.isLoading || catalogQuery.isError || !catalog

  const parentEffWholesaleStr =
    catalog?.effective_default_wholesale_ratio ??
    catalog?.default_wholesale_ratio ??
    '1.0'
  const parentEffWholesaleNum =
    parsePositiveDecimal(parentEffWholesaleStr) ?? 1

  const effectiveWholesaleInput =
    defaultWholesaleRatio !== ''
      ? defaultWholesaleRatio
      : formatRatioNumber(parentEffWholesaleNum, 4)

  const modelOptions = useMemo<Option[]>(
    () =>
      (catalog?.items ?? []).map((item) => ({
        label: item.model_name,
        value: item.model_name,
      })),
    [catalog]
  )

  const groupOptions = useMemo<Option[]>(
    () => usableGroups.map((g) => ({ label: g, value: g })),
    [usableGroups]
  )

  const prefixCheck = validateSubdomainPrefix(
    subdomainPrefix,
    BUILTIN_RESERVED_PREFIXES
  )

  const initialTransferQuota =
    initialTransferUsd.trim() === ''
      ? 0
      : (parseQuotaFromInput(initialTransferUsd, 'usd', quotaPerUnit) ?? -1)

  const handleAllowedGroupsChange = (nextGroups: string[]) => {
    setAllowedGroups(nextGroups)
    if (
      nextGroups.length > 0 &&
      !nextGroups.includes(defaultSubUserGroup.trim() || 'default')
    ) {
      setDefaultSubUserGroup(nextGroups[0])
    }
  }

  const saveMutation = useMutation({
    mutationFn: async () => {
      if (!username.trim()) {
        throw new Error(t('Username is required'))
      }
      if (password.length < 8) {
        throw new Error(t('Password must be at least 8 characters'))
      }
      if (!name.trim()) {
        throw new Error(t('Agent name is required'))
      }
      if (!prefixCheck.valid) {
        throw new Error(t(prefixCheck.errorKey ?? 'Invalid subdomain prefix'))
      }
      const parsedRatio = parsePositiveDecimal(effectiveWholesaleInput)
      if (parsedRatio === null || parsedRatio < 0.000001 || parsedRatio > 100) {
        throw new Error(t('Wholesale ratio must be between 0.000001 and 100'))
      }
      if (parsedRatio < parentEffWholesaleNum) {
        throw new Error(
          t('Child wholesale ratio cannot be lower than parent wholesale ratio')
        )
      }
      if (!validateHttpsLogoUrl(logoUrl)) {
        throw new Error(t('Logo URL must be a valid HTTPS URL'))
      }
      const trimmedDefaultGroup = defaultSubUserGroup.trim() || 'default'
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
      const grantSubAgents = canGrantSubAgents && allowCreateSubAgent
      let resolvedMaxSubAgents = 0
      if (grantSubAgents) {
        const parsedMaxSubAgents = Number(maxSubAgents)
        if (
          maxAllowedChildSubAgents < 1 ||
          !Number.isInteger(parsedMaxSubAgents) ||
          parsedMaxSubAgents < 1 ||
          parsedMaxSubAgents > maxAllowedChildSubAgents
        ) {
          throw new Error(
            t('Max sub-agents must be an integer between 1 and {{max}}', {
              max: Math.max(1, maxAllowedChildSubAgents),
            })
          )
        }
        resolvedMaxSubAgents = parsedMaxSubAgents
      }
      if (initialTransferQuota < 0) {
        throw new Error(
          t('Initial transfer amount must be a non-negative number')
        )
      }

      return createSubAgent({
        username: username.trim(),
        password,
        email: email.trim() || undefined,
        name: name.trim(),
        brand_name: brandName.trim() || undefined,
        subdomain_prefix: prefixCheck.normalized,
        contact_info: contactInfo.trim() || undefined,
        logo_url: logoUrl.trim() || undefined,
        default_wholesale_ratio: effectiveWholesaleInput.trim(),
        allowed_models: allowedModels,
        allowed_groups: allowedGroups,
        default_sub_user_group: trimmedDefaultGroup,
        max_sub_users: parsedMaxSub,
        allow_create_sub_agent: grantSubAgents ? 1 : 0,
        max_sub_agents: resolvedMaxSubAgents,
        allow_sub_online_topup: allowSubOnlineTopUp,
        allow_self_online_topup: allowSelfOnlineTopUp,
        initial_transfer_quota: initialTransferQuota,
        idempotency_key: initialTransferQuota > 0 ? idempotencyKey : undefined,
        remark: remark.trim() || undefined,
      })
    },
    meta: { errorToast: false },
    onSuccess: () => {
      toast.success(t('Sub-agent created successfully'))
      void queryClient.invalidateQueries({ queryKey: AGENT_QUERY_KEYS.all })
      props.onOpenChange(false)
    },
    onError: (err) => {
      const msg = getServerErrorMessage(err, t('Failed to create sub-agent'))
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

  return (
    <Dialog
      open={props.open}
      onOpenChange={props.onOpenChange}
      title={t('Create Sub-Agent')}
      description={
        canGrantSubAgents
          ? t(
              'Provision a direct Level-2 sub-agent account with its own subdomain and wholesale pricing.'
            )
          : t(
              'Provision a direct Level-3 sub-agent account with its own subdomain and wholesale pricing.'
            )
      }
      contentClassName='sm:max-w-2xl'
      contentHeight='min(74vh, 660px)'
      bodyClassName='space-y-4'
      footer={
        <>
          <Button
            type='button'
            variant='outline'
            onClick={() => props.onOpenChange(false)}
            disabled={saveMutation.isPending}
          >
            {t('Cancel')}
          </Button>
          <Button
            type='button'
            onClick={() => {
              setFormError(null)
              setFieldErrors({})
              saveMutation.mutate()
            }}
            disabled={saveMutation.isPending || catalogUnavailable}
          >
            {saveMutation.isPending ? t('Creating...') : t('Create Sub-Agent')}
          </Button>
        </>
      }
    >
      {referenceLoadError && (
        <ErrorState
          onRetry={() => {
            void catalogQuery.refetch()
            void groupsQuery.refetch()
          }}
        />
      )}

      {formError && (
        <div className='bg-destructive/10 text-destructive rounded-md border border-destructive/30 px-3 py-2 text-sm'>
          {formError}
        </div>
      )}

      <div className='grid gap-4 sm:grid-cols-2'>
        <div className='space-y-1.5'>
          <Label htmlFor='subag-username'>{t('Username')}</Label>
          <Input
            id='subag-username'
            disabled={saveMutation.isPending}
            value={username}
            onChange={(e) => {
              setUsername(e.target.value)
              setIdempotencyKey(generateIdempotencyKey('subag-init'))
            }}
            placeholder={t('Sub-agent login username')}
          />
        </div>

        <div className='space-y-1.5'>
          <Label htmlFor='subag-email'>{t('Email (Optional)')}</Label>
          <Input
            id='subag-email'
            type='email'
            disabled={saveMutation.isPending}
            value={email}
            onChange={(e) => setEmail(e.target.value)}
            placeholder='subagent@example.com'
          />
        </div>

        <div className='space-y-1.5 sm:col-span-2'>
          <Label htmlFor='subag-password'>{t('Password')}</Label>
          <PasswordInput
            id='subag-password'
            disabled={saveMutation.isPending}
            value={password}
            onChange={(e) => setPassword(e.target.value)}
            placeholder={t('At least 8 characters')}
          />
        </div>

        <div className='space-y-1.5'>
          <Label htmlFor='subag-name'>{t('Agent Name')}</Label>
          <Input
            id='subag-name'
            disabled={saveMutation.isPending}
            aria-invalid={Boolean(fieldErrors.name)}
            value={name}
            onChange={(e) => {
              setName(e.target.value)
              setFieldErrors((prev) =>
                prev.name ? { ...prev, name: undefined } : prev
              )
            }}
            placeholder={t('Display name for this sub-agent')}
          />
          {fieldErrors.name && (
            <p className='text-destructive text-xs'>{fieldErrors.name}</p>
          )}
        </div>

        <div className='space-y-1.5'>
          <Label htmlFor='subag-brand'>{t('White-Label Brand Name')}</Label>
          <Input
            id='subag-brand'
            disabled={saveMutation.isPending}
            aria-invalid={Boolean(fieldErrors.brandName)}
            value={brandName}
            onChange={(e) => {
              setBrandName(e.target.value)
              setFieldErrors((prev) =>
                prev.brandName ? { ...prev, brandName: undefined } : prev
              )
            }}
            placeholder={t('Shown on sub-agent portal')}
          />
          {fieldErrors.brandName && (
            <p className='text-destructive text-xs'>{fieldErrors.brandName}</p>
          )}
        </div>

        <div className='space-y-1.5 sm:col-span-2'>
          <Label htmlFor='subag-prefix'>{t('Subdomain Prefix')}</Label>
          <div className='flex items-center gap-2'>
            <Input
              id='subag-prefix'
              disabled={saveMutation.isPending}
              aria-invalid={Boolean(
                fieldErrors.subdomainPrefix ||
                  (subdomainPrefix.trim() && !prefixCheck.valid)
              )}
              value={subdomainPrefix}
              onChange={(e) => {
                const { value } = normalizeSubdomainPrefixInput(
                  e.target.value,
                  props.rootDomain
                )
                setSubdomainPrefix(value)
                setFieldErrors((prev) =>
                  prev.subdomainPrefix
                    ? { ...prev, subdomainPrefix: undefined }
                    : prev
                )
              }}
              placeholder='bob'
            />
            <span className='text-muted-foreground shrink-0 font-mono text-xs'>
              .{props.rootDomain}
            </span>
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
              https://{prefixCheck.normalized || '<prefix>'}.{props.rootDomain}
            </code>
          </p>
        </div>

        <div className='space-y-1.5'>
          <Label htmlFor='subag-contact'>{t('Contact Info')}</Label>
          <Input
            id='subag-contact'
            disabled={saveMutation.isPending}
            value={contactInfo}
            onChange={(e) => setContactInfo(e.target.value)}
            placeholder={t('Telegram @username or support email')}
          />
        </div>

        <div className='space-y-1.5'>
          <Label htmlFor='subag-logo'>{t('Logo URL (HTTPS)')}</Label>
          <Input
            id='subag-logo'
            disabled={saveMutation.isPending}
            value={logoUrl}
            onChange={(e) => setLogoUrl(e.target.value)}
            placeholder='https://example.com/logo.png'
          />
        </div>

        <div className='space-y-1.5'>
          <Label htmlFor='subag-wholesale'>{t('Default Wholesale Ratio')}</Label>
          <Input
            id='subag-wholesale'
            type='number'
            step='0.01'
            min={String(parentEffWholesaleNum)}
            max='100'
            disabled={saveMutation.isPending}
            value={effectiveWholesaleInput}
            onChange={(e) => setDefaultWholesaleRatio(e.target.value)}
          />
          <p className='text-muted-foreground text-xs'>
            {t('Must be >= your effective wholesale ratio ({{ratio}}x).', {
              ratio: formatRatioNumber(parentEffWholesaleNum),
            })}
          </p>
        </div>

        <div className='space-y-1.5'>
          <Label htmlFor='subag-max-users'>{t('Max Sub-Users')}</Label>
          <Input
            id='subag-max-users'
            type='number'
            min={1}
            disabled={saveMutation.isPending}
            value={maxSubUsers}
            onChange={(e) => setMaxSubUsers(e.target.value)}
          />
        </div>

        <div className='space-y-1.5 sm:col-span-2'>
          <Label>{t('Allowed Models (Empty = Inherit All Yours)')}</Label>
          <MultiSelect
            options={modelOptions}
            selected={allowedModels}
            onChange={setAllowedModels}
            maxVisibleChips={8}
            placeholder={t('Select allowed models from your catalog...')}
          />
        </div>

        <div className='space-y-1.5'>
          <Label>{t('Allowed Groups (Empty = Inherit Yours)')}</Label>
          <MultiSelect
            options={groupOptions}
            selected={allowedGroups}
            onChange={handleAllowedGroupsChange}
            placeholder={t('Select allowed groups...')}
          />
        </div>

        <div className='space-y-1.5'>
          <Label htmlFor='subag-default-group'>
            {t('Default Sub-User Group')}
          </Label>
          <Input
            id='subag-default-group'
            disabled={saveMutation.isPending}
            value={defaultSubUserGroup}
            onChange={(e) => setDefaultSubUserGroup(e.target.value)}
            placeholder='default'
          />
        </div>

        {canGrantSubAgents && (
          <div className='grid gap-3 rounded-lg border p-3 sm:col-span-2 sm:grid-cols-2 sm:items-center'>
            <div className='flex items-center justify-between gap-2'>
              <div>
                <Label htmlFor='subag-allow-children'>
                  {t('Allow Creating Sub-Agents')}
                </Label>
                <p className='text-muted-foreground text-xs'>
                  {maxAllowedChildSubAgents < 1
                    ? t('Your account sub-agent limit does not permit delegation.')
                    : t('Permit this L2 sub-agent to create Level-3 sub-agents.')}
                </p>
              </div>
              <Switch
                id='subag-allow-children'
                disabled={
                  saveMutation.isPending || maxAllowedChildSubAgents < 1
                }
                checked={allowCreateSubAgent}
                onCheckedChange={(checked) => {
                  setAllowCreateSubAgent(checked)
                  if (checked) {
                    const current = Number(maxSubAgents)
                    if (
                      !Number.isInteger(current) ||
                      current < 1 ||
                      current > maxAllowedChildSubAgents
                    ) {
                      setMaxSubAgents(
                        String(
                          Math.min(10, Math.max(1, maxAllowedChildSubAgents))
                        )
                      )
                    }
                  }
                }}
              />
            </div>
            <div className='space-y-1.5'>
              <Label htmlFor='subag-max-children'>
                {t('Max Direct Sub-Agents')}
              </Label>
              <Input
                id='subag-max-children'
                type='number'
                min={1}
                max={Math.max(1, maxAllowedChildSubAgents)}
                disabled={
                  saveMutation.isPending ||
                  !allowCreateSubAgent ||
                  maxAllowedChildSubAgents < 1
                }
                value={maxSubAgents}
                onChange={(e) => setMaxSubAgents(e.target.value)}
              />
              {maxAllowedChildSubAgents >= 1 && (
                <p className='text-muted-foreground text-xs'>
                  {t('Allowed range: 1–{{max}}', {
                    max: maxAllowedChildSubAgents,
                  })}
                </p>
              )}
            </div>
          </div>
        )}

        <div className='flex items-center justify-between rounded-lg border px-3 py-2'>
          <div>
            <Label htmlFor='subag-sub-online-topup'>
              {t('Allow Customer Online Top-Up')}
            </Label>
            <p className='text-muted-foreground text-xs'>
              {t('Allow end customers on this portal to recharge online.')}
            </p>
          </div>
          <Switch
            id='subag-sub-online-topup'
            disabled={saveMutation.isPending}
            checked={allowSubOnlineTopUp}
            onCheckedChange={setAllowSubOnlineTopUp}
          />
        </div>

        <div className='flex items-center justify-between rounded-lg border px-3 py-2'>
          <div>
            <Label htmlFor='subag-self-online-topup'>
              {t('Allow Agent Online Self-Funding')}
            </Label>
            <p className='text-muted-foreground text-xs'>
              {t('Allow this sub-agent to fund their own wallet online.')}
            </p>
          </div>
          <Switch
            id='subag-self-online-topup'
            disabled={saveMutation.isPending}
            checked={allowSelfOnlineTopUp}
            onCheckedChange={setAllowSelfOnlineTopUp}
          />
        </div>

        <div className='space-y-1.5 sm:col-span-2'>
          <Label htmlFor='subag-initial-transfer'>
            {t('Initial Quota Transfer (USD, Optional)')}
          </Label>
          <Input
            id='subag-initial-transfer'
            type='number'
            min='0'
            step='0.01'
            disabled={saveMutation.isPending}
            value={initialTransferUsd}
            onChange={(e) => {
              setInitialTransferUsd(e.target.value)
              setIdempotencyKey(generateIdempotencyKey('subag-init'))
            }}
            placeholder='0.00'
          />
          {initialTransferQuota > 0 && (
            <div className='space-y-1.5'>
              <p className='text-muted-foreground text-xs tabular-nums'>
                {t('Will transfer')}:{' '}
                <strong className='text-foreground'>
                  {formatQuotaWithCurrency(initialTransferQuota, { locale })}
                </strong>{' '}
                ({formatNumber(initialTransferQuota, locale)} {t('Quota')})
              </p>
              <div className='bg-muted/30 flex items-center justify-between gap-2 rounded-md border px-3 py-1.5 text-xs'>
                <div className='min-w-0'>
                  <span className='text-muted-foreground'>
                    {t('Reference No.')}:{' '}
                  </span>
                  <code className='font-mono break-all'>{idempotencyKey}</code>
                </div>
                <CopyButton
                  value={idempotencyKey}
                  size='sm'
                  tooltip={t('Copy')}
                />
              </div>
            </div>
          )}
        </div>

        <div className='space-y-1.5 sm:col-span-2'>
          <Label htmlFor='subag-remark'>{t('Remark')}</Label>
          <Textarea
            id='subag-remark'
            rows={2}
            disabled={saveMutation.isPending}
            value={remark}
            onChange={(e) => setRemark(e.target.value)}
            placeholder={t('Optional internal notes')}
          />
        </div>
      </div>
    </Dialog>
  )
}

interface EditSubAgentDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  subAgent: SubAgentRow | null
  parentLevel: number
  parentMaxSubAgents?: number
}

export function EditSubAgentDialog(props: EditSubAgentDialogProps) {
  if (!props.open || !props.subAgent) return null
  return (
    <EditSubAgentDialogContent
      key={`edit-subag-${props.subAgent.id}`}
      open={props.open}
      onOpenChange={props.onOpenChange}
      subAgent={props.subAgent}
      parentLevel={props.parentLevel}
      parentMaxSubAgents={props.parentMaxSubAgents}
    />
  )
}

function EditSubAgentDialogContent(props: {
  open: boolean
  onOpenChange: (open: boolean) => void
  subAgent: SubAgentRow
  parentLevel: number
  parentMaxSubAgents?: number
}) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const storeMaxSubAgents = useAuthStore(
    (s) => s.auth.user?.agent_info?.max_sub_agents
  )
  const effectiveParentMaxSubAgents =
    props.parentMaxSubAgents ?? storeMaxSubAgents ?? 0
  const maxAllowedChildSubAgents = Math.min(
    Math.max(0, effectiveParentMaxSubAgents),
    100
  )
  const canGrantSubAgents =
    props.parentLevel === AGENT_LEVEL.L1 &&
    props.subAgent.level < AGENT_LEVEL.L3

  const [name, setName] = useState(() => props.subAgent.name)
  const [status, setStatus] = useState(() => String(props.subAgent.status))
  const [defaultWholesaleRatio, setDefaultWholesaleRatio] = useState(
    () => props.subAgent.default_wholesale_ratio || '1.0'
  )
  const [allowedModels, setAllowedModels] = useState<string[]>(
    () => props.subAgent.allowed_models ?? []
  )
  const [allowedGroups, setAllowedGroups] = useState<string[]>(
    () => props.subAgent.allowed_groups ?? []
  )
  const [defaultSubUserGroup, setDefaultSubUserGroup] = useState(
    () => props.subAgent.default_sub_user_group || 'default'
  )
  const [maxSubUsers, setMaxSubUsers] = useState(() =>
    String(props.subAgent.max_sub_users || 500)
  )
  const [allowCreateSubAgent, setAllowCreateSubAgent] = useState(
    () => props.subAgent.allow_create_sub_agent !== 0
  )
  const [maxSubAgents, setMaxSubAgents] = useState(() =>
    String(props.subAgent.max_sub_agents ?? 0)
  )
  const [brandName, setBrandName] = useState(
    () => props.subAgent.brand_name || ''
  )
  const [logoUrl, setLogoUrl] = useState(() => props.subAgent.logo_url || '')
  const [contactInfo, setContactInfo] = useState(
    () => props.subAgent.contact_info || ''
  )
  const [allowSubOnlineTopUp, setAllowSubOnlineTopUp] = useState(
    () => props.subAgent.allow_sub_online_topup !== false
  )
  const [allowSelfOnlineTopUp, setAllowSelfOnlineTopUp] = useState(
    () => props.subAgent.allow_self_online_topup !== false
  )
  const [remark, setRemark] = useState(() => props.subAgent.remark || '')
  const [formError, setFormError] = useState<string | null>(null)
  const [fieldErrors, setFieldErrors] = useState<{
    name?: string
    brandName?: string
  }>({})
  const [confirmDowngradeOpen, setConfirmDowngradeOpen] = useState(false)

  const statusItems = useMemo<Record<string, string>>(
    () => ({
      [String(AGENT_STATUS.ACTIVE)]: t('Active'),
      [String(AGENT_STATUS.SUSPENDED)]: t('Suspended'),
      [String(AGENT_STATUS.DISABLED)]: t('Disabled'),
    }),
    [t]
  )

  const isStatusDowngrade =
    props.subAgent.status === AGENT_STATUS.ACTIVE &&
    Number(status) !== AGENT_STATUS.ACTIVE

  const catalogQuery = useQuery({
    queryKey: AGENT_QUERY_KEYS.pricingCatalog,
    queryFn: getAgentPricingCatalog,
    enabled: props.open,
    staleTime: 60 * 1000,
    retry: shouldRetryAgentReadQuery,
  })
  const catalog = catalogQuery.data

  const groupsQuery = useQuery({
    queryKey: AGENT_QUERY_KEYS.agentUsableGroups,
    queryFn: listAgentUsableGroups,
    enabled: props.open,
    staleTime: 5 * 60 * 1000,
    retry: shouldRetryAgentReadQuery,
  })
  const usableGroups = useMemo(
    () => groupsQuery.data ?? [],
    [groupsQuery.data]
  )
  const referenceLoadError = catalogQuery.isError || groupsQuery.isError
  const catalogUnavailable =
    catalogQuery.isLoading || catalogQuery.isError || !catalog

  const parentEffWholesaleNum =
    parsePositiveDecimal(
      catalog?.effective_default_wholesale_ratio ??
        catalog?.default_wholesale_ratio ??
        '1'
    ) ?? 1

  const modelOptions = useMemo<Option[]>(
    () =>
      (catalog?.items ?? []).map((item) => ({
        label: item.model_name,
        value: item.model_name,
      })),
    [catalog]
  )

  const groupOptions = useMemo<Option[]>(
    () => usableGroups.map((g) => ({ label: g, value: g })),
    [usableGroups]
  )

  const handleAllowedGroupsChange = (nextGroups: string[]) => {
    setAllowedGroups(nextGroups)
    if (
      nextGroups.length > 0 &&
      !nextGroups.includes(defaultSubUserGroup.trim() || 'default')
    ) {
      setDefaultSubUserGroup(nextGroups[0])
    }
  }

  const saveMutation = useMutation({
    mutationFn: async () => {
      if (!name.trim()) {
        throw new Error(t('Agent name is required'))
      }
      const parsedRatio = parsePositiveDecimal(defaultWholesaleRatio)
      if (parsedRatio === null || parsedRatio < 0.000001 || parsedRatio > 100) {
        throw new Error(t('Wholesale ratio must be between 0.000001 and 100'))
      }
      if (parsedRatio < parentEffWholesaleNum) {
        throw new Error(
          t('Child wholesale ratio cannot be lower than parent wholesale ratio')
        )
      }
      if (!validateHttpsLogoUrl(logoUrl)) {
        throw new Error(t('Logo URL must be a valid HTTPS URL'))
      }
      const trimmedDefaultGroup = defaultSubUserGroup.trim() || 'default'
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
      const grantSubAgents = canGrantSubAgents && allowCreateSubAgent
      let resolvedMaxSubAgents = 0
      if (grantSubAgents) {
        const parsedMaxSubAgents = Number(maxSubAgents)
        if (
          maxAllowedChildSubAgents < 1 ||
          !Number.isInteger(parsedMaxSubAgents) ||
          parsedMaxSubAgents < 1 ||
          parsedMaxSubAgents > maxAllowedChildSubAgents
        ) {
          throw new Error(
            t('Max sub-agents must be an integer between 1 and {{max}}', {
              max: Math.max(1, maxAllowedChildSubAgents),
            })
          )
        }
        resolvedMaxSubAgents = parsedMaxSubAgents
      }

      return updateSubAgent(props.subAgent.id, {
        name: name.trim(),
        status: Number(status),
        default_wholesale_ratio: defaultWholesaleRatio.trim(),
        allowed_models: allowedModels,
        allowed_groups: allowedGroups,
        default_sub_user_group: trimmedDefaultGroup,
        max_sub_users: parsedMaxSub,
        allow_create_sub_agent: grantSubAgents ? 1 : 0,
        max_sub_agents: resolvedMaxSubAgents,
        brand_name: brandName.trim(),
        logo_url: logoUrl.trim(),
        contact_info: contactInfo.trim(),
        allow_sub_online_topup: allowSubOnlineTopUp,
        allow_self_online_topup: allowSelfOnlineTopUp,
        remark: remark.trim(),
      })
    },
    meta: { errorToast: false },
    onSuccess: (res) => {
      setConfirmDowngradeOpen(false)
      toast.success(t('Sub-agent updated successfully'))
      const warningsCount = res.inversion_warnings?.length ?? 0
      if (warningsCount > 0) {
        toast.warning(
          t(
            '{{count}} downstream pricing rule(s) hit the cost floor (0% margin) due to the wholesale increase.',
            { count: warningsCount }
          )
        )
      } else if (res.has_downstream_inversions) {
        toast.warning(
          t(
            'One or more downstream pricing rules hit the cost floor (0% margin) due to the wholesale increase.'
          )
        )
      }
      void queryClient.invalidateQueries({ queryKey: AGENT_QUERY_KEYS.all })
      props.onOpenChange(false)
    },
    onError: (err) => {
      setConfirmDowngradeOpen(false)
      const msg = getServerErrorMessage(err, t('Failed to update sub-agent'))
      setFormError(msg)
      const conflict = extractAgentServerConflict(err, msg)
      if (conflict?.field === 'name') {
        setFieldErrors((prev) => ({ ...prev, name: conflict.message }))
      } else if (conflict?.field === 'brand_name') {
        setFieldErrors((prev) => ({ ...prev, brandName: conflict.message }))
      }
    },
  })

  const handleSubmitClick = () => {
    setFormError(null)
    setFieldErrors({})
    if (isStatusDowngrade) {
      setConfirmDowngradeOpen(true)
      return
    }
    saveMutation.mutate()
  }

  return (
    <>
      <Dialog
        open={props.open}
        onOpenChange={props.onOpenChange}
        title={t('Edit Sub-Agent ({{code}})', { code: props.subAgent.code })}
        description={t(
          'Manage status, wholesale ratio, whitelists, and online top-up permissions.'
        )}
        contentClassName='sm:max-w-2xl'
        contentHeight='min(74vh, 660px)'
        bodyClassName='space-y-4'
        footer={
          <>
            <Button
              type='button'
              variant='outline'
              onClick={() => props.onOpenChange(false)}
              disabled={saveMutation.isPending}
            >
              {t('Cancel')}
            </Button>
            <Button
              type='button'
              variant={isStatusDowngrade ? 'destructive' : 'default'}
              onClick={handleSubmitClick}
              disabled={saveMutation.isPending || catalogUnavailable}
            >
              {saveMutation.isPending ? t('Saving...') : t('Save Changes')}
            </Button>
          </>
        }
      >
        {referenceLoadError && (
          <ErrorState
            onRetry={() => {
              void catalogQuery.refetch()
              void groupsQuery.refetch()
            }}
          />
        )}

        {formError && (
          <div className='bg-destructive/10 text-destructive rounded-md border border-destructive/30 px-3 py-2 text-sm'>
            {formError}
          </div>
        )}

        <div className='grid gap-4 sm:grid-cols-2'>
          <div className='space-y-1.5'>
            <Label htmlFor='edit-subag-name'>{t('Agent Name')}</Label>
            <Input
              id='edit-subag-name'
              disabled={saveMutation.isPending}
              aria-invalid={Boolean(fieldErrors.name)}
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
            <Label>{t('Status')}</Label>
            <Select
              disabled={saveMutation.isPending}
              value={status}
              items={statusItems}
              onValueChange={(v) => v && setStatus(v)}
            >
              <SelectTrigger className='w-full'>
                <SelectValue>
                  {statusItems[status] ?? t('Active')}
                </SelectValue>
              </SelectTrigger>
              <SelectContent>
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
          </div>

          {isStatusDowngrade && (
            <Alert variant='destructive' className='sm:col-span-2'>
              <AlertTriangle className='size-4' aria-hidden='true' />
              <AlertTitle>
                {Number(status) === AGENT_STATUS.DISABLED
                  ? t('Disabling cascades to all downstream users')
                  : t('Suspending cascades to all downstream users')}
              </AlertTitle>
              <AlertDescription>
                {t(
                  'This change immediately affects this sub-agent, all of its customers, and any Level-3 sub-agents under it.'
                )}
              </AlertDescription>
            </Alert>
          )}

          <div className='space-y-1.5 sm:col-span-2'>
            <Label htmlFor='edit-subag-prefix'>{t('Subdomain Prefix')}</Label>
            <Input
              id='edit-subag-prefix'
              value={props.subAgent.subdomain_prefix}
              readOnly
              disabled
            />
            <p className='text-muted-foreground text-xs'>
              {t('Subdomain prefix can only be modified by the platform administrator.')}
            </p>
          </div>

          <div className='space-y-1.5'>
            <Label htmlFor='edit-subag-wholesale'>
              {t('Default Wholesale Ratio')}
            </Label>
            <Input
              id='edit-subag-wholesale'
              type='number'
              step='0.01'
              min={String(parentEffWholesaleNum)}
              max='100'
              disabled={saveMutation.isPending}
              value={defaultWholesaleRatio}
              onChange={(e) => setDefaultWholesaleRatio(e.target.value)}
            />
            <p className='text-muted-foreground text-xs'>
              {t('Must be >= your effective wholesale ratio ({{ratio}}x).', {
                ratio: formatRatioNumber(parentEffWholesaleNum),
              })}
            </p>
          </div>

          <div className='space-y-1.5'>
            <Label htmlFor='edit-subag-max-users'>{t('Max Sub-Users')}</Label>
            <Input
              id='edit-subag-max-users'
              type='number'
              min={1}
              disabled={saveMutation.isPending}
              value={maxSubUsers}
              onChange={(e) => setMaxSubUsers(e.target.value)}
            />
          </div>

          <div className='space-y-1.5 sm:col-span-2'>
            <Label>{t('Allowed Models (Empty = Inherit All Yours)')}</Label>
            <MultiSelect
              options={modelOptions}
              selected={allowedModels}
              onChange={setAllowedModels}
              maxVisibleChips={8}
              placeholder={t('Select allowed models from your catalog...')}
            />
          </div>

          <div className='space-y-1.5'>
            <Label>{t('Allowed Groups (Empty = Inherit Yours)')}</Label>
            <MultiSelect
              options={groupOptions}
              selected={allowedGroups}
              onChange={handleAllowedGroupsChange}
              placeholder={t('Select allowed groups...')}
            />
          </div>

          <div className='space-y-1.5'>
            <Label htmlFor='edit-subag-default-group'>
              {t('Default Sub-User Group')}
            </Label>
            <Input
              id='edit-subag-default-group'
              disabled={saveMutation.isPending}
              value={defaultSubUserGroup}
              onChange={(e) => setDefaultSubUserGroup(e.target.value)}
            />
          </div>

          {canGrantSubAgents && (
            <div className='grid gap-3 rounded-lg border p-3 sm:col-span-2 sm:grid-cols-2 sm:items-center'>
              <div className='flex items-center justify-between gap-2'>
                <div>
                  <Label htmlFor='edit-subag-allow-children'>
                    {t('Allow Creating Sub-Agents')}
                  </Label>
                  <p className='text-muted-foreground text-xs'>
                    {maxAllowedChildSubAgents < 1
                      ? t('Your account sub-agent limit does not permit delegation.')
                      : t('Permit this L2 sub-agent to create Level-3 sub-agents.')}
                  </p>
                </div>
                <Switch
                  id='edit-subag-allow-children'
                  disabled={
                    saveMutation.isPending ||
                    (!allowCreateSubAgent && maxAllowedChildSubAgents < 1)
                  }
                  checked={allowCreateSubAgent}
                  onCheckedChange={(checked) => {
                    setAllowCreateSubAgent(checked)
                    if (checked) {
                      const current = Number(maxSubAgents)
                      if (
                        !Number.isInteger(current) ||
                        current < 1 ||
                        current > maxAllowedChildSubAgents
                      ) {
                        setMaxSubAgents(
                          String(
                            Math.min(10, Math.max(1, maxAllowedChildSubAgents))
                          )
                        )
                      }
                    }
                  }}
                />
              </div>
              <div className='space-y-1.5'>
                <Label htmlFor='edit-subag-max-children'>
                  {t('Max Direct Sub-Agents')}
                </Label>
                <Input
                  id='edit-subag-max-children'
                  type='number'
                  min={1}
                  max={Math.max(1, maxAllowedChildSubAgents)}
                  disabled={
                    saveMutation.isPending ||
                    !allowCreateSubAgent ||
                    maxAllowedChildSubAgents < 1
                  }
                  value={maxSubAgents}
                  onChange={(e) => setMaxSubAgents(e.target.value)}
                />
                {maxAllowedChildSubAgents >= 1 && (
                  <p className='text-muted-foreground text-xs'>
                    {t('Allowed range: 1–{{max}}', {
                      max: maxAllowedChildSubAgents,
                    })}
                  </p>
                )}
              </div>
            </div>
          )}

          <div className='flex items-center justify-between rounded-lg border px-3 py-2'>
            <div>
              <Label htmlFor='edit-subag-sub-online-topup'>
                {t('Allow Customer Online Top-Up')}
              </Label>
              <p className='text-muted-foreground text-xs'>
                {t('Allow end customers on this portal to recharge online.')}
              </p>
            </div>
            <Switch
              id='edit-subag-sub-online-topup'
              disabled={saveMutation.isPending}
              checked={allowSubOnlineTopUp}
              onCheckedChange={setAllowSubOnlineTopUp}
            />
          </div>

          <div className='flex items-center justify-between rounded-lg border px-3 py-2'>
            <div>
              <Label htmlFor='edit-subag-self-online-topup'>
                {t('Allow Agent Online Self-Funding')}
              </Label>
              <p className='text-muted-foreground text-xs'>
                {t('Allow this sub-agent to fund their own wallet online.')}
              </p>
            </div>
            <Switch
              id='edit-subag-self-online-topup'
              disabled={saveMutation.isPending}
              checked={allowSelfOnlineTopUp}
              onCheckedChange={setAllowSelfOnlineTopUp}
            />
          </div>

          <div className='space-y-1.5'>
            <Label htmlFor='edit-subag-brand'>
              {t('White-Label Brand Name')}
            </Label>
            <Input
              id='edit-subag-brand'
              disabled={saveMutation.isPending}
              aria-invalid={Boolean(fieldErrors.brandName)}
              value={brandName}
              onChange={(e) => {
                setBrandName(e.target.value)
                setFieldErrors((prev) =>
                  prev.brandName ? { ...prev, brandName: undefined } : prev
                )
              }}
            />
            {fieldErrors.brandName && (
              <p className='text-destructive text-xs'>
                {fieldErrors.brandName}
              </p>
            )}
          </div>

          <div className='space-y-1.5'>
            <Label htmlFor='edit-subag-logo'>{t('Logo URL (HTTPS)')}</Label>
            <Input
              id='edit-subag-logo'
              disabled={saveMutation.isPending}
              value={logoUrl}
              onChange={(e) => setLogoUrl(e.target.value)}
            />
          </div>

          <div className='space-y-1.5 sm:col-span-2'>
            <Label htmlFor='edit-subag-contact'>{t('Contact Info')}</Label>
            <Input
              id='edit-subag-contact'
              disabled={saveMutation.isPending}
              value={contactInfo}
              onChange={(e) => setContactInfo(e.target.value)}
              placeholder={t('Telegram @username or support email')}
            />
          </div>

          <div className='space-y-1.5 sm:col-span-2'>
            <Label htmlFor='edit-subag-remark'>{t('Remark')}</Label>
            <Textarea
              id='edit-subag-remark'
              rows={2}
              disabled={saveMutation.isPending}
              value={remark}
              onChange={(e) => setRemark(e.target.value)}
            />
          </div>
        </div>
      </Dialog>

      <ConfirmDialog
        open={confirmDowngradeOpen}
        onOpenChange={setConfirmDowngradeOpen}
        title={
          Number(status) === AGENT_STATUS.DISABLED
            ? t('Confirm Disable Sub-Agent')
            : t('Confirm Suspend Sub-Agent')
        }
        desc={
          Number(status) === AGENT_STATUS.DISABLED
            ? t(
                'Disabling "{{name}}" will immediately cascade to all of its customers and any Level-3 sub-agents, revoking active sessions and taking their portals offline. Continue?',
                { name: props.subAgent.name }
              )
            : t(
                'Suspending "{{name}}" will immediately cascade to all of its customers and any Level-3 sub-agents, taking their portals offline and blocking write/API calls. Continue?',
                { name: props.subAgent.name }
              )
        }
        confirmText={
          Number(status) === AGENT_STATUS.DISABLED
            ? t('Disable Sub-Agent')
            : t('Suspend Sub-Agent')
        }
        destructive
        isLoading={saveMutation.isPending}
        handleConfirm={() => saveMutation.mutate()}
      />
    </>
  )
}

interface SubAgentQuotaDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  subAgent: SubAgentRow | null
  mode: 'transfer' | 'recall'
}

export function SubAgentQuotaDialog(props: SubAgentQuotaDialogProps) {
  if (!props.open || !props.subAgent) return null
  return (
    <SubAgentQuotaDialogContent
      key={`${props.mode}-${props.subAgent.id}`}
      open={props.open}
      onOpenChange={props.onOpenChange}
      subAgent={props.subAgent}
      initialMode={props.mode}
    />
  )
}

function SubAgentQuotaDialogContent(props: {
  open: boolean
  onOpenChange: (open: boolean) => void
  subAgent: SubAgentRow
  initialMode: 'transfer' | 'recall'
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const queryClient = useQueryClient()
  const { currency } = useSystemConfig()
  const quotaPerUnit = currency.quotaPerUnit || 500000

  const [mode, setMode] = useState<'transfer' | 'recall'>(props.initialMode)
  const [unit, setUnit] = useState<'usd' | 'quota'>('usd')
  const [amountInput, setAmountInput] = useState('')
  const [remark, setRemark] = useState('')
  const [idempotencyKey, setIdempotencyKey] = useState(() =>
    generateIdempotencyKey(`subag-${props.initialMode}-${props.subAgent.id}`)
  )

  const rotateKey = (nextMode: 'transfer' | 'recall' = mode) => {
    setIdempotencyKey(
      generateIdempotencyKey(`subag-${nextMode}-${props.subAgent.id}`)
    )
  }

  const parsedQuota = parseQuotaFromInput(amountInput, unit, quotaPerUnit)
  const maxRecallableQuota = Math.max(
    0,
    Math.min(props.subAgent.wallet_quota, props.subAgent.max_recallable_quota)
  )
  const exceedsRecallCap =
    mode === 'recall' &&
    parsedQuota !== null &&
    parsedQuota > maxRecallableQuota

  const moveMutation = useMutation({
    mutationFn: async (vars: {
      action: 'transfer' | 'recall'
      amount: number
      idempotencyKey: string
      remark: string
    }) => {
      if (vars.amount <= 0) {
        throw new Error(t('Please enter a positive amount'))
      }
      if (vars.action === 'recall' && vars.amount > maxRecallableQuota) {
        throw new Error(t('Recall amount exceeds maximum recallable quota'))
      }
      const payload = {
        amount: vars.amount,
        idempotency_key: vars.idempotencyKey,
        remark: vars.remark.trim(),
      }
      return vars.action === 'transfer'
        ? transferSubAgentQuota(props.subAgent.id, payload)
        : recallSubAgentQuota(props.subAgent.id, payload)
    },
    meta: { errorToast: false },
    onSuccess: (res, vars) => {
      if (res.replayed) {
        toast.info(
          t('Request already processed (idempotency replay confirmed)')
        )
      } else {
        toast.success(
          vars.action === 'transfer'
            ? t('Quota transferred to sub-agent')
            : t('Quota recalled from sub-agent')
        )
      }
      void queryClient.invalidateQueries({ queryKey: AGENT_QUERY_KEYS.all })
      props.onOpenChange(false)
    },
    onError: (err) => {
      handleServerError(err, t('Failed to move quota'))
    },
  })

  let confirmQuotaLabel =
    mode === 'transfer' ? t('Confirm Transfer') : t('Confirm Recall')
  if (moveMutation.isPending) {
    confirmQuotaLabel = t('Processing...')
  }

  return (
    <Dialog
      open={props.open}
      onOpenChange={props.onOpenChange}
      title={
        mode === 'transfer'
          ? t('Transfer Quota to Sub-Agent')
          : t('Recall Quota from Sub-Agent')
      }
      description={`${props.subAgent.name} (${props.subAgent.code})`}
      contentClassName='sm:max-w-lg'
      bodyClassName='space-y-4'
      footer={
        <>
          <Button
            type='button'
            variant='outline'
            onClick={() => props.onOpenChange(false)}
            disabled={moveMutation.isPending}
          >
            {t('Cancel')}
          </Button>
          <Button
            type='button'
            variant={mode === 'recall' ? 'destructive' : 'default'}
            onClick={() =>
              moveMutation.mutate({
                action: mode,
                amount: parsedQuota ?? 0,
                idempotencyKey,
                remark,
              })
            }
            disabled={
              moveMutation.isPending ||
              parsedQuota === null ||
              parsedQuota <= 0 ||
              exceedsRecallCap
            }
          >
            {confirmQuotaLabel}
          </Button>
        </>
      }
    >
      <div className='flex gap-2'>
        <Button
          type='button'
          size='sm'
          variant={mode === 'transfer' ? 'default' : 'outline'}
          disabled={moveMutation.isPending}
          onClick={() => {
            if (mode !== 'transfer') {
              setMode('transfer')
              rotateKey('transfer')
            }
          }}
        >
          {t('Transfer')}
        </Button>
        <Button
          type='button'
          size='sm'
          variant={mode === 'recall' ? 'destructive' : 'outline'}
          disabled={moveMutation.isPending}
          onClick={() => {
            if (mode !== 'recall') {
              setMode('recall')
              rotateKey('recall')
            }
          }}
        >
          {t('Recall')}
        </Button>
      </div>

      <div className='bg-muted/40 space-y-2 rounded-lg border px-3 py-2.5 text-sm'>
        <div className='flex items-center justify-between'>
          <span className='text-muted-foreground'>{t('Sub-Agent Wallet')}</span>
          <div className='text-right tabular-nums'>
            <div className='font-semibold'>
              {formatQuotaWithCurrency(props.subAgent.wallet_quota, { locale })}
            </div>
            <div className='text-muted-foreground font-mono text-xs'>
              {formatNumber(props.subAgent.wallet_quota, locale)} {t('Quota')}
            </div>
          </div>
        </div>
        {mode === 'recall' && (
          <div className='flex items-center justify-between border-t pt-2'>
            <span className='text-muted-foreground'>
              {t('Max Recallable Quota')}
            </span>
            <div className='text-right tabular-nums'>
              <div className='font-semibold'>
                {formatQuotaWithCurrency(maxRecallableQuota, { locale })}
              </div>
              <div className='text-muted-foreground font-mono text-xs'>
                {formatNumber(maxRecallableQuota, locale)} {t('Quota')}
              </div>
            </div>
          </div>
        )}
      </div>

      {mode === 'recall' && (
        <Alert>
          <AlertDescription>
            {t(
              "Child agent's online self-funding and earned profits cannot be recalled. Maximum recallable quota is capped at net parent transfers."
            )}
          </AlertDescription>
        </Alert>
      )}

      <div className='space-y-1.5'>
        <div className='flex items-center justify-between'>
          <Label htmlFor='subag-move-amount'>{t('Amount')}</Label>
          <div className='flex gap-1'>
            <Button
              type='button'
              size='sm'
              variant={unit === 'usd' ? 'secondary' : 'ghost'}
              className='h-6 px-2 text-xs'
              disabled={moveMutation.isPending}
              onClick={() => {
                if (unit !== 'usd') {
                  setUnit('usd')
                  rotateKey()
                }
              }}
            >
              USD
            </Button>
            <Button
              type='button'
              size='sm'
              variant={unit === 'quota' ? 'secondary' : 'ghost'}
              className='h-6 px-2 text-xs'
              disabled={moveMutation.isPending}
              onClick={() => {
                if (unit !== 'quota') {
                  setUnit('quota')
                  rotateKey()
                }
              }}
            >
              {t('Quota')}
            </Button>
          </div>
        </div>
        <Input
          id='subag-move-amount'
          type='number'
          min='0'
          step={unit === 'usd' ? '0.01' : '1'}
          disabled={moveMutation.isPending}
          value={amountInput}
          onChange={(e) => {
            setAmountInput(e.target.value)
            rotateKey()
          }}
          placeholder={unit === 'usd' ? '10.00' : '5000000'}
        />
        {amountInput.trim() !== '' && parsedQuota === null && (
          <p className='text-destructive text-xs'>
            {t('Please enter a valid positive number')}
          </p>
        )}
        {parsedQuota !== null && parsedQuota > 0 && (
          <p className='text-muted-foreground text-xs tabular-nums'>
            {t('Converted')}:{' '}
            <strong className='text-foreground'>
              {formatQuotaWithCurrency(parsedQuota, { locale })}
            </strong>{' '}
            ({formatNumber(parsedQuota, locale)} {t('Quota')})
          </p>
        )}
        {exceedsRecallCap && (
          <p className='text-destructive text-xs'>
            {t('Recall amount exceeds maximum recallable quota')}
          </p>
        )}
      </div>

      <div className='space-y-1.5'>
        <Label htmlFor='subag-move-remark'>{t('Remark')}</Label>
        <Textarea
          id='subag-move-remark'
          rows={2}
          disabled={moveMutation.isPending}
          value={remark}
          onChange={(e) => setRemark(e.target.value)}
          placeholder={
            mode === 'recall'
              ? t('Optional recall note')
              : t('Optional transfer note')
          }
        />
      </div>

      <div className='bg-muted/30 flex items-center justify-between gap-2 rounded-md border px-3 py-2 text-xs'>
        <div className='min-w-0'>
          <span className='text-muted-foreground'>{t('Reference No.')}: </span>
          <code className='font-mono break-all'>{idempotencyKey}</code>
        </div>
        <CopyButton value={idempotencyKey} size='sm' tooltip={t('Copy')} />
      </div>
    </Dialog>
  )
}
