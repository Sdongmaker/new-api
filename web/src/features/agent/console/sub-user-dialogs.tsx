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
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { CopyButton } from '@/components/copy-button'
import {
  StaticDataTable,
  type StaticDataTableColumn,
} from '@/components/data-table'
import { Dialog } from '@/components/dialog'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { MultiSelect, type Option } from '@/components/multi-select'
import { PasswordInput } from '@/components/password-input'
import { Alert, AlertDescription } from '@/components/ui/alert'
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
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
} from '@/components/ui/sheet'
import { Textarea } from '@/components/ui/textarea'
import { useDebounce } from '@/hooks/use-debounce'
import { useSystemConfig } from '@/hooks/use-system-config'
import { toIntlLocale } from '@/i18n/languages'
import { formatQuotaWithCurrency } from '@/lib/currency'
import { formatNumber, formatTimestampToDate } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'

import {
  createAgentSubUser,
  getAgentPricingCatalog,
  listAgentSubUserLogs,
  listAgentUsableGroups,
  recallFromAgentSubUser,
  resetAgentSubUserPassword,
  transferToAgentSubUser,
  updateAgentSubUser,
} from '../api'
import { ServerPagination } from '../components/server-pagination'
import { AGENT_QUERY_KEYS, SUB_USER_STATUS } from '../constants'
import {
  formatTemplateDisplayName,
  generateIdempotencyKey,
  parseQuotaFromInput,
  shouldRetryAgentReadQuery,
} from '../lib/helpers'
import type {
  AgentPricingTemplateItem,
  AgentSubUserLogEntry,
  AgentSubUserRow,
} from '../types'

interface SubUserFormDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  subUser: AgentSubUserRow | null
  templates: AgentPricingTemplateItem[]
}

export function SubUserFormDialog(props: SubUserFormDialogProps) {
  if (!props.open) return null
  return (
    <SubUserFormDialogContent
      key={props.subUser ? `edit-${props.subUser.user_id}` : 'create'}
      {...props}
    />
  )
}

