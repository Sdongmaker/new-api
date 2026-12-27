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
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { CopyButton } from '@/components/copy-button'
import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Textarea } from '@/components/ui/textarea'
import { useSystemConfig } from '@/hooks/use-system-config'
import { toIntlLocale } from '@/i18n/languages'
import { formatQuotaWithCurrency } from '@/lib/currency'
import { formatNumber } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'

import { fundAdminAgent } from '../api'
import { AGENT_QUERY_KEYS } from '../constants'
import { generateIdempotencyKey, parseQuotaFromInput } from '../lib/helpers'
import type { AdminAgentSummary } from '../types'

interface AgentFundDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  agent: AdminAgentSummary | null
}

export function AgentFundDialog(props: AgentFundDialogProps) {
  if (!props.open || !props.agent) return null
  return (
    <AgentFundDialogContent
      key={`fund-${props.agent.id}`}
      open={props.open}
      onOpenChange={props.onOpenChange}
      agent={props.agent}
    />
  )
}

function AgentFundDialogContent(props: {
  open: boolean
  onOpenChange: (open: boolean) => void
  agent: AdminAgentSummary
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const queryClient = useQueryClient()
  const { currency } = useSystemConfig()
  const quotaPerUnit = currency.quotaPerUnit || 500000

  const [action, setAction] = useState<'fund' | 'deduct'>('fund')
  const [unit, setUnit] = useState<'usd' | 'quota'>('usd')
  const [amountInput, setAmountInput] = useState('')
  const [remark, setRemark] = useState('')
  const [confirmDeductOpen, setConfirmDeductOpen] = useState(false)
  // Reuse the same key across retries of identical parameters, and rotate it
  // immediately whenever the user changes financial intent (action/amount/unit).
  const [idempotencyKey, setIdempotencyKey] = useState(() =>
    generateIdempotencyKey(`fund-${props.agent.id}`)
  )

  const rotateIdempotencyKey = () => {
    setIdempotencyKey(generateIdempotencyKey(`fund-${props.agent.id}`))
  }

  const parsedQuota = parseQuotaFromInput(amountInput, unit, quotaPerUnit)

  const fundMutation = useMutation({
    mutationFn: async (vars: {
      action: 'fund' | 'deduct'
      amount: number
      idempotencyKey: string
      remark: string
    }) => {
      if (!props.agent) throw new Error(t('Agent not selected'))
      if (vars.amount <= 0) {
        throw new Error(t('Please enter a positive amount'))
      }
      if (vars.action === 'deduct' && vars.amount > props.agent.wallet_quota) {
        throw new Error(t('Deduction amount exceeds agent wallet balance'))
      }
      return fundAdminAgent(props.agent.id, {
        action: vars.action,
        amount: vars.amount,
        idempotency_key: vars.idempotencyKey,
        remark: vars.remark.trim(),
      })
    },
    meta: { errorToast: false },
    onSuccess: (res, vars) => {
      setConfirmDeductOpen(false)
      if (res.replayed) {
        toast.info(
          t('Request already processed (idempotency replay confirmed)')
        )
      } else {
        toast.success(
          vars.action === 'fund'
            ? t('Agent wallet funded successfully')
            : t('Agent wallet deducted successfully')
        )
      }
      void queryClient.invalidateQueries({ queryKey: AGENT_QUERY_KEYS.all })
      props.onOpenChange(false)
    },
    onError: (err) => {
      setConfirmDeductOpen(false)
      handleServerError(err, t('Failed to process wallet adjustment'))
    },
  })

  const executeFundOrDeduct = () => {
    fundMutation.mutate({
      action,
      amount: parsedQuota ?? 0,
      idempotencyKey,
      remark,
    })
  }

  const handleSubmit = () => {
    if (action === 'deduct') {
      setConfirmDeductOpen(true)
      return
    }
    executeFundOrDeduct()
  }

  let confirmLabel =
    action === 'fund' ? t('Confirm Fund') : t('Confirm Deduct')
  if (fundMutation.isPending) {
    confirmLabel = t('Processing...')
  }

  return (
    <>
    <Dialog
      open={props.open}
      onOpenChange={props.onOpenChange}
      title={t('Fund / Deduct Agent Wallet')}
      description={`${props.agent.name} (${props.agent.code})`}
      contentClassName='sm:max-w-lg'
      bodyClassName='space-y-4'
      footer={
        <>
          <Button
            type='button'
            variant='outline'
            onClick={() => props.onOpenChange(false)}
            disabled={fundMutation.isPending}
          >
            {t('Cancel')}
          </Button>
          <Button
            type='button'
            variant={action === 'deduct' ? 'destructive' : 'default'}
            onClick={handleSubmit}
            disabled={
              fundMutation.isPending ||
              parsedQuota === null ||
              parsedQuota <= 0
            }
          >
            {confirmLabel}
          </Button>
        </>
      }
    >
      <div className='bg-muted/40 flex items-center justify-between rounded-lg border px-3 py-2.5 text-sm'>
        <span className='text-muted-foreground'>{t('Current Balance')}</span>
        <div className='text-right tabular-nums'>
          <div className='font-semibold'>
            {formatQuotaWithCurrency(props.agent.wallet_quota, { locale })}
          </div>
          <div className='text-muted-foreground font-mono text-xs'>
            {formatNumber(props.agent.wallet_quota, locale)} {t('Quota')}
          </div>
        </div>
      </div>

      <div className='flex gap-2'>
        <Button
          type='button'
          size='sm'
          className='flex-1'
          variant={action === 'fund' ? 'default' : 'outline'}
          disabled={fundMutation.isPending}
          onClick={() => {
            if (action !== 'fund') {
              setAction('fund')
              rotateIdempotencyKey()
            }
          }}
        >
          {t('Platform Fund (+)')}
        </Button>
        <Button
          type='button'
          size='sm'
          className='flex-1'
          variant={action === 'deduct' ? 'destructive' : 'outline'}
          disabled={fundMutation.isPending}
          onClick={() => {
            if (action !== 'deduct') {
              setAction('deduct')
              rotateIdempotencyKey()
            }
          }}
        >
          {t('Platform Deduct (-)')}
        </Button>
      </div>

      <div className='space-y-1.5'>
        <div className='flex items-center justify-between'>
          <Label htmlFor='agent-fund-amount'>{t('Amount')}</Label>
          <div className='flex gap-1'>
            <Button
              type='button'
              size='sm'
              variant={unit === 'usd' ? 'secondary' : 'ghost'}
              className='h-6 px-2 text-xs'
              disabled={fundMutation.isPending}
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
              disabled={fundMutation.isPending}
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
          id='agent-fund-amount'
          type='number'
          min='0'
          step={unit === 'usd' ? '0.01' : '1'}
          disabled={fundMutation.isPending}
          value={amountInput}
          onChange={(e) => {
            setAmountInput(e.target.value)
            rotateIdempotencyKey()
          }}
          placeholder={unit === 'usd' ? '100.00' : '50000000'}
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
      </div>

      <div className='space-y-1.5'>
        <Label htmlFor='agent-fund-remark'>{t('Remark')}</Label>
        <Textarea
          id='agent-fund-remark'
          rows={2}
          disabled={fundMutation.isPending}
          value={remark}
          onChange={(e) => setRemark(e.target.value)}
          placeholder={t('Payment reference or reason')}
        />
      </div>

      <div className='bg-muted/30 flex items-center justify-between gap-2 rounded-md border px-3 py-2 text-xs'>
        <div className='min-w-0'>
          <span className='text-muted-foreground'>{t('Idempotency Key')}: </span>
          <code className='font-mono break-all'>{idempotencyKey}</code>
        </div>
        <CopyButton value={idempotencyKey} size='sm' tooltip={t('Copy')} />
      </div>
    </Dialog>

    <ConfirmDialog
      open={confirmDeductOpen}
      onOpenChange={setConfirmDeductOpen}
      title={t('Confirm Platform Deduction')}
      desc={t(
        'Deduct {{amount}} from agent "{{name}}" ({{code}})? This immediately reduces the agent prepaid wallet balance.',
        {
          amount:
            parsedQuota !== null
              ? formatQuotaWithCurrency(parsedQuota, { locale })
              : '',
          name: props.agent.name,
          code: props.agent.code,
        }
      )}
      confirmText={t('Confirm Deduct')}
      destructive
      isLoading={fundMutation.isPending}
      handleConfirm={executeFundOrDeduct}
    />
    </>
  )
}
