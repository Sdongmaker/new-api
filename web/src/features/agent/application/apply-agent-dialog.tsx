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

import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Textarea } from '@/components/ui/textarea'
import { getServerErrorMessage } from '@/lib/server-error-message'

import { submitAgentApplication } from '../api'
import { AGENT_QUERY_KEYS } from '../constants'
import {
  normalizeSubdomainPrefixInput,
  validateSubdomainPrefix,
} from '../lib/helpers'

interface ApplyAgentDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  rootDomain: string
  reservedPrefixes: readonly string[]
}

interface FieldErrors {
  desiredName?: string
  desiredPrefix?: string
  contactInfo?: string
  applyReason?: string
}

export function ApplyAgentDialog(props: ApplyAgentDialogProps) {
  if (!props.open) return null
  return <ApplyAgentDialogContent {...props} />
}

function ApplyAgentDialogContent(props: ApplyAgentDialogProps) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()

  const [desiredName, setDesiredName] = useState('')
  const [desiredPrefix, setDesiredPrefix] = useState('')
  const [prefixAutoStripped, setPrefixAutoStripped] = useState(false)
  const [contactInfo, setContactInfo] = useState('')
  const [applyReason, setApplyReason] = useState('')
  const [fieldErrors, setFieldErrors] = useState<FieldErrors>({})
  const [serverError, setServerError] = useState<string | null>(null)

  const prefixCheck = validateSubdomainPrefix(
    desiredPrefix,
    props.reservedPrefixes
  )

  const submitMutation = useMutation({
    mutationFn: (payload: {
      desired_name: string
      desired_prefix: string
      contact_info: string
      apply_reason: string
    }) => submitAgentApplication(payload),
    meta: { errorToast: false },
    onSuccess: () => {
      toast.success(t('Agent application submitted successfully'))
      void queryClient.invalidateQueries({
        queryKey: AGENT_QUERY_KEYS.applicationEligibility,
      })
      void queryClient.invalidateQueries({
        queryKey: AGENT_QUERY_KEYS.myApplications,
      })
      props.onOpenChange(false)
    },
    onError: (err) => {
      setServerError(
        getServerErrorMessage(err, t('Failed to submit agent application'))
      )
    },
  })

  const handlePrefixChange = (raw: string) => {
    const normalized = normalizeSubdomainPrefixInput(raw, props.rootDomain)
    setDesiredPrefix(normalized.value)
    setPrefixAutoStripped(normalized.stripped)
    setFieldErrors((prev) =>
      prev.desiredPrefix ? { ...prev, desiredPrefix: undefined } : prev
    )
    setServerError(null)
  }

  const handleSubmit = () => {
    setServerError(null)
    const nextErrors: FieldErrors = {}
    const cleanName = desiredName.trim()
    if (!cleanName) {
      nextErrors.desiredName = t('Desired agent name is required')
    } else if (cleanName.length > 64) {
      nextErrors.desiredName = t('Brand name exceeds the maximum allowed length')
    }

    if (!prefixCheck.valid) {
      nextErrors.desiredPrefix = t(
        prefixCheck.errorKey ?? 'Invalid subdomain prefix'
      )
    }

    const cleanContact = contactInfo.trim()
    if (!cleanContact) {
      nextErrors.contactInfo = t('Contact info is required')
    } else if (cleanContact.length > 255) {
      nextErrors.contactInfo = t(
        'Contact info exceeds the maximum allowed length'
      )
    }

    const cleanReason = applyReason.trim()
    if (cleanReason.length > 1000) {
      nextErrors.applyReason = t(
        'Application description exceeds the maximum allowed length'
      )
    }

    if (Object.values(nextErrors).some(Boolean)) {
      setFieldErrors(nextErrors)
      return
    }

    setFieldErrors({})
    submitMutation.mutate({
      desired_name: cleanName,
      desired_prefix: prefixCheck.normalized,
      contact_info: cleanContact,
      apply_reason: cleanReason,
    })
  }

  const prefixErrorText =
    fieldErrors.desiredPrefix ??
    (desiredPrefix.trim() && !prefixCheck.valid
      ? t(prefixCheck.errorKey ?? 'Invalid subdomain prefix')
      : undefined)

  return (
    <Dialog
      open={props.open}
      onOpenChange={props.onOpenChange}
      title={t('Apply to Become an Agent')}
      description={t(
        'Submit your desired brand name, subdomain prefix, and contact details. Final prefix and wholesale terms are confirmed upon administrator approval.'
      )}
      contentClassName='sm:max-w-lg'
      bodyClassName='space-y-4'
      footer={
        <>
          <Button
            type='button'
            variant='outline'
            onClick={() => props.onOpenChange(false)}
            disabled={submitMutation.isPending}
          >
            {t('Cancel')}
          </Button>
          <Button
            type='button'
            onClick={handleSubmit}
            disabled={submitMutation.isPending}
          >
            {submitMutation.isPending
              ? t('Submitting...')
              : t('Submit Application')}
          </Button>
        </>
      }
    >
      {serverError && (
        <div
          role='alert'
          className='bg-destructive/10 text-destructive border-destructive/30 rounded-md border px-3 py-2 text-sm'
        >
          {serverError}
        </div>
      )}

      <div className='space-y-1.5'>
        <Label htmlFor='apply-agent-name'>{t('Desired Brand Name')}</Label>
        <Input
          id='apply-agent-name'
          maxLength={64}
          disabled={submitMutation.isPending}
          aria-invalid={Boolean(fieldErrors.desiredName)}
          value={desiredName}
          onChange={(e) => {
            setDesiredName(e.target.value)
            setFieldErrors((prev) =>
              prev.desiredName ? { ...prev, desiredName: undefined } : prev
            )
            setServerError(null)
          }}
          placeholder={t('e.g. Studio AI')}
        />
        {fieldErrors.desiredName && (
          <p className='text-destructive text-xs'>{fieldErrors.desiredName}</p>
        )}
      </div>

      <div className='space-y-1.5'>
        <Label htmlFor='apply-agent-prefix'>{t('Desired Subdomain Prefix')}</Label>
        <div className='flex items-center gap-2'>
          <Input
            id='apply-agent-prefix'
            maxLength={128}
            disabled={submitMutation.isPending}
            aria-invalid={Boolean(prefixErrorText)}
            value={desiredPrefix}
            onChange={(e) => handlePrefixChange(e.target.value)}
            placeholder='studio'
          />
          {props.rootDomain && (
            <span className='text-muted-foreground shrink-0 font-mono text-xs'>
              .{props.rootDomain}
            </span>
          )}
        </div>
        {prefixAutoStripped && (
          <p className='text-muted-foreground text-xs'>
            {t('Automatically extracted the subdomain prefix from your input.')}
          </p>
        )}
        {prefixErrorText && (
          <p className='text-destructive text-xs'>{prefixErrorText}</p>
        )}
        <p className='text-muted-foreground text-xs'>
          {t('Preview URL')}:{' '}
          <code className='font-mono'>
            https://{prefixCheck.normalized || '<prefix>'}
            {props.rootDomain ? `.${props.rootDomain}` : ''}
          </code>
          {' · '}
          {t('Prefix is locked only when your application is approved.')}
        </p>
      </div>

      <div className='space-y-1.5'>
        <Label htmlFor='apply-agent-contact'>{t('Contact Information')}</Label>
        <Input
          id='apply-agent-contact'
          maxLength={255}
          disabled={submitMutation.isPending}
          aria-invalid={Boolean(fieldErrors.contactInfo)}
          value={contactInfo}
          onChange={(e) => {
            setContactInfo(e.target.value)
            setFieldErrors((prev) =>
              prev.contactInfo ? { ...prev, contactInfo: undefined } : prev
            )
            setServerError(null)
          }}
          placeholder={t('WeChat, Telegram, email, or phone for review follow-up')}
        />
        {fieldErrors.contactInfo && (
          <p className='text-destructive text-xs'>{fieldErrors.contactInfo}</p>
        )}
      </div>

      <div className='space-y-1.5'>
        <div className='flex items-center justify-between'>
          <Label htmlFor='apply-agent-reason'>{t('Business Description')}</Label>
          <span className='text-muted-foreground text-xs tabular-nums'>
            {applyReason.length} / 1000
          </span>
        </div>
        <Textarea
          id='apply-agent-reason'
          rows={4}
          maxLength={1000}
          disabled={submitMutation.isPending}
          aria-invalid={Boolean(fieldErrors.applyReason)}
          value={applyReason}
          onChange={(e) => {
            setApplyReason(e.target.value)
            setFieldErrors((prev) =>
              prev.applyReason ? { ...prev, applyReason: undefined } : prev
            )
            setServerError(null)
          }}
          placeholder={t(
            'Briefly describe your expected customers, use cases, and target models (optional)'
          )}
        />
        {fieldErrors.applyReason && (
          <p className='text-destructive text-xs'>{fieldErrors.applyReason}</p>
        )}
      </div>
    </Dialog>
  )
}