function SubUserFormDialogContent(props: SubUserFormDialogProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const queryClient = useQueryClient()
  const { currency } = useSystemConfig()
  const quotaPerUnit = currency.quotaPerUnit || 500000
  const isEdit = Boolean(props.subUser)

  const [username, setUsername] = useState('')
  const [displayName, setDisplayName] = useState('')
  const [email, setEmail] = useState('')
  const [password, setPassword] = useState('')
  const [status, setStatus] = useState(() =>
    String(props.subUser?.status ?? SUB_USER_STATUS.ACTIVE)
  )
  const [templateId, setTemplateId] = useState(() =>
    String(props.subUser?.pricing_template_id || 0)
  )
  const [allowedModels, setAllowedModels] = useState<string[]>(
    () => props.subUser?.allowed_models ?? []
  )
  const [allowedGroups, setAllowedGroups] = useState<string[]>(
    () => props.subUser?.allowed_groups ?? []
  )
  const [dailyLimitUsd, setDailyLimitUsd] = useState(() =>
    props.subUser && props.subUser.daily_quota_limit > 0
      ? String(props.subUser.daily_quota_limit / quotaPerUnit)
      : ''
  )
  const [totalLimitUsd, setTotalLimitUsd] = useState(() =>
    props.subUser && props.subUser.total_quota_limit > 0
      ? String(props.subUser.total_quota_limit / quotaPerUnit)
      : ''
  )
  const [initialTransferUsd, setInitialTransferUsd] = useState('')
  const [idempotencyKey, setIdempotencyKey] = useState(() =>
    generateIdempotencyKey('subinit')
  )
  const [remark, setRemark] = useState(() => props.subUser?.remark || '')

  const statusItems = useMemo<Record<string, string>>(
    () => ({
      [String(SUB_USER_STATUS.ACTIVE)]: t('Active'),
      [String(SUB_USER_STATUS.DISABLED)]: t('Frozen'),
    }),
    [t]
  )

  const templateItems = useMemo<Record<string, string>>(() => {
    const items: Record<string, string> = {
      '0': t('Agent Default Template'),
    }
    for (const tpl of props.templates) {
      const displayName = formatTemplateDisplayName(tpl.name, t)
      items[String(tpl.id)] = tpl.is_default
        ? `${displayName} (${t('Default')})`
        : displayName
    }
    return items
  }, [props.templates, t])

  const { data: catalog } = useQuery({
    queryKey: AGENT_QUERY_KEYS.pricingCatalog,
    queryFn: getAgentPricingCatalog,
    enabled: props.open,
    staleTime: 60 * 1000,
    retry: shouldRetryAgentReadQuery,
  })

  const { data: usableGroups = [] } = useQuery({
    queryKey: AGENT_QUERY_KEYS.agentUsableGroups,
    queryFn: listAgentUsableGroups,
    enabled: props.open,
    staleTime: 5 * 60 * 1000,
    retry: shouldRetryAgentReadQuery,
  })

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

  const initialTransferQuota =
    initialTransferUsd.trim() === ''
      ? 0
      : (parseQuotaFromInput(initialTransferUsd, 'usd', quotaPerUnit) ?? -1)

  const saveMutation = useMutation({
    mutationFn: async () => {
      const dailyLimitQuota =
        dailyLimitUsd.trim() === ''
          ? 0
          : (parseQuotaFromInput(dailyLimitUsd, 'usd', quotaPerUnit) ?? -1)
      const totalLimitQuota =
        totalLimitUsd.trim() === ''
          ? 0
          : (parseQuotaFromInput(totalLimitUsd, 'usd', quotaPerUnit) ?? -1)
      if (dailyLimitQuota < 0 || totalLimitQuota < 0) {
        throw new Error(t('Quota limits must be non-negative numbers'))
      }

      if (props.subUser) {
        return updateAgentSubUser(props.subUser.user_id, {
          status: Number(status),
          pricing_template_id: Number(templateId),
          allowed_models: allowedModels,
          allowed_groups: allowedGroups,
          daily_quota_limit: dailyLimitQuota,
          total_quota_limit: totalLimitQuota,
          remark: remark.trim(),
        })
      }

      if (!username.trim()) {
        throw new Error(t('Username is required'))
      }
      if (password.length < 8) {
        throw new Error(t('Password must be at least 8 characters'))
      }
      if (initialTransferQuota < 0) {
        throw new Error(
          t('Initial transfer amount must be a non-negative number')
        )
      }
      return createAgentSubUser({
        username: username.trim(),
        display_name: displayName.trim() || undefined,
        password,
        email: email.trim() || undefined,
        pricing_template_id: Number(templateId),
        allowed_models: allowedModels,
        allowed_groups: allowedGroups,
        daily_quota_limit: dailyLimitQuota,
        total_quota_limit: totalLimitQuota,
        remark: remark.trim(),
        initial_transfer_quota: initialTransferQuota,
        idempotency_key:
          initialTransferQuota > 0 ? idempotencyKey : undefined,
      })
    },
    meta: { errorToast: false },
    onSuccess: () => {
      toast.success(
        isEdit
          ? t('Customer policy updated')
          : t('Customer created successfully')
      )
      void queryClient.invalidateQueries({ queryKey: AGENT_QUERY_KEYS.all })
      props.onOpenChange(false)
    },
    onError: (err) => {
      handleServerError(err, t('Failed to save customer'))
    },
  })

  let submitLabel = isEdit ? t('Save Changes') : t('Create Customer')
  if (saveMutation.isPending) {
    submitLabel = t('Saving...')
  }

  return (
    <Dialog
      open={props.open}
      onOpenChange={props.onOpenChange}
      title={
        isEdit
          ? t('Edit Customer Policy ({{username}})', {
              username: props.subUser?.username ?? '',
            })
          : t('Create Customer')
      }
      description={
        isEdit
          ? t(
              'Configure pricing template, allowed models/groups, and consumption quota limits.'
            )
          : t(
              'Provision a sub-user account under your agent subdomain with zero platform signup bonus.'
            )
      }
      contentClassName='sm:max-w-2xl'
      contentHeight='min(72vh, 620px)'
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
            onClick={() => saveMutation.mutate()}
            disabled={saveMutation.isPending}
          >
            {submitLabel}
          </Button>
        </>
      }
    >
      {!isEdit && (
        <div className='grid gap-3 sm:grid-cols-2'>
          <div className='space-y-1.5'>
            <Label htmlFor='sub-username'>{t('Username')}</Label>
            <Input
              id='sub-username'
              disabled={saveMutation.isPending}
              value={username}
              onChange={(e) => {
                setUsername(e.target.value)
                setIdempotencyKey(generateIdempotencyKey('subinit'))
              }}
              placeholder={t('Customer login username')}
            />
          </div>
          <div className='space-y-1.5'>
            <Label htmlFor='sub-display-name'>
              {t('Display Name (Optional)')}
            </Label>
            <Input
              id='sub-display-name'
              disabled={saveMutation.isPending}
              value={displayName}
              onChange={(e) => setDisplayName(e.target.value)}
            />
          </div>
          <div className='space-y-1.5'>
            <Label htmlFor='sub-password'>{t('Password')}</Label>
            <PasswordInput
              id='sub-password'
              disabled={saveMutation.isPending}
              value={password}
              onChange={(e) => setPassword(e.target.value)}
              placeholder={t('At least 8 characters')}
            />
          </div>
          <div className='space-y-1.5'>
            <Label htmlFor='sub-email'>{t('Email (Optional)')}</Label>
            <Input
              id='sub-email'
              type='email'
              disabled={saveMutation.isPending}
              value={email}
              onChange={(e) => setEmail(e.target.value)}
            />
          </div>
          <div className='space-y-1.5 sm:col-span-2'>
            <Label htmlFor='sub-initial-transfer'>
              {t('Initial Transfer Quota (USD, Optional)')}
            </Label>
            <Input
              id='sub-initial-transfer'
              type='number'
              min='0'
              step='0.01'
              disabled={saveMutation.isPending}
              value={initialTransferUsd}
              onChange={(e) => {
                setInitialTransferUsd(e.target.value)
                setIdempotencyKey(generateIdempotencyKey('subinit'))
              }}
              placeholder='0.00'
            />
            {initialTransferQuota < 0 && (
              <p className='text-destructive text-xs'>
                {t('Initial transfer amount must be a non-negative number')}
              </p>
            )}
            {initialTransferQuota > 0 && (
              <p className='text-muted-foreground text-xs tabular-nums'>
                {t(
                  'Will immediately transfer {{amount}} ({{quota}} Quota) from your wallet · Ref: {{key}}',
                  {
                    amount: formatQuotaWithCurrency(initialTransferQuota, {
                      locale,
                    }),
                    quota: formatNumber(initialTransferQuota, locale),
                    key: idempotencyKey,
                  }
                )}
              </p>
            )}
          </div>
        </div>
      )}

      <div className='grid gap-4 sm:grid-cols-2'>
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
                <SelectItem value={String(SUB_USER_STATUS.ACTIVE)}>
                  {t('Active')}
                </SelectItem>
                <SelectItem value={String(SUB_USER_STATUS.DISABLED)}>
                  {t('Frozen')}
                </SelectItem>
              </SelectContent>
            </Select>
          </div>
        )}

        <div className='space-y-1.5'>
          <Label>{t('Pricing Template')}</Label>
          <Select
            value={templateId}
            items={templateItems}
            onValueChange={(v) => v && setTemplateId(v)}
          >
            <SelectTrigger className='w-full'>
              <SelectValue>
                {templateItems[templateId] ?? t('Agent Default Template')}
              </SelectValue>
            </SelectTrigger>
            <SelectContent>
              <SelectItem value='0'>{t('Agent Default Template')}</SelectItem>
              {props.templates.map((tpl) => {
                const displayName = formatTemplateDisplayName(tpl.name, t)
                return (
                  <SelectItem key={tpl.id} value={String(tpl.id)}>
                    {displayName}
                    {tpl.is_default ? ` (${t('Default')})` : ''}
                  </SelectItem>
                )
              })}
            </SelectContent>
          </Select>
        </div>

        <div className='space-y-1.5 sm:col-span-2'>
          <Label>{t('Allowed Models (Empty = Inherit Agent Whitelist)')}</Label>
          <MultiSelect
            options={modelOptions}
            selected={allowedModels}
            onChange={setAllowedModels}
            allowCreate
            maxVisibleChips={8}
            placeholder={t('Select or enter allowed models...')}
          />
        </div>

        <div className='space-y-1.5 sm:col-span-2'>
          <Label>{t('Allowed Groups (Empty = Inherit Agent Whitelist)')}</Label>
          <MultiSelect
            options={groupOptions}
            selected={allowedGroups}
            onChange={setAllowedGroups}
            allowCreate
            placeholder={t('Select allowed groups...')}
          />
        </div>

        <div className='space-y-1.5'>
          <Label htmlFor='sub-daily-limit'>
            {t('Daily Quota Limit (USD, 0 = Unlimited)')}
          </Label>
          <Input
            id='sub-daily-limit'
            type='number'
            min='0'
            step='0.01'
            value={dailyLimitUsd}
            onChange={(e) => setDailyLimitUsd(e.target.value)}
            placeholder='0'
          />
        </div>

        <div className='space-y-1.5'>
          <Label htmlFor='sub-total-limit'>
            {t('Total Quota Limit (USD, 0 = Unlimited)')}
          </Label>
          <Input
            id='sub-total-limit'
            type='number'
            min='0'
            step='0.01'
            value={totalLimitUsd}
            onChange={(e) => setTotalLimitUsd(e.target.value)}
            placeholder='0'
          />
        </div>

        <div className='space-y-1.5 sm:col-span-2'>
          <Label htmlFor='sub-remark'>{t('Remark')}</Label>
          <Textarea
            id='sub-remark'
            rows={2}
            value={remark}
            onChange={(e) => setRemark(e.target.value)}
            placeholder={t('Customer label or company note')}
          />
        </div>
      </div>
    </Dialog>
  )
}

