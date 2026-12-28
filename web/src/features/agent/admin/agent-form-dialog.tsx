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
import { Dialog } from '@/components/dialog'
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
import { getServerErrorMessage } from '@/lib/server-error-message'

import {
  createAdminAgent,
  getAdminReservedPrefixes,
  listAdminPlatformGroups,
  listPlatformPricingModels,
  updateAdminAgent,
} from '../api'
import { AGENT_LEVEL, AGENT_QUERY_KEYS, AGENT_STATUS } from '../constants'
import {
  extractAgentServerConflict,
  shouldRetryAgentReadQuery,
  validateHttpsLogoUrl,
  validateSubdomainPrefix,
} from '../lib/helpers'
import { parsePositiveDecimal } from '../lib/pricing'
import type { AdminAgentSummary } from '../types'

interface AgentFormDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  agent?: AdminAgentSummary | null
}

export function AgentFormDialog(props: AgentFormDialogProps) {
  if (!props.open) return null
  return (
    <AgentFormDialogContent
      key={props.agent ? `edit-${props.agent.id}` : 'create'}
      {...props}
    />
  )
}

function AgentFormDialogContent(props: AgentFormDialogProps) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const isEdit = Boolean(props.agent)

  const [bindMode, setBindMode] = useState<'existing' | 'new'>('new')
  const [userId, setUserId] = useState('')
  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const [email, setEmail] = useState('')
  const [name, setName] = useState(() => props.agent?.name ?? '')
  const [status, setStatus] = useState<string>(() =>
    String(props.agent?.status ?? AGENT_STATUS.ACTIVE)
  )
  const [subdomainPrefix, setSubdomainPrefix] = useState(
    () => props.agent?.subdomain_prefix ?? ''
  )
  const [defaultWholesaleRatio, setDefaultWholesaleRatio] = useState(
    () => props.agent?.default_wholesale_ratio || '1.0'
  )
  const [allowedModels, setAllowedModels] = useState<string[]>(
    () => props.agent?.allowed_models ?? []
  )
  const [allowedGroups, setAllowedGroups] = useState<string[]>(
    () => props.agent?.allowed_groups ?? []
  )
  const [defaultSubUserGroup, setDefaultSubUserGroup] = useState(
    () => props.agent?.default_sub_user_group || 'default'
  )
  const [maxSubUsers, setMaxSubUsers] = useState(() =>
    String(props.agent?.max_sub_users || 500)
  )
  const [brandName, setBrandName] = useState(() => props.agent?.brand_name || '')
  const [logoUrl, setLogoUrl] = useState(() => props.agent?.logo_url || '')
  const [contactInfo, setContactInfo] = useState(
    () => props.agent?.contact_info || ''
  )
  const [allowSelfRegister, setAllowSelfRegister] = useState(() =>
    props.agent ? props.agent.allow_self_register !== 0 : true
  )
  const [allowSubOnlineTopUp, setAllowSubOnlineTopUp] = useState(() =>
    props.agent ? props.agent.allow_sub_online_topup !== false : true
  )
  const [allowSelfOnlineTopUp, setAllowSelfOnlineTopUp] = useState(() =>
    props.agent ? props.agent.allow_self_online_topup !== false : true
  )
  const [allowCreateSubAgent, setAllowCreateSubAgent] = useState(() =>
    props.agent ? (props.agent.allow_create_sub_agent ?? 0) !== 0 : false
  )
  const [maxSubAgents, setMaxSubAgents] = useState(() =>
    String(props.agent?.max_sub_agents ?? 0)
  )
  const [enforceApiHostIsolation, setEnforceApiHostIsolation] = useState(() =>
    props.agent ? props.agent.enforce_api_host_isolation !== 0 : false
  )
  const agentLevel = props.agent?.level ?? AGENT_LEVEL.L1
  const canHaveSubAgents = agentLevel < AGENT_LEVEL.L3
  const [remark, setRemark] = useState(() => props.agent?.remark || '')
  const [formError, setFormError] = useState<string | null>(null)
  const [fieldErrors, setFieldErrors] = useState<{
    name?: string
    brandName?: string
    subdomainPrefix?: string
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
    isEdit &&
    props.agent?.status === AGENT_STATUS.ACTIVE &&
    Number(status) !== AGENT_STATUS.ACTIVE

  const handleAllowedGroupsChange = (nextGroups: string[]) => {
    setAllowedGroups(nextGroups)
    if (
      nextGroups.length > 0 &&
      !nextGroups.includes(defaultSubUserGroup.trim() || 'default')
    ) {
      setDefaultSubUserGroup(nextGroups[0])
    }
  }

  const { data: reservedData } = useQuery({
    queryKey: AGENT_QUERY_KEYS.adminReservedPrefixes,
    queryFn: getAdminReservedPrefixes,
    enabled: props.open,
    staleTime: 5 * 60 * 1000,
    retry: shouldRetryAgentReadQuery,
  })

  const { data: platformModels = [] } = useQuery({
    queryKey: AGENT_QUERY_KEYS.platformPricingModels,
    queryFn: listPlatformPricingModels,
    enabled: props.open,
    staleTime: 5 * 60 * 1000,
    retry: shouldRetryAgentReadQuery,
  })

  const { data: platformGroups = [] } = useQuery({
    queryKey: AGENT_QUERY_KEYS.adminPlatformGroups,
    queryFn: listAdminPlatformGroups,
    enabled: props.open,
    staleTime: 5 * 60 * 1000,
    retry: shouldRetryAgentReadQuery,
  })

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

  const saveMutation = useMutation({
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
      const grantSubAgents = canHaveSubAgents && allowCreateSubAgent
      let resolvedMaxSubAgents = 0
      if (grantSubAgents) {
        const parsedMaxSubAgents = Number(maxSubAgents)
        if (!Number.isInteger(parsedMaxSubAgents) || parsedMaxSubAgents < 1) {
          throw new Error(t('Max sub-agents must be a positive integer'))
        }
        resolvedMaxSubAgents = parsedMaxSubAgents
      }

      if (props.agent) {
        return updateAdminAgent(props.agent.id, {
          name: name.trim(),
          status: Number(status),
          subdomain_prefix: prefixCheck.normalized,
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
          allow_self_register: allowSelfRegister ? 1 : 0,
          allow_sub_online_topup: allowSubOnlineTopUp,
          allow_self_online_topup: allowSelfOnlineTopUp,
          enforce_api_host_isolation: enforceApiHostIsolation ? 1 : 0,
          remark: remark.trim(),
        })
      }

      if (bindMode === 'existing') {
        const uid = Number(userId)
        if (!Number.isInteger(uid) || uid <= 0) {
          throw new Error(t('Please enter a valid existing user ID'))
        }
        return createAdminAgent({
          user_id: uid,
          name: name.trim(),
          subdomain_prefix: prefixCheck.normalized,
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
          allow_self_register: allowSelfRegister ? 1 : 0,
          allow_sub_online_topup: allowSubOnlineTopUp,
          allow_self_online_topup: allowSelfOnlineTopUp,
          enforce_api_host_isolation: enforceApiHostIsolation ? 1 : 0,
          remark: remark.trim(),
        })
      }

      if (!username.trim()) {
        throw new Error(t('Username is required'))
      }
      if (password.length < 8) {
        throw new Error(t('Password must be at least 8 characters'))
      }
      return createAdminAgent({
        username: username.trim(),
        password,
        email: email.trim() || undefined,
        name: name.trim(),
        subdomain_prefix: prefixCheck.normalized,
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
        allow_self_register: allowSelfRegister ? 1 : 0,
        allow_sub_online_topup: allowSubOnlineTopUp,
        allow_self_online_topup: allowSelfOnlineTopUp,
        enforce_api_host_isolation: enforceApiHostIsolation ? 1 : 0,
        remark: remark.trim(),
      })
    },
    meta: { errorToast: false },
    onSuccess: (saved) => {
      setConfirmDowngradeOpen(false)
      toast.success(
        isEdit
          ? t('Agent updated successfully')
          : t('Agent created successfully')
      )
      const warningsCount = saved?.inversion_warnings?.length ?? 0
      if (warningsCount > 0) {
        toast.warning(
          t(
            '{{count}} downstream pricing rule(s) hit the cost floor (0% margin) due to the wholesale increase.',
            { count: warningsCount }
          )
        )
      }
      void queryClient.invalidateQueries({ queryKey: AGENT_QUERY_KEYS.all })
      props.onOpenChange(false)
    },
    onError: (err) => {
      setConfirmDowngradeOpen(false)
      const msg = getServerErrorMessage(err, t('Failed to save agent'))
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

  const handleSubmitClick = () => {
    setFormError(null)
    setFieldErrors({})
    if (isStatusDowngrade) {
      setConfirmDowngradeOpen(true)
      return
    }
    saveMutation.mutate()
  }

  let submitLabel = isEdit ? t('Save Changes') : t('Create Agent')
  if (saveMutation.isPending) {
    submitLabel = t('Saving...')
  }

  return (
    <>
    <Dialog
      open={props.open}
      onOpenChange={props.onOpenChange}
      title={isEdit ? t('Edit Agent') : t('Create Agent')}
      description={
        isEdit
          ? t('Update agent settings, subdomain prefix, and access limits.')
          : t(
              'Create a new reseller agent by binding an existing user or provisioning a fresh account.'
            )
      }
      contentClassName='sm:max-w-2xl'
      contentHeight='min(72vh, 640px)'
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
            disabled={saveMutation.isPending}
          >
            {submitLabel}
          </Button>
        </>
      }
    >
      {formError && (
        <div className='bg-destructive/10 text-destructive rounded-md border border-destructive/30 px-3 py-2 text-sm'>
          {formError}
        </div>
      )}

      {!isEdit && (
        <div className='space-y-3 rounded-lg border p-3'>
          <div className='flex flex-wrap gap-2'>
            <Button
              type='button'
              size='sm'
              variant={bindMode === 'new' ? 'default' : 'outline'}
              onClick={() => setBindMode('new')}
            >
              {t('Create New User')}
            </Button>
            <Button
              type='button'
              size='sm'
              variant={bindMode === 'existing' ? 'default' : 'outline'}
              onClick={() => setBindMode('existing')}
            >
              {t('Bind Existing User')}
            </Button>
          </div>

          {bindMode === 'existing' ? (
            <div className='space-y-1.5'>
              <Label htmlFor='agent-user-id'>{t('Existing User ID')}</Label>
              <Input
                id='agent-user-id'
                type='number'
                min={1}
                value={userId}
                onChange={(e) => setUserId(e.target.value)}
                placeholder={t('Enter normal user ID')}
              />
              <p className='text-muted-foreground text-xs'>
                {t(
                  'Target user must be a regular user with non-negative balance and no active platform subscriptions or pending orders.'
                )}
              </p>
            </div>
          ) : (
            <div className='grid gap-3 sm:grid-cols-2'>
              <div className='space-y-1.5'>
                <Label htmlFor='agent-username'>{t('Username')}</Label>
                <Input
                  id='agent-username'
                  value={username}
                  onChange={(e) => setUsername(e.target.value)}
                  placeholder={t('Enter agent username')}
                />
              </div>
              <div className='space-y-1.5'>
                <Label htmlFor='agent-email'>{t('Email (Optional)')}</Label>
                <Input
                  id='agent-email'
                  type='email'
                  value={email}
                  onChange={(e) => setEmail(e.target.value)}
                  placeholder='agent@example.com'
                />
              </div>
              <div className='space-y-1.5 sm:col-span-2'>
                <Label htmlFor='agent-password'>{t('Password')}</Label>
                <PasswordInput
                  id='agent-password'
                  value={password}
                  onChange={(e) => setPassword(e.target.value)}
                  placeholder={t('At least 8 characters')}
                />
              </div>
            </div>
          )}
        </div>
      )}

      <div className='grid gap-4 sm:grid-cols-2'>
        <div className='space-y-1.5'>
          <Label htmlFor='agent-name'>{t('Agent Name')}</Label>
          <Input
            id='agent-name'
            aria-invalid={Boolean(fieldErrors.name)}
            value={name}
            onChange={(e) => {
              setName(e.target.value)
              setFieldErrors((prev) =>
                prev.name ? { ...prev, name: undefined } : prev
              )
            }}
            placeholder={t('Display name for this agent')}
          />
          {fieldErrors.name && (
            <p className='text-destructive text-xs'>{fieldErrors.name}</p>
          )}
        </div>

        {isEdit && (
          <div className='space-y-1.5'>
            <Label>{t('Status')}</Label>
            <Select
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
        )}

        {isStatusDowngrade && (
          <Alert variant='destructive' className='sm:col-span-2'>
            <AlertTriangle className='size-4' aria-hidden='true' />
            <AlertTitle>
              {Number(status) === AGENT_STATUS.DISABLED
                ? t('Disabling this agent takes effect immediately')
                : t('Suspending this agent takes effect immediately')}
            </AlertTitle>
            <AlertDescription>
              {Number(status) === AGENT_STATUS.DISABLED
                ? t(
                    'The agent subdomain will immediately return 404 and all active sessions for the agent and its customers will be revoked.'
                  )
                : t(
                    'The agent subdomain will immediately return 404 and all API/write operations will be paused until reactivated.'
                  )}
            </AlertDescription>
          </Alert>
        )}

        <div className='space-y-1.5 sm:col-span-2'>
          <Label htmlFor='agent-prefix'>{t('Subdomain Prefix')}</Label>
          <div className='flex items-center gap-2'>
            <Input
              id='agent-prefix'
              aria-invalid={Boolean(
                fieldErrors.subdomainPrefix ||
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
              placeholder='alice'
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
            {reservedData && reservedData.merged.length > 0 && (
              <>
                {' '}
                ·{' '}
                {t('{{count}} reserved prefixes are blocked.', {
                  count: reservedData.merged.length,
                })}
              </>
            )}
          </p>
        </div>

        <div className='space-y-1.5'>
          <Label htmlFor='agent-wholesale-ratio'>
            {t('Default Wholesale Ratio')}
          </Label>
          <Input
            id='agent-wholesale-ratio'
            type='number'
            step='0.01'
            min='0.000001'
            max='100'
            value={defaultWholesaleRatio}
            onChange={(e) => setDefaultWholesaleRatio(e.target.value)}
          />
          <p className='text-muted-foreground text-xs'>
            {t('Stacks on top of upstream group_ratio (e.g. 0.8 = 80%).')}
          </p>
        </div>

        <div className='space-y-1.5'>
          <Label htmlFor='agent-max-sub-users'>{t('Max Sub-Users')}</Label>
          <Input
            id='agent-max-sub-users'
            type='number'
            min={1}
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
            placeholder={t('Select allowed groups...')}
          />
        </div>

        <div className='space-y-1.5'>
          <Label htmlFor='agent-default-group'>
            {t('Default Sub-User Group')}
          </Label>
          <Input
            id='agent-default-group'
            value={defaultSubUserGroup}
            onChange={(e) => setDefaultSubUserGroup(e.target.value)}
            placeholder='default'
          />
        </div>

        <div className='space-y-1.5'>
          <Label htmlFor='agent-brand-name'>{t('White-Label Brand Name')}</Label>
          <Input
            id='agent-brand-name'
            aria-invalid={Boolean(fieldErrors.brandName)}
            value={brandName}
            onChange={(e) => {
              setBrandName(e.target.value)
              setFieldErrors((prev) =>
                prev.brandName ? { ...prev, brandName: undefined } : prev
              )
            }}
            placeholder={t('Shown on agent subdomain')}
          />
          {fieldErrors.brandName && (
            <p className='text-destructive text-xs'>{fieldErrors.brandName}</p>
          )}
        </div>

        <div className='space-y-1.5'>
          <Label htmlFor='agent-logo-url'>{t('Logo URL (HTTPS)')}</Label>
          <Input
            id='agent-logo-url'
            value={logoUrl}
            onChange={(e) => setLogoUrl(e.target.value)}
            placeholder='https://example.com/logo.png'
          />
        </div>

        <div className='space-y-1.5 sm:col-span-2'>
          <Label htmlFor='agent-contact-info'>{t('Contact Info')}</Label>
          <Input
            id='agent-contact-info'
            value={contactInfo}
            onChange={(e) => setContactInfo(e.target.value)}
            placeholder={t('Shown to sub-users for top-up support')}
          />
        </div>

        <div className='flex items-center justify-between rounded-lg border px-3 py-2'>
          <div>
            <Label htmlFor='agent-self-reg'>{t('Allow Self-Registration')}</Label>
            <p className='text-muted-foreground text-xs'>
              {t('Permit customers to sign up on the agent subdomain.')}
            </p>
          </div>
          <Switch
            id='agent-self-reg'
            checked={allowSelfRegister}
            onCheckedChange={setAllowSelfRegister}
          />
        </div>

        <div className='flex items-center justify-between rounded-lg border px-3 py-2'>
          <div>
            <Label htmlFor='agent-host-iso'>
              {t('Enforce API Host Isolation')}
            </Label>
            <p className='text-muted-foreground text-xs'>
              {t('Require sub-user API keys to call the agent subdomain.')}
            </p>
          </div>
          <Switch
            id='agent-host-iso'
            checked={enforceApiHostIsolation}
            onCheckedChange={setEnforceApiHostIsolation}
          />
        </div>

        <div className='flex items-center justify-between rounded-lg border px-3 py-2'>
          <div>
            <Label htmlFor='agent-sub-online-topup'>
              {t('Allow Customer Online Top-Up')}
            </Label>
            <p className='text-muted-foreground text-xs'>
              {t(
                'Allow customers on this agent subdomain to top up online via platform payment channels.'
              )}
            </p>
          </div>
          <Switch
            id='agent-sub-online-topup'
            checked={allowSubOnlineTopUp}
            onCheckedChange={setAllowSubOnlineTopUp}
          />
        </div>

        <div className='flex items-center justify-between rounded-lg border px-3 py-2'>
          <div>
            <Label htmlFor='agent-self-online-topup'>
              {t('Allow Agent Online Self-Funding')}
            </Label>
            <p className='text-muted-foreground text-xs'>
              {t(
                'Allow this agent to fund their own wallet online via platform payment channels.'
              )}
            </p>
          </div>
          <Switch
            id='agent-self-online-topup'
            checked={allowSelfOnlineTopUp}
            onCheckedChange={setAllowSelfOnlineTopUp}
          />
        </div>

        {canHaveSubAgents && (
          <div className='grid gap-3 rounded-lg border p-3 sm:col-span-2 sm:grid-cols-2 sm:items-center'>
            <div className='flex items-center justify-between gap-2'>
              <div>
                <Label htmlFor='agent-allow-sub-agents'>
                  {t('Allow Creating Sub-Agents')}
                </Label>
                <p className='text-muted-foreground text-xs'>
                  {t(
                    'Permit this agent to create and manage direct sub-agents.'
                  )}
                </p>
              </div>
              <Switch
                id='agent-allow-sub-agents'
                checked={allowCreateSubAgent}
                onCheckedChange={(checked) => {
                  setAllowCreateSubAgent(checked)
                  if (checked && Number(maxSubAgents) <= 0) {
                    setMaxSubAgents('10')
                  }
                }}
              />
            </div>
            <div className='space-y-1.5'>
              <Label htmlFor='agent-max-sub-agents'>
                {t('Max Direct Sub-Agents')}
              </Label>
              <Input
                id='agent-max-sub-agents'
                type='number'
                min={1}
                disabled={!allowCreateSubAgent}
                value={maxSubAgents}
                onChange={(e) => setMaxSubAgents(e.target.value)}
              />
            </div>
          </div>
        )}

        <div className='space-y-1.5 sm:col-span-2'>
          <Label htmlFor='agent-remark'>{t('Admin Remark')}</Label>
          <Textarea
            id='agent-remark'
            rows={2}
            value={remark}
            onChange={(e) => setRemark(e.target.value)}
            placeholder={t('Internal platform notes')}
          />
        </div>
      </div>
    </Dialog>

    <ConfirmDialog
      open={confirmDowngradeOpen}
      onOpenChange={setConfirmDowngradeOpen}
      title={
        Number(status) === AGENT_STATUS.DISABLED
          ? t('Confirm Disable Agent')
          : t('Confirm Suspend Agent')
      }
      desc={
        Number(status) === AGENT_STATUS.DISABLED
          ? t(
              'Disabling "{{name}}" will immediately block subdomain access and revoke all active sessions for the agent and its customers. Continue?',
              { name: props.agent?.name ?? '' }
            )
          : t(
              'Suspending "{{name}}" will immediately take the agent subdomain offline and block customer API calls. Continue?',
              { name: props.agent?.name ?? '' }
            )
      }
      confirmText={
        Number(status) === AGENT_STATUS.DISABLED
          ? t('Disable Agent')
          : t('Suspend Agent')
      }
      destructive
      isLoading={saveMutation.isPending}
      handleConfirm={() => saveMutation.mutate()}
    />
    </>
  )
}
