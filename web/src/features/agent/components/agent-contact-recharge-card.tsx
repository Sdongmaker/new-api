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
import { Link } from '@tanstack/react-router'
import { Bookmark, Building2, Globe, Headphones, ShieldAlert } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { CopyButton } from '@/components/copy-button'
import { Button } from '@/components/ui/button'
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
import { toIntlLocale } from '@/i18n/languages'
import { formatQuotaWithCurrency } from '@/lib/currency'

import { AGENT_STATUS } from '../constants'
import {
  resolvePreferredAgentApiBaseUrl,
  resolvePreferredAgentOrigin,
} from '../lib/helpers'
import type { SelfAgentInfo } from '../types'

interface AgentContactRechargeCardProps {
  agentInfo: SelfAgentInfo
  onlineTopUpEnabled?: boolean
}

export function AgentContactRechargeCard(props: AgentContactRechargeCardProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const subdomainOrigin = resolvePreferredAgentOrigin(props.agentInfo)
  const apiBaseUrl = resolvePreferredAgentApiBaseUrl(props.agentInfo)

  if (props.agentInfo.is_agent) {
    const isSubLevelAgent = (props.agentInfo.level ?? 1) > 1
    const effectiveStatus =
      props.agentInfo.effective_status ??
      props.agentInfo.agent_status ??
      AGENT_STATUS.ACTIVE
    const isInactiveOrSuspended = effectiveStatus !== AGENT_STATUS.ACTIVE
    const isSelfTopUpDisabled =
      props.agentInfo.effective_allow_self_online_topup === false ||
      props.agentInfo.allow_self_online_topup === false
    let description: string
    if (isInactiveOrSuspended) {
      description = isSubLevelAgent
        ? t(
            'Online self-funding is unavailable while your agent account is inactive or suspended. Please contact your parent agent for assistance.'
          )
        : t(
            'Online self-funding is unavailable while your agent account is inactive or suspended. Platform administrators can still manage wallet funding for your account.'
          )
    } else if (isSelfTopUpDisabled) {
      description = isSubLevelAgent
        ? t(
            'Online self-funding is disabled for your agent account. Please contact your parent agent for quota allocation.'
          )
        : t(
            'Online self-funding is disabled for your agent account. Please contact the platform administrator to fund your wallet.'
          )
    } else {
      description = isSubLevelAgent
        ? t('Please contact your parent agent for quota allocation.')
        : t(
            'Platform administrators can manage wallet funding for your account.'
          )
    }

    return (
      <Card>
        <CardHeader>
          <CardTitle className='flex items-center gap-2 text-base'>
            <Building2 className='size-4' aria-hidden='true' />
            {t('Agent Prepaid Wallet Pool')}
          </CardTitle>
          <CardDescription>{description}</CardDescription>
        </CardHeader>
        <CardContent className='flex flex-col gap-4 sm:flex-row sm:items-center sm:justify-between'>
          <div className='space-y-1 text-sm'>
            {props.agentInfo.agent_code && (
              <div className='text-muted-foreground'>
                {t('Agent Code')}:{' '}
                <span className='text-foreground font-mono font-medium'>
                  {props.agentInfo.agent_code}
                </span>
              </div>
            )}
            {apiBaseUrl && (
              <div className='flex flex-wrap items-center gap-1.5'>
                <span className='text-muted-foreground'>
                  {t('Dedicated API Base URL')}:
                </span>
                <code className='bg-muted rounded px-1.5 py-0.5 text-xs'>
                  {apiBaseUrl}
                </code>
                <CopyButton
                  value={apiBaseUrl}
                  size='sm'
                  tooltip={t('Copy API Base URL')}
                />
              </div>
            )}
          </div>
          <Button render={<Link to='/agent' />} size='sm'>
            {t('Open Agent Console')}
          </Button>
        </CardContent>
      </Card>
    )
  }

  const dailyLimit = props.agentInfo.daily_quota_limit ?? 0
  const totalLimit = props.agentInfo.total_quota_limit ?? 0
  const brandLabel = props.agentInfo.agent_brand_name || t('your agent')

  return (
    <Card>
      <CardHeader>
        <CardTitle className='flex items-center gap-2 text-base'>
          <Headphones className='size-4' aria-hidden='true' />
          {props.onlineTopUpEnabled
            ? t('Offline Top-Up & Billing Support')
            : t('Contact Agent to Top Up')}
        </CardTitle>
        <CardDescription>
          {props.onlineTopUpEnabled
            ? t(
                'Need offline top-up or billing support? Contact {{brand}} directly.',
                { brand: brandLabel }
              )
            : t(
                'Your account is managed by {{brand}}. Please contact your agent to recharge quota.',
                { brand: brandLabel }
              )}
        </CardDescription>
      </CardHeader>
      <CardContent className='space-y-4'>
        <div className='bg-muted/40 flex flex-col gap-2 rounded-lg border p-4 sm:flex-row sm:items-center sm:justify-between'>
          <div className='space-y-1'>
            <p className='text-muted-foreground text-xs font-medium uppercase'>
              {t('Agent Contact Info')}
            </p>
            <p className='text-sm font-medium break-all'>
              {props.agentInfo.agent_contact_info ||
                t('No contact information configured by your agent yet.')}
            </p>
          </div>
          {props.agentInfo.agent_contact_info && (
            <CopyButton
              value={props.agentInfo.agent_contact_info}
              variant='outline'
              size='sm'
              tooltip={t('Copy contact info')}
            >
              <span className='ml-1'>{t('Copy')}</span>
            </CopyButton>
          )}
        </div>

        {apiBaseUrl && (
          <div className='bg-muted/40 flex flex-col gap-2 rounded-lg border p-4 sm:flex-row sm:items-center sm:justify-between'>
            <div className='min-w-0 space-y-1'>
              <p className='text-muted-foreground flex items-center gap-1.5 text-xs font-medium uppercase'>
                <Globe className='size-3.5' aria-hidden='true' />
                {t('Dedicated API Base URL')}
              </p>
              <code className='block text-sm break-all'>{apiBaseUrl}</code>
            </div>
            <CopyButton
              value={apiBaseUrl}
              variant='outline'
              size='sm'
              tooltip={t('Copy API Base URL')}
            >
              <span className='ml-1'>{t('Copy')}</span>
            </CopyButton>
          </div>
        )}

        {subdomainOrigin && (
          <p className='text-muted-foreground flex items-center gap-1.5 text-xs'>
            <Bookmark className='size-3.5 shrink-0' aria-hidden='true' />
            <span>
              {t('Tip: Bookmark {{url}} for quick access next time.', {
                url: subdomainOrigin,
                interpolation: { escapeValue: false },
              })}
            </span>
          </p>
        )}

        {(dailyLimit > 0 || totalLimit > 0) && (
          <div className='bg-muted/30 flex flex-wrap items-center gap-4 rounded-lg border px-4 py-3 text-sm'>
            <ShieldAlert
              className='text-muted-foreground size-4 shrink-0'
              aria-hidden='true'
            />
            {dailyLimit > 0 && (
              <span>
                {t('Daily Quota Limit')}:{' '}
                <strong className='tabular-nums'>
                  {formatQuotaWithCurrency(dailyLimit, { locale })}
                </strong>
              </span>
            )}
            {totalLimit > 0 && (
              <span>
                {t('Total Quota Limit')}:{' '}
                <strong className='tabular-nums'>
                  {formatQuotaWithCurrency(totalLimit, { locale })}
                </strong>
              </span>
            )}
          </div>
        )}
      </CardContent>
    </Card>
  )
}