interface SubUserQuotaDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  subUser: AgentSubUserRow | null
  mode: 'transfer' | 'recall'
}

export function SubUserQuotaDialog(props: SubUserQuotaDialogProps) {
  if (!props.open || !props.subUser) return null
  return (
    <SubUserQuotaDialogContent
      key={`${props.mode}-${props.subUser.user_id}`}
      open={props.open}
      onOpenChange={props.onOpenChange}
      subUser={props.subUser}
      mode={props.mode}
    />
  )
}

function SubUserQuotaDialogContent(props: {
  open: boolean
  onOpenChange: (open: boolean) => void
  subUser: AgentSubUserRow
  mode: 'transfer' | 'recall'
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const queryClient = useQueryClient()
  const { currency } = useSystemConfig()
  const quotaPerUnit = currency.quotaPerUnit || 500000

  const [unit, setUnit] = useState<'usd' | 'quota'>('usd')
  const [amountInput, setAmountInput] = useState('')
  const [remark, setRemark] = useState('')
  const [idempotencyKey, setIdempotencyKey] = useState(() =>
    generateIdempotencyKey(`${props.mode}-${props.subUser.user_id}`)
  )

  const rotateIdempotencyKey = () => {
    setIdempotencyKey(
      generateIdempotencyKey(`${props.mode}-${props.subUser.user_id}`)
    )
  }

  const parsedQuota = parseQuotaFromInput(amountInput, unit, quotaPerUnit)
  const maxRecallableQuota =
    props.subUser.max_recallable_quota !== undefined
      ? Math.max(
          0,
          Math.min(props.subUser.quota, props.subUser.max_recallable_quota)
        )
      : Math.max(0, props.subUser.quota)
  const exceedsRecallCap =
    props.mode === 'recall' &&
    parsedQuota !== null &&
    parsedQuota > maxRecallableQuota

  const moveMutation = useMutation({
    mutationFn: async (vars: {
      mode: 'transfer' | 'recall'
      amount: number
      idempotencyKey: string
      remark: string
    }) => {
      if (!props.subUser) throw new Error(t('Customer not selected'))
      if (vars.amount <= 0) {
        throw new Error(t('Please enter a positive amount'))
      }
      if (vars.mode === 'recall' && vars.amount > maxRecallableQuota) {
        throw new Error(t('Recall amount exceeds maximum recallable quota'))
      }
      const payload = {
        amount: vars.amount,
        idempotency_key: vars.idempotencyKey,
        remark: vars.remark.trim(),
      }
      return vars.mode === 'transfer'
        ? transferToAgentSubUser(props.subUser.user_id, payload)
        : recallFromAgentSubUser(props.subUser.user_id, payload)
    },
    meta: { errorToast: false },
    onSuccess: (res, vars) => {
      if (res.replayed) {
        toast.info(
          t('Request already processed (idempotency replay confirmed)')
        )
      } else {
        toast.success(
          vars.mode === 'transfer'
            ? t('Quota transferred to customer')
            : t('Quota recalled from customer')
        )
      }
      void queryClient.invalidateQueries({ queryKey: AGENT_QUERY_KEYS.all })
      props.onOpenChange(false)
    },
    onError: (err) => {
      handleServerError(err, t('Failed to move quota'))
    },
  })

  let confirmLabel =
    props.mode === 'transfer' ? t('Confirm Transfer') : t('Confirm Recall')
  if (moveMutation.isPending) {
    confirmLabel = t('Processing...')
  }

  return (
    <Dialog
      open={props.open}
      onOpenChange={props.onOpenChange}
      title={
        props.mode === 'transfer'
          ? t('Transfer Quota to Customer')
          : t('Recall Quota from Customer')
      }
      description={`@${props.subUser.username}`}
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
            variant={props.mode === 'recall' ? 'destructive' : 'default'}
            onClick={() =>
              moveMutation.mutate({
                mode: props.mode,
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
            {confirmLabel}
          </Button>
        </>
      }
    >
      <div className='bg-muted/40 space-y-2 rounded-lg border px-3 py-2.5 text-sm'>
        <div className='flex items-center justify-between'>
          <span className='text-muted-foreground'>{t('Customer Balance')}</span>
          <div className='text-right tabular-nums'>
            <div className='font-semibold'>
              {formatQuotaWithCurrency(props.subUser.quota, { locale })}
            </div>
            <div className='text-muted-foreground font-mono text-xs'>
              {formatNumber(props.subUser.quota, locale)} {t('Quota')}
            </div>
          </div>
        </div>
        {props.mode === 'recall' && (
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

      {props.mode === 'recall' &&
        (maxRecallableQuota < props.subUser.quota ||
          maxRecallableQuota === 0) && (
          <Alert>
            <AlertDescription>
              {t(
                'Customer online top-up balance cannot be recalled. Maximum recallable quota is capped at net agent transfers.'
              )}
            </AlertDescription>
          </Alert>
        )}

      <div className='space-y-1.5'>
        <div className='flex items-center justify-between'>
          <Label htmlFor='sub-move-amount'>{t('Amount')}</Label>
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
                  rotateIdempotencyKey()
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
                  rotateIdempotencyKey()
                }
              }}
            >
              {t('Quota')}
            </Button>
          </div>
        </div>
        <Input
          id='sub-move-amount'
          type='number'
          min='0'
          step={unit === 'usd' ? '0.01' : '1'}
          disabled={moveMutation.isPending}
          value={amountInput}
          onChange={(e) => {
            setAmountInput(e.target.value)
            rotateIdempotencyKey()
          }}
          placeholder={unit === 'usd' ? '10.00' : '5000000'}
        />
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
        <Label htmlFor='sub-move-remark'>{t('Remark')}</Label>
        <Textarea
          id='sub-move-remark'
          rows={2}
          disabled={moveMutation.isPending}
          value={remark}
          onChange={(e) => setRemark(e.target.value)}
          placeholder={
            props.mode === 'recall'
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

interface SubUserResetPasswordDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  subUser: AgentSubUserRow | null
}

export function SubUserResetPasswordDialog(
  props: SubUserResetPasswordDialogProps
) {
  if (!props.open || !props.subUser) return null
  return (
    <SubUserResetPasswordDialogContent
      key={`reset-${props.subUser.user_id}`}
      open={props.open}
      onOpenChange={props.onOpenChange}
      subUser={props.subUser}
    />
  )
}

function SubUserResetPasswordDialogContent(props: {
  open: boolean
  onOpenChange: (open: boolean) => void
  subUser: AgentSubUserRow
}) {
  const { t } = useTranslation()
  const [password, setPassword] = useState('')

  const resetMutation = useMutation({
    mutationFn: async () => {
      if (!props.subUser) throw new Error(t('Customer not selected'))
      if (password.length < 8) {
        throw new Error(t('Password must be at least 8 characters'))
      }
      await resetAgentSubUserPassword(props.subUser.user_id, password)
    },
    meta: { errorToast: false },
    onSuccess: () => {
      toast.success(t('Password reset successfully'))
      props.onOpenChange(false)
    },
    onError: (err) => {
      handleServerError(err, t('Failed to reset password'))
    },
  })

  if (!props.subUser) return null

  return (
    <Dialog
      open={props.open}
      onOpenChange={props.onOpenChange}
      title={t('Reset Customer Password')}
      description={`@${props.subUser.username}`}
      contentClassName='sm:max-w-md'
      bodyClassName='space-y-4'
      footer={
        <>
          <Button
            type='button'
            variant='outline'
            onClick={() => props.onOpenChange(false)}
            disabled={resetMutation.isPending}
          >
            {t('Cancel')}
          </Button>
          <Button
            type='button'
            variant='destructive'
            onClick={() => resetMutation.mutate()}
            disabled={resetMutation.isPending || password.length < 8}
          >
            {resetMutation.isPending ? t('Resetting...') : t('Reset Password')}
          </Button>
        </>
      }
    >
      <Alert>
        <AlertDescription>
          {t(
            'Resetting the password immediately revokes all active login sessions for this customer.'
          )}
        </AlertDescription>
      </Alert>
      <div className='space-y-1.5'>
        <Label htmlFor='sub-reset-password'>{t('New Password')}</Label>
        <PasswordInput
          id='sub-reset-password'
          value={password}
          onChange={(e) => setPassword(e.target.value)}
          placeholder={t('At least 8 characters')}
        />
      </div>
    </Dialog>
  )
}

interface SubUserLogsDrawerProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  subUser: AgentSubUserRow | null
}

export function SubUserLogsDrawer(props: SubUserLogsDrawerProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const [page, setPage] = useState(1)
  const [pageSize, setPageSize] = useState(20)
  const [modelFilter, setModelFilter] = useState('')
  const debouncedModelFilter = useDebounce(modelFilter, 300)
  const userId = props.subUser?.user_id ?? 0

  const handleOpenChange = (open: boolean) => {
    if (!open) {
      setPage(1)
      setModelFilter('')
    }
    props.onOpenChange(open)
  }

  const params = {
    p: page,
    page_size: pageSize,
    model_name: debouncedModelFilter.trim() || undefined,
  }

  const logsQuery = useQuery({
    queryKey: AGENT_QUERY_KEYS.subUserLogs(userId, params),
    queryFn: () => listAgentSubUserLogs(userId, params),
    enabled: props.open && userId > 0,
    placeholderData: (prevData, prevQuery) =>
      prevQuery?.queryKey[3] === userId ? prevData : undefined,
    retry: shouldRetryAgentReadQuery,
  })

  const columns = useMemo<StaticDataTableColumn<AgentSubUserLogEntry>[]>(
    () => [
      {
        id: 'created_at',
        header: t('Time'),
        cellClassName: 'text-xs tabular-nums whitespace-nowrap',
        cell: (row) => formatTimestampToDate(row.created_at),
      },
      {
        id: 'model',
        header: t('Model'),
        cellClassName: 'font-mono text-xs',
        cell: (row) => row.model_name || '-',
      },
      {
        id: 'token_name',
        header: t('Token'),
        cellClassName: 'text-xs',
        cell: (row) => row.token_name || '-',
      },
      {
        id: 'tokens',
        header: t('Prompt / Completion'),
        className: 'text-right',
        cellClassName: 'text-right font-mono text-xs tabular-nums',
        cell: (row) =>
          `${formatNumber(row.prompt_tokens, locale)} / ${formatNumber(row.completion_tokens, locale)}`,
      },
      {
        id: 'quota',
        header: t('Cost'),
        className: 'text-right',
        cellClassName: 'text-right tabular-nums font-medium',
        cell: (row) =>
          formatQuotaWithCurrency(row.quota, {
            locale,
            digitsLarge: 4,
            digitsSmall: 6,
            abbreviate: false,
          }),
      },
      {
        id: 'content',
        header: t('Details'),
        cellClassName: 'text-xs',
        cell: (row) => row.content || '-',
      },
    ],
    [locale, t]
  )

  return (
    <Sheet open={props.open} onOpenChange={handleOpenChange}>
      <SheetContent side='right' className='w-full sm:max-w-4xl'>
        <SheetHeader>
          <SheetTitle>{t('Customer Consumption Logs')}</SheetTitle>
          <SheetDescription>
            {props.subUser
              ? `@${props.subUser.username} · ${t('Upstream channel details are sanitized by policy.')}`
              : ''}
          </SheetDescription>
        </SheetHeader>

        <div className='min-h-0 flex-1 space-y-4 overflow-y-auto px-4 pb-6'>
          <div className='flex gap-2'>
            <Input
              className='max-w-xs'
              value={modelFilter}
              onChange={(e) => {
                setModelFilter(e.target.value)
                setPage(1)
              }}
              placeholder={t('Filter by model name...')}
            />
          </div>

          {logsQuery.isLoading && <LoadingState />}
          {!logsQuery.isLoading && logsQuery.isError && (
            <ErrorState onRetry={() => void logsQuery.refetch()} />
          )}
          {!logsQuery.isLoading && !logsQuery.isError && (
            <div
              className={
                logsQuery.isPlaceholderData
                  ? 'space-y-4 opacity-60 transition-opacity'
                  : 'space-y-4'
              }
            >
              <StaticDataTable
                columns={columns}
                data={logsQuery.data?.items ?? []}
                getRowKey={(row) => row.id}
                emptyContent={t('No consumption logs found')}
              />
              <ServerPagination
                page={page}
                pageSize={pageSize}
                total={logsQuery.data?.total ?? 0}
                onPageChange={setPage}
                onPageSizeChange={setPageSize}
              />
            </div>
          )}
        </div>
      </SheetContent>
    </Sheet>
  )
}
