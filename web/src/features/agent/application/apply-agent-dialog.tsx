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
import { AlertCircle, CheckCircle2, Loader2 } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Textarea } from '@/components/ui/textarea'
import { useDebounce } from '@/hooks/use-debounce'
import { getServerErrorMessage } from '@/lib/server-error-message'

import {
  checkAgentApplicationAvailability,
  submitAgentApplication,
} from '../api'
import { AGENT_QUERY_KEYS } from '../constants'
import {
  extractAgentServerConflict,
  isSafeHttpsUrl,
  normalizeSubdomainPrefixInput,
  validateHttpsLogoUrl,
  validateSubdomainPrefix,
} from '../lib/helpers'
import type {
  FieldAvailabilityResult,
  SubmitAgentApplicationPayload,
} from '../types'

interface ApplyAgentDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  rootDomain: string
  reservedPrefixes: readonly string[]
}

interface FieldErrors {
  desiredName?: string
  desiredBrandName?: string
  desiredPrefix?: string
  desiredLogoUrl?: string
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
  const [desiredBrandName, setDesiredBrandName] = useState('')
  const [desiredPrefix, setDesiredPrefix] = useState('')
  const [prefixAutoStripped, setPrefixAutoStripped] = useState(false)
  const [desiredLogoUrl, setDesiredLogoUrl] = useState('')
  const [logoPreviewFailed, setLogoPreviewFailed] = useState(false)
  const [contactInfo, setContactInfo] = useState('')
  const [applyReason, setApplyReason] = useState('')
  const [fieldErrors, setFieldErrors] = useState<FieldErrors>({})
  const [serverError, setServerError] = useState<string | null>(null)
  const [blurredTargets, setBlurredTargets] = useState<{
    prefix: string
    name: string
    brandName: string
  }>({
    prefix: '',
    name: '',
    brandName: '',
  })

  const prefixCheck = validateSubdomainPrefix(
    desiredPrefix,
    props.reservedPrefixes
  )

  const trimmedName = desiredName.trim()
  const trimmedBrand = desiredBrandName.trim()
  const validPrefix = prefixCheck.valid ? prefixCheck.normalized : ''
  const validName =
    trimmedName.length > 0 && trimmedName.length <= 64 ? trimmedName : ''
  const validExplicitBrand =
    trimmedBrand.length > 0 && trimmedBrand.length <= 64 ? trimmedBrand : ''

  const debouncedPrefix = useDebounce(validPrefix, 400)
  const debouncedName = useDebounce(validName, 400)
  const debouncedExplicitBrand = useDebounce(validExplicitBrand, 400)

  const prefixQueryValue =
    validPrefix &&
    (blurredTargets.prefix === validPrefix || debouncedPrefix === validPrefix)
      ? validPrefix
      : ''
  const nameQueryValue =
    validName &&
    (blurredTargets.name === validName || debouncedName === validName)
      ? validName
      : ''
  const explicitBrandQueryValue =
    validExplicitBrand &&
    (blurredTargets.brandName === validExplicitBrand ||
      debouncedExplicitBrand === validExplicitBrand)
      ? validExplicitBrand
      : ''

  const prefixAvailabilityQuery = useQuery({
    queryKey: [
      'agent',
      'application',
      'availability',
      'prefix',
      prefixQueryValue.toLowerCase(),
    ],
    queryFn: ({ signal }) =>
      checkAgentApplicationAvailability({ prefix: prefixQueryValue }, signal),
    enabled: Boolean(prefixQueryValue),
    staleTime: 10_000,
    retry: false,
    meta: { errorToast: false },
  })

  // Check Agent Name and fallback effective brand_name together in a single HTTP request.
  const nameAvailabilityQuery = useQuery({
    queryKey: [
      'agent',
      'application',
      'availability',
      'name',
      nameQueryValue.toLowerCase(),
    ],
    queryFn: ({ signal }) =>
      checkAgentApplicationAvailability(
        { name: nameQueryValue, brand_name: nameQueryValue },
        signal
      ),
    enabled: Boolean(nameQueryValue),
    staleTime: 10_000,
    retry: false,
    meta: { errorToast: false },
  })

  // Only fire a separate brand_name request when the user enters an explicit brand name.
  const brandAvailabilityQuery = useQuery({
    queryKey: [
      'agent',
      'application',
      'availability',
      'brand_name',
      explicitBrandQueryValue.toLowerCase(),
    ],
    queryFn: ({ signal }) =>
      checkAgentApplicationAvailability(
        { brand_name: explicitBrandQueryValue },
        signal
      ),
    enabled: Boolean(explicitBrandQueryValue),
    staleTime: 10_000,
    retry: false,
    meta: { errorToast: false },
  })

