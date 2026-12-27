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
import { Globe, Save, ShieldCheck } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { CopyButton } from '@/components/copy-button'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Button } from '@/components/ui/button'
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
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
import { STATUS_QUERY_KEY } from '@/lib/status-query'

import {
  getAgentSiteConfig,
  listAgentPricingTemplates,
  updateAgentSiteConfig,
} from '../api'
import { AgentSafeFooter } from '../components/agent-safe-footer'
import { AGENT_QUERY_KEYS } from '../constants'
import { parseQuotaFromInput, validateHttpsLogoUrl } from '../lib/helpers'

interface AgentSiteConfigTabProps {
  readOnly: boolean
}

interface SiteConfigFormDraft {
  brandName?: string
  logoUrl?: string
  footerHtml?: string
  contactInfo?: string
  allowSelfRegister?: boolean
  defaultTemplateId?: string
  welcomeQuotaUsd?: string
  enforceApiHostIsolation?: boolean
}

export function AgentSiteConfigTab(props: AgentSiteConfigTabProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const queryClient = useQueryClient()
  const { currency } = useSystemConfig()
  const quotaPerUnit = currency.quotaPerUnit || 500000

  const [draft, setDraft] = useState<SiteConfigFormDraft>({})

  const configQuery = useQuery({
    queryKey: AGENT_QUERY_KEYS.siteConfig,
    queryFn: getAgentSiteConfig,
  })

  const { data: templates = [] } = useQuery({
    queryKey: AGENT_QUERY_KEYS.pricingTemplates,
    queryFn: listAgentPricingTemplates,
  })

  const cfgData = configQuery.data
  const brandName = draft.brandName ?? cfgData?.brand_name ?? ''
  const logoUrl = draft.logoUrl ?? cfgData?.logo_url ?? ''
  const footerHtml = draft.footerHtml ?? cfgData?.footer_html ?? ''
  const contactInfo = draft.contactInfo ?? cfgData?.contact_info ?? ''
  const allowSelfRegister =
    draft.allowSelfRegister ?? (cfgData ? cfgData.allow_self_register !== 0 : true)
  const defaultTemplateId =
    draft.defaultTemplateId ?? String(cfgData?.default_template_id || 0)
  const welcomeQuotaUsd =
    draft.welcomeQuotaUsd ??
    (cfgData && cfgData.register_welcome_quota > 0
      ? String(cfgData.register_welcome_quota / quotaPerUnit)
      : '0')
  const enforceApiHostIsolation =
    draft.enforceApiHostIsolation ??
    (cfgData ? cfgData.enforce_api_host_isolation !== 0 : false)

  const parsedWelcomeQuota =
    welcomeQuotaUsd.trim() === ''
      ? 0
      : (parseQuotaFromInput(welcomeQuotaUsd, 'usd', quotaPerUnit) ?? -1)

  const saveMutation = useMutation({
    mutationFn: async () => {
      if (!validateHttpsLogoUrl(logoUrl)) {
        throw new Error(t('Logo URL must be a valid HTTPS URL'))
      }
      if (parsedWelcomeQuota < 0) {
        throw new Error(t('Welcome quota must be non-negative'))
      }
      return updateAgentSiteConfig({
        brand_name: brandName.trim(),
        logo_url: logoUrl.trim(),
        footer_html: footerHtml,
        contact_info: contactInfo.trim(),
        allow_self_register: allowSelfRegister ? 1 : 0,
        default_template_id: Number(defaultTemplateId),
        register_welcome_quota: parsedWelcomeQuota,
        enforce_api_host_isolation: enforceApiHostIsolation ? 1 : 0,
      })
    },
    meta: { errorToast: false },
    onSuccess: () => {
      setDraft({})
      toast.success(t('Domain and white-label settings saved'))
      void queryClient.invalidateQueries({ queryKey: AGENT_QUERY_KEYS.siteConfig })
      void queryClient.invalidateQueries({ queryKey: STATUS_QUERY_KEY })
    },
    onError: (err) => {
      handleServerError(err, t('Failed to save site configuration'))
    },
  })

  if (configQuery.isLoading) {
    return <LoadingState />
  }

  if (configQuery.isError || !configQuery.data) {
    return <ErrorState onRetry={() => void configQuery.refetch()} />
  }

  const cfg = configQuery.data

  return (
    <div className='space-y-4'>
      <div className='grid gap-4 md:grid-cols-2'>
        <Card>
          <CardHeader className='pb-2'>
            <CardTitle className='flex items-center gap-2 text-sm'>
              <Globe className='size-4' aria-hidden='true' />
              {t('Dedicated Subdomain Portal')}
            </CardTitle>
            <CardDescription>
              {t('Share this URL with your customers for login and self-registration.')}
            </CardDescription>
          </CardHeader>
          <CardContent className='flex items-center justify-between gap-2'>
            <code className='bg-muted rounded px-2 py-1 text-sm break-all'>
              {cfg.subdomain_url}
            </code>
            <CopyButton
              value={cfg.subdomain_url}
              variant='outline'
              size='sm'
              tooltip={t('Copy portal URL')}
            >
              <span className='ml-1'>{t('Copy')}</span>
            </CopyButton>
          </CardContent>
        </Card>

        <Card>
          <CardHeader className='pb-2'>
            <CardTitle className='flex items-center gap-2 text-sm'>
              <ShieldCheck className='size-4' aria-hidden='true' />
              {t('Dedicated API Base URL')}
            </CardTitle>
            <CardDescription>
              {t('OpenAI-compatible API endpoint bound to your subdomain.')}
            </CardDescription>
          </CardHeader>
          <CardContent className='flex items-center justify-between gap-2'>
            <code className='bg-muted rounded px-2 py-1 text-sm break-all'>
              {cfg.api_base_url}
            </code>
            <CopyButton
              value={cfg.api_base_url}
              variant='outline'
              size='sm'
              tooltip={t('Copy API Base URL')}
            >
              <span className='ml-1'>{t('Copy')}</span>
            </CopyButton>
          </CardContent>
        </Card>
      </div>

      <Card>
        <CardHeader className='flex flex-row items-center justify-between'>
          <div>
            <CardTitle className='text-base'>
              {t('White-Label & Registration Policy')}
            </CardTitle>
            <CardDescription>
              {t(
                'Subdomain prefix changes are managed by platform administrators.'
              )}
            </CardDescription>
          </div>
          <Button
            type='button'
            size='sm'
            disabled={props.readOnly || saveMutation.isPending}
            onClick={() => saveMutation.mutate()}
          >
            <Save className='size-3.5' aria-hidden='true' />
            {saveMutation.isPending ? t('Saving...') : t('Save Changes')}
          </Button>
        </CardHeader>

        <CardContent className='grid gap-4 sm:grid-cols-2'>
          <div className='space-y-1.5'>
            <Label htmlFor='site-brand-name'>{t('Brand Name')}</Label>
            <Input
              id='site-brand-name'
              disabled={props.readOnly}
              value={brandName}
              onChange={(e) =>
                setDraft((prev) => ({ ...prev, brandName: e.target.value }))
              }
              placeholder={t('Shown as site title on your subdomain')}
            />
          </div>

          <div className='space-y-1.5'>
            <Label htmlFor='site-logo-url'>{t('Logo URL (HTTPS)')}</Label>
            <Input
              id='site-logo-url'
              disabled={props.readOnly}
              value={logoUrl}
              onChange={(e) =>
                setDraft((prev) => ({ ...prev, logoUrl: e.target.value }))
              }
              placeholder='https://example.com/logo.png'
            />
            {logoUrl.trim() && !validateHttpsLogoUrl(logoUrl) && (
              <p className='text-destructive text-xs'>
                {t('Logo URL must be a valid HTTPS URL')}
              </p>
            )}
          </div>

          <div className='space-y-1.5 sm:col-span-2'>
            <Label htmlFor='site-contact-info'>{t('Contact Info')}</Label>
            <Input
              id='site-contact-info'
              disabled={props.readOnly}
              value={contactInfo}
              onChange={(e) =>
                setDraft((prev) => ({ ...prev, contactInfo: e.target.value }))
              }
              placeholder={t(
                'WeChat / Telegram / Email shown on customer wallet page for top-ups'
              )}
            />
          </div>

          <div className='space-y-1.5 sm:col-span-2'>
            <Label htmlFor='site-footer-html'>{t('Footer HTML')}</Label>
            <Textarea
              id='site-footer-html'
              rows={3}
              disabled={props.readOnly}
              value={footerHtml}
              onChange={(e) =>
                setDraft((prev) => ({ ...prev, footerHtml: e.target.value }))
              }
              placeholder={t(
                'Plain text or safe links (e.g. <a href="https://example.com">Support</a>)'
              )}
            />
            <p className='text-muted-foreground text-xs'>
              {t(
                'Strictly sanitized on both backend and frontend. Only plain text, basic emphasis, and https/mailto links are permitted; scripts, styles, and iframes are stripped.'
              )}
            </p>
            {footerHtml.trim() && (
              <div className='bg-muted/30 rounded-md border p-3'>
                <div className='text-muted-foreground mb-1 text-[11px] font-medium uppercase'>
                  {t('Sanitized Preview')}
                </div>
                <AgentSafeFooter html={footerHtml} />
              </div>
            )}
          </div>

          <div className='flex items-center justify-between rounded-lg border px-3 py-2.5'>
            <div>
              <Label htmlFor='site-self-register'>
                {t('Allow Self-Registration')}
              </Label>
              <p className='text-muted-foreground text-xs'>
                {t(
                  'Customers signing up on your subdomain are automatically bound to you.'
                )}
              </p>
            </div>
            <Switch
              id='site-self-register'
              disabled={props.readOnly}
              checked={allowSelfRegister}
              onCheckedChange={(checked) =>
                setDraft((prev) => ({ ...prev, allowSelfRegister: checked }))
              }
            />
          </div>

          <div className='flex items-center justify-between rounded-lg border px-3 py-2.5'>
            <div>
              <Label htmlFor='site-host-isolation'>
                {t('Enforce API Host Isolation')}
              </Label>
              <p className='text-muted-foreground text-xs'>
                {t(
                  'Reject customer API key calls sent to the primary platform domain.'
                )}
              </p>
            </div>
            <Switch
              id='site-host-isolation'
              disabled={props.readOnly}
              checked={enforceApiHostIsolation}
              onCheckedChange={(checked) =>
                setDraft((prev) => ({
                  ...prev,
                  enforceApiHostIsolation: checked,
                }))
              }
            />
          </div>

          <div className='space-y-1.5'>
            <Label>{t('Default Registration Template')}</Label>
            <Select
              disabled={props.readOnly}
              value={defaultTemplateId}
              onValueChange={(v) => {
                if (v) {
                  setDraft((prev) => ({ ...prev, defaultTemplateId: v }))
                }
              }}
            >
              <SelectTrigger className='w-full'>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value='0'>{t('None (Default Markup)')}</SelectItem>
                {templates.map((tpl) => (
                  <SelectItem key={tpl.id} value={String(tpl.id)}>
                    {tpl.name}
                    {tpl.is_default ? ` (${t('Default')})` : ''}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>

          <div className='space-y-1.5'>
            <Label htmlFor='site-welcome-quota'>
              {t('Registration Welcome Bonus (USD)')}
            </Label>
            <Input
              id='site-welcome-quota'
              type='number'
              min='0'
              step='0.01'
              disabled={props.readOnly}
              value={welcomeQuotaUsd}
              onChange={(e) =>
                setDraft((prev) => ({
                  ...prev,
                  welcomeQuotaUsd: e.target.value,
                }))
              }
            />
            {parsedWelcomeQuota < 0 ? (
              <p className='text-destructive text-xs'>
                {t('Welcome quota must be non-negative')}
              </p>
            ) : (
              <p className='text-muted-foreground text-xs tabular-nums'>
                {t('Deducted atomically from your wallet on self-registration')}:{' '}
                {formatQuotaWithCurrency(parsedWelcomeQuota, { locale })} (
                {formatNumber(parsedWelcomeQuota, locale)} {t('Quota')})
              </p>
            )}
          </div>
        </CardContent>
      </Card>
    </div>
  )
}
