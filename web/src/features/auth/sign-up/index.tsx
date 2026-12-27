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
import type { ReactNode } from 'react' // FORK-MOUNT: agent
import { useTranslation } from 'react-i18next'

import { Skeleton } from '@/components/ui/skeleton' // FORK-MOUNT: agent
import {
  AgentAuthBrandingBanner,
  AgentSubdomainBookmarkTip,
} from '@/features/agent/components/agent-auth-branding-banner' // FORK-MOUNT: agent
import { AgentSignUpClosedCard } from '@/features/agent/components/agent-sign-up-closed-card' // FORK-MOUNT: agent
import { useStatus } from '@/hooks/use-status'
import { useSystemConfigStore } from '@/stores/system-config-store' // FORK-MOUNT: agent

import { AuthLayout } from '../auth-layout'
import { TermsFooter } from '../components/terms-footer'
import { SignUpForm } from './components/sign-up-form'

export function SignUp() {
  const { t } = useTranslation()
  // FORK-MOUNT: agent — avoid mounting SignUpForm before cold-start /api/status resolves
  const { status, loading: statusLoading } = useStatus()
  const storeAgentSite = useSystemConfigStore((s) => s.config.agentSite)
  const agentSite =
    status?.agent_site ?? status?.data?.agent_site ?? storeAgentSite
  const isStatusColdLoading = statusLoading && !status
  const agentSelfRegisterClosed = Boolean(
    agentSite &&
      (status?.register_enabled === false ||
        status?.data?.register_enabled === false ||
        !agentSite.allow_self_register)
  )

  let formContent: ReactNode = <SignUpForm />
  if (isStatusColdLoading) {
    formContent = (
      <div className='space-y-4' aria-busy='true' aria-label={t('Loading...')}>
        <Skeleton className='h-10 w-full rounded-md' />
        <Skeleton className='h-10 w-full rounded-md' />
        <Skeleton className='h-10 w-full rounded-md' />
      </div>
    )
  } else if (agentSelfRegisterClosed && agentSite) {
    formContent = <AgentSignUpClosedCard agentSite={agentSite} />
  }

  return (
    <AuthLayout>
      <div className='w-full space-y-8'>
        {/* FORK-MOUNT: agent */}
        <AgentAuthBrandingBanner />
        <div className='space-y-2'>
          <h2 className='text-center text-2xl font-semibold tracking-tight sm:text-left'>
            {t('Create an account')}
          </h2>
          <p className='text-muted-foreground text-left text-sm sm:text-base'>
            {t('Already have an account?')}{' '}
            <Link
              to='/sign-in'
              className='hover:text-primary font-medium underline underline-offset-4'
            >
              {t('Sign in')}
            </Link>
            .
          </p>
        </div>

        {/* FORK-MOUNT: agent */}
        {formContent}

        {/* FORK-MOUNT: agent */}
        <AgentSubdomainBookmarkTip />

        <TermsFooter
          variant='sign-up'
          status={status}
          className='text-center'
        />
      </div>
    </AuthLayout>
  )
}