  const prefixAvailability = prefixQueryValue
    ? prefixAvailabilityQuery.data?.prefix
    : undefined
  const nameAvailability = nameQueryValue
    ? nameAvailabilityQuery.data?.name
    : undefined
  let brandAvailability: FieldAvailabilityResult | undefined
  if (trimmedBrand) {
    brandAvailability = explicitBrandQueryValue
      ? brandAvailabilityQuery.data?.brand_name
      : undefined
  } else if (nameQueryValue) {
    brandAvailability = nameAvailabilityQuery.data?.brand_name
  }

  const checkingPrefix =
    Boolean(prefixQueryValue) && prefixAvailabilityQuery.isFetching
  const checkingName =
    Boolean(nameQueryValue) && nameAvailabilityQuery.isFetching
  const checkingBrand = trimmedBrand
    ? Boolean(explicitBrandQueryValue) && brandAvailabilityQuery.isFetching
    : checkingName

  const submitMutation = useMutation({
    mutationFn: (payload: SubmitAgentApplicationPayload) =>
      submitAgentApplication(payload),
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
      const msg = getServerErrorMessage(
        err,
        t('Failed to submit agent application')
      )
      setServerError(msg)
      const conflict = extractAgentServerConflict(err, msg)
      if (conflict) {
        void queryClient.invalidateQueries({
          queryKey: ['agent', 'application', 'availability'],
        })
      }
      if (conflict?.field) {
        if (
          conflict.field === 'desired_prefix' ||
          conflict.field === 'subdomain_prefix'
        ) {
          setFieldErrors((prev) => ({
            ...prev,
            desiredPrefix: conflict.message,
          }))
        } else if (
          conflict.field === 'desired_name' ||
          conflict.field === 'name'
        ) {
          setFieldErrors((prev) => ({ ...prev, desiredName: conflict.message }))
        } else if (
          conflict.field === 'desired_brand_name' ||
          conflict.field === 'brand_name'
        ) {
          setFieldErrors((prev) => ({
            ...prev,
            desiredBrandName: conflict.message,
          }))
        }
      }
    },
  })

  const handleNameChange = (val: string) => {
    setDesiredName(val)
    setServerError(null)
    setFieldErrors((prev) => ({
      ...prev,
      desiredName: undefined,
      desiredBrandName: !desiredBrandName.trim()
        ? undefined
        : prev.desiredBrandName,
    }))
  }

  const handleBrandNameChange = (val: string) => {
    setDesiredBrandName(val)
    setServerError(null)
    setFieldErrors((prev) =>
      prev.desiredBrandName ? { ...prev, desiredBrandName: undefined } : prev
    )
  }

  const handlePrefixChange = (raw: string) => {
    const normalized = normalizeSubdomainPrefixInput(raw, props.rootDomain)
    setDesiredPrefix(normalized.value)
    setPrefixAutoStripped(normalized.stripped)
    setFieldErrors((prev) =>
      prev.desiredPrefix ? { ...prev, desiredPrefix: undefined } : prev
    )
    setServerError(null)
  }

  const handleLogoUrlChange = (raw: string) => {
    setDesiredLogoUrl(raw)
    setLogoPreviewFailed(false)
    setFieldErrors((prev) =>
      prev.desiredLogoUrl ? { ...prev, desiredLogoUrl: undefined } : prev
    )
    setServerError(null)
  }

  const getAvailabilityMessage = (
    res: FieldAvailabilityResult | undefined,
    fallback: string
  ) => {
    if (!res) return ''
    return t(res.message || fallback)
  }

  const nameConflict = nameAvailability?.available === false
  const brandConflict = brandAvailability?.available === false
  const prefixConflict = prefixAvailability?.available === false
  const prefixInvalid = Boolean(desiredPrefix.trim() && !prefixCheck.valid)
  const logoTrimmed = desiredLogoUrl.trim()
  const logoInvalid =
    logoTrimmed.length > 0 &&
    (logoTrimmed.length > 512 || !validateHttpsLogoUrl(logoTrimmed))
  const hasAvailabilityConflict =
    nameConflict || brandConflict || prefixConflict

  const handleSubmit = () => {
    setServerError(null)
    const nextErrors: FieldErrors = {}
    const cleanName = desiredName.trim()
    if (!cleanName) {
      nextErrors.desiredName = t('Desired agent name is required')
    } else if (cleanName.length > 64) {
      nextErrors.desiredName = t('Agent name exceeds the maximum allowed length')
    } else if (nameConflict) {
      nextErrors.desiredName = getAvailabilityMessage(
        nameAvailability,
        'Agent name is already in use'
      )
    }

    const cleanBrand = desiredBrandName.trim()
    if (cleanBrand.length > 64) {
      nextErrors.desiredBrandName = t(
        'Brand name exceeds the maximum allowed length'
      )
    } else if (brandConflict) {
      nextErrors.desiredBrandName = getAvailabilityMessage(
        brandAvailability,
        'Brand name is already in use'
      )
    }

    if (!prefixCheck.valid) {
      nextErrors.desiredPrefix = t(
        prefixCheck.errorKey ?? 'Invalid subdomain prefix'
      )
    } else if (prefixConflict) {
      nextErrors.desiredPrefix = getAvailabilityMessage(
        prefixAvailability,
        'Subdomain prefix is already in use'
      )
    }

    if (logoTrimmed.length > 512) {
      nextErrors.desiredLogoUrl = t(
        'Logo URL exceeds the maximum allowed length'
      )
    } else if (logoTrimmed && !validateHttpsLogoUrl(logoTrimmed)) {
      nextErrors.desiredLogoUrl = t('Logo URL must be a valid HTTPS URL')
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
      desired_brand_name: cleanBrand || undefined,
      desired_prefix: prefixCheck.normalized,
      desired_logo_url: logoTrimmed || undefined,
      contact_info: cleanContact,
      apply_reason: cleanReason,
    })
  }

  let nameErrorText = fieldErrors.desiredName
  if (!nameErrorText && nameConflict) {
    nameErrorText = getAvailabilityMessage(
      nameAvailability,
      'Agent name is already in use'
    )
  }

  let brandErrorText = fieldErrors.desiredBrandName
  if (!brandErrorText && brandConflict) {
    brandErrorText = getAvailabilityMessage(
      brandAvailability,
      'Brand name is already in use'
    )
  }

  let prefixErrorText = fieldErrors.desiredPrefix
  if (!prefixErrorText && desiredPrefix.trim() && !prefixCheck.valid) {
    prefixErrorText = t(prefixCheck.errorKey ?? 'Invalid subdomain prefix')
  } else if (!prefixErrorText && prefixConflict) {
    prefixErrorText = getAvailabilityMessage(
      prefixAvailability,
      'Subdomain prefix is already in use'
    )
  }

  let logoErrorText = fieldErrors.desiredLogoUrl
  if (!logoErrorText && logoInvalid) {
    logoErrorText =
      logoTrimmed.length > 512
        ? t('Logo URL exceeds the maximum allowed length')
        : t('Logo URL must be a valid HTTPS URL')
  }

  const showLogoPreview =
    logoTrimmed.length > 0 &&
    logoTrimmed.length <= 512 &&
    isSafeHttpsUrl(logoTrimmed)

  return (
    <Dialog
      open={props.open}
      onOpenChange={props.onOpenChange}
      title={t('Apply to Become an Agent')}
      description={t(
        'Submit your desired agent name, white-label brand, subdomain prefix, and contact details. Final prefix and wholesale terms are confirmed upon administrator approval.'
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
            disabled={
              submitMutation.isPending ||
              hasAvailabilityConflict ||
              prefixInvalid ||
              logoInvalid
            }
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
        <Label htmlFor='apply-agent-name'>{t('Agent Name')}</Label>
        <Input
          id='apply-agent-name'
          maxLength={64}
          disabled={submitMutation.isPending}
          aria-invalid={Boolean(nameErrorText)}
          value={desiredName}
          onChange={(e) => handleNameChange(e.target.value)}
          onBlur={() => {
            if (!validName) return
            setBlurredTargets((prev) => ({
              ...prev,
              name: validName,
            }))
          }}
          placeholder={t('e.g. Studio AI')}
        />
        {checkingName && (
          <p className='text-muted-foreground flex items-center gap-1 text-xs'>
            <Loader2 className='size-3 animate-spin' aria-hidden='true' />
            {t('Checking availability...')}
          </p>
        )}
        {!checkingName && nameErrorText && (
          <p className='text-destructive flex items-center gap-1 text-xs'>
            <AlertCircle className='size-3 shrink-0' aria-hidden='true' />
            {nameErrorText}
          </p>
        )}
        {!checkingName && !nameErrorText && nameAvailability?.available && (
          <p className='text-success flex items-center gap-1 text-xs'>
            <CheckCircle2 className='size-3 shrink-0' aria-hidden='true' />
            {t('Available')}
          </p>
        )}
      </div>

      <div className='space-y-1.5'>
        <Label htmlFor='apply-agent-brand-name'>
          {t('White-Label Brand Name (Optional)')}
        </Label>
        <Input
          id='apply-agent-brand-name'
          maxLength={64}
          disabled={submitMutation.isPending}
          aria-invalid={Boolean(brandErrorText)}
          value={desiredBrandName}
          onChange={(e) => handleBrandNameChange(e.target.value)}
          onBlur={() => {
            if (!validExplicitBrand) return
            setBlurredTargets((prev) => ({
              ...prev,
              brandName: validExplicitBrand,
            }))
          }}
          placeholder={t('Leave blank to match Agent Name')}
        />
        {checkingBrand && (
          <p className='text-muted-foreground flex items-center gap-1 text-xs'>
            <Loader2 className='size-3 animate-spin' aria-hidden='true' />
            {t('Checking availability...')}
          </p>
        )}
        {!checkingBrand && brandErrorText && (
          <p className='text-destructive flex items-center gap-1 text-xs'>
            <AlertCircle className='size-3 shrink-0' aria-hidden='true' />
            {brandErrorText}
            {!trimmedBrand && (
              <span className='ml-1'>
                ({t('Enter a distinct brand name to resolve this conflict.')})
              </span>
            )}
          </p>
        )}
        {!checkingBrand &&
          !brandErrorText &&
          trimmedBrand.length > 0 &&
          brandAvailability?.available && (
            <p className='text-success flex items-center gap-1 text-xs'>
              <CheckCircle2 className='size-3 shrink-0' aria-hidden='true' />
              {t('Available')}
            </p>
          )}
      </div>

      <div className='space-y-1.5'>
        <Label htmlFor='apply-agent-prefix'>
          {t('Desired Subdomain Prefix')}
        </Label>
        <div className='flex items-center gap-2'>
          <Input
            id='apply-agent-prefix'
            maxLength={128}
            disabled={submitMutation.isPending}
            aria-invalid={Boolean(prefixErrorText)}
            value={desiredPrefix}
            onChange={(e) => handlePrefixChange(e.target.value)}
            onBlur={() => {
              if (!validPrefix) return
              setBlurredTargets((prev) => ({ ...prev, prefix: validPrefix }))
            }}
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
        {checkingPrefix && (
          <p className='text-muted-foreground flex items-center gap-1 text-xs'>
            <Loader2 className='size-3 animate-spin' aria-hidden='true' />
            {t('Checking availability...')}
          </p>
        )}
        {!checkingPrefix && prefixErrorText && (
          <p className='text-destructive flex items-center gap-1 text-xs'>
            <AlertCircle className='size-3 shrink-0' aria-hidden='true' />
            {prefixErrorText}
          </p>
        )}
        {!checkingPrefix &&
          !prefixErrorText &&
          prefixAvailability?.available && (
            <p className='text-success flex items-center gap-1 text-xs'>
              <CheckCircle2 className='size-3 shrink-0' aria-hidden='true' />
              {t('Available')}
            </p>
          )}
        <p className='text-muted-foreground text-xs'>
          {t('Preview URL')}:{' '}
          <code className='font-mono'>
            https://{prefixCheck.normalized || '<prefix>'}
            {props.rootDomain ? `.${props.rootDomain}` : ''}
          </code>
          {' · '}
          {t('Reserved during pending review and locked upon approval.')}
        </p>
      </div>

      <div className='space-y-1.5'>
        <Label htmlFor='apply-agent-logo-url'>
          {t('Logo URL (HTTPS, Optional)')}
        </Label>
        <Input
          id='apply-agent-logo-url'
          maxLength={512}
          disabled={submitMutation.isPending}
          aria-invalid={Boolean(logoErrorText)}
          value={desiredLogoUrl}
          onChange={(e) => handleLogoUrlChange(e.target.value)}
          placeholder='https://example.com/logo.png'
        />
        {logoErrorText && (
          <p className='text-destructive text-xs'>{logoErrorText}</p>
        )}
        {showLogoPreview && !logoPreviewFailed && (
          <div className='bg-muted/30 flex items-center gap-2.5 rounded-md border px-2.5 py-1.5'>
            <img
              src={logoTrimmed}
              alt={t('Logo preview')}
              referrerPolicy='no-referrer'
              className='h-8 w-8 shrink-0 rounded object-contain'
              onError={() => setLogoPreviewFailed(true)}
            />
            <span className='text-muted-foreground truncate text-xs'>
              {t('Logo preview')}
            </span>
          </div>
        )}
        {showLogoPreview && logoPreviewFailed && (
          <p className='text-muted-foreground text-xs'>
            {t('Unable to preview logo image. Please check the URL.')}
          </p>
        )}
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
          placeholder={t(
            'Telegram @username, WeChat, email, or phone for review follow-up'
          )}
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
