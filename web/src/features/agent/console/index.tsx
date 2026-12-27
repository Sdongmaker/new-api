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
import { useNavigate } from '@tanstack/react-router'
import { AlertTriangle, ExternalLink } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { CopyButton } from '@/components/copy-button'
import { SectionPageLayout } from '@/components/layout'
import { StatusBadge } from '@/components/status-badge'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { useAuthStore } from '@/stores/auth-store'

import {
  AGENT_CONSOLE_TABS,
  AGENT_CONSOLE_TAB_META,
  AGENT_STATUS,
  AGENT_STATUS_META,
  type AgentConsoleTab,
} from '../constants'
import { AgentAuditLogsTab } from './audit-logs-tab'
import { AgentLedgerTab } from './ledger-tab'
import { AgentOverviewTab } from './overview-tab'
import { AgentPricingTab } from './pricing-tab'
import { AgentProfitsTab } from './profits-tab'
import { AgentSiteConfigTab } from './site-config-tab'
import { AgentSubUsersTab } from './sub-users-tab'

interface AgentConsoleProps {
  activeTab: AgentConsoleTab
}

export function AgentConsole(props: AgentConsoleProps) {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const agentInfo = useAuthStore((s) => s.auth.user?.agent_info)
  const agentStatus = agentInfo?.agent_status ?? AGENT_STATUS.ACTIVE
  const isSuspended = agentStatus === AGENT_STATUS.SUSPENDED
  const statusMeta = AGENT_STATUS_META[agentStatus]

  const renderTabBody = () => {
    switch (props.activeTab) {
      case 'overview':
        return <AgentOverviewTab />
      case 'sub-users':
        return <AgentSubUsersTab readOnly={isSuspended} />
      case 'pricing':
        return <AgentPricingTab readOnly={isSuspended} />
      case 'ledger':
        return <AgentLedgerTab />
      case 'profits':
        return <AgentProfitsTab />
      case 'site-config':
        return <AgentSiteConfigTab readOnly={isSuspended} />
      case 'audit-logs':
        return <AgentAuditLogsTab />
    }
  }

  return (
    <SectionPageLayout stackActionsOnMobile>
      <SectionPageLayout.Title>
        <span className='flex flex-wrap items-center gap-2'>
          {t('Agent Console')}
          {agentInfo?.agent_code && (
            <span className='text-muted-foreground font-mono text-xs font-normal'>
              {agentInfo.agent_code}
            </span>
          )}
          <StatusBadge
            variant={statusMeta?.variant ?? 'neutral'}
            label={t(statusMeta?.labelKey ?? 'Active')}
            copyable={false}
          />
        </span>
      </SectionPageLayout.Title>

      {agentInfo?.subdomain_url && (
        <SectionPageLayout.Actions>
          <div className='bg-muted/60 flex items-center gap-1.5 rounded-md border px-2.5 py-1 text-xs'>
            <code className='font-mono'>{agentInfo.subdomain_url}</code>
            <CopyButton
              value={agentInfo.subdomain_url}
              size='sm'
              tooltip={t('Copy domain')}
            />
          </div>
          <Button
            variant='outline'
            size='sm'
            render={
              <a
                href={agentInfo.subdomain_url}
                target='_blank'
                rel='noopener noreferrer'
              />
            }
          >
            <ExternalLink className='size-3.5' aria-hidden='true' />
            {t('Open My Site')}
          </Button>
        </SectionPageLayout.Actions>
      )}

      <SectionPageLayout.Content>
        <div className='space-y-4'>
          {isSuspended && (
            <Alert variant='destructive'>
              <AlertTriangle className='size-4' aria-hidden='true' />
              <AlertTitle>{t('Agent Account Suspended')}</AlertTitle>
              <AlertDescription>
                {t(
                  'Your agent account is currently suspended. Read-only overview, reconciliation, ledger, profit, and audit views remain accessible, while write operations are disabled.'
                )}
              </AlertDescription>
            </Alert>
          )}

          <div className='relative'>
            <div className='overflow-x-auto pb-1 pr-6 sm:pr-0'>
              <Tabs
                value={props.activeTab}
                onValueChange={(nextTab) => {
                  void navigate({
                    to: '/agent/$tab',
                    params: { tab: nextTab as AgentConsoleTab },
                  })
                }}
              >
                <TabsList className='w-max min-w-full justify-start sm:min-w-0'>
                  {AGENT_CONSOLE_TABS.map((tabId) => (
                    <TabsTrigger key={tabId} value={tabId} className='px-3'>
                      {t(AGENT_CONSOLE_TAB_META[tabId].labelKey)}
                    </TabsTrigger>
                  ))}
                </TabsList>
              </Tabs>
            </div>
            <div
              aria-hidden='true'
              className='from-background pointer-events-none absolute inset-y-0 right-0 w-8 bg-gradient-to-l to-transparent sm:hidden'
            />
          </div>

          {renderTabBody()}
        </div>
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}
