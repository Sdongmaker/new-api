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
import { createFileRoute, useNavigate, useSearch } from '@tanstack/react-router'
import i18next from 'i18next'
import { AlertCircle } from 'lucide-react'
import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Button } from '@/components/ui/button'
import {
  AGENT_OAUTH_POPUP_RESULT_MESSAGE,
  AGENT_OAUTH_POPUP_TICKET_MESSAGE,
  consumeAgentOAuthLoginRedirect,
  exchangeAgentOAuthTicket,
  readAgentOAuthPopupMarker,
  type AgentOAuthPopupMarker,
  type AgentOAuthPopupResultMessage,
  type AgentOAuthPopupTicketMessage,
} from '@/features/agent/lib/agent-oauth'
import { AuthLayout } from '@/features/auth/auth-layout'
import { OAuthCallbackScreen } from '@/features/auth/components/oauth-callback-screen'
import { useAuthRedirect } from '@/features/auth/hooks/use-auth-redirect'
import { sanitizeAuthRedirect } from '@/features/auth/lib/auth-redirect'
import { startOAuthBindResponseDeadline } from '@/features/auth/lib/oauth-bind-window'
import { getOAuthSessionStorage } from '@/features/auth/lib/oauth-callback-mode'
import type { LoginResult } from '@/features/auth/secure-verification/types'
import type { ApiResponse } from '@/features/auth/types'
import { handleServerError } from '@/lib/handle-server-error'
import { AuthOperationError } from '@/lib/secure-verification'
import {
  getServerErrorMessage,
  getServerErrorMessageKey,
  getServerMessage,
} from '@/lib/server-error-message'

function resolveInitialTicket(searchTicket: unknown): string {
  if (typeof searchTicket === 'string' && searchTicket.trim().length > 0) {
    return searchTicket.trim()
  }
  if (typeof window === 'undefined') return ''
  return new URLSearchParams(window.location.search).get('ticket')?.trim() ?? ''
}

function resolveInitialPopupMarker(): AgentOAuthPopupMarker | null {
  if (typeof window === 'undefined' || !window.opener || window.opener.closed) {
    return null
  }
  return readAgentOAuthPopupMarker(getOAuthSessionStorage(window))
}

export function AgentOAuthCallbackPage() {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const { handleLoginResult } = useAuthRedirect()
  const search = useSearch({ from: '/oauth/agent-callback' }) as {
    ticket?: string
  }

  // Capture initial ticket & popup marker once before stripping ?ticket=... from the URL bar.
  const [initialTicket] = useState<string>(() =>
    resolveInitialTicket(search.ticket)
  )
  const [popupMarker] = useState<AgentOAuthPopupMarker | null>(
    resolveInitialPopupMarker
  )
  const [errorMessage, setErrorMessage] = useState<string | null>(() =>
    initialTicket ? null : i18next.t('Invalid or expired authorization ticket')
  )
  const exchangeRef = useRef<{
    ticket: string
    request: Promise<ApiResponse<LoginResult>>
  } | null>(null)
  const completedRef = useRef<string | null>(null)

  const mode: 'login' | 'bind' | 'verify' = popupMarker?.intent ?? 'login'
  const provider = popupMarker?.provider ?? 'account'

  useEffect(() => {
    if (typeof window === 'undefined') return

    // Immediately scrub the single-use ticket from the address bar & history.
    if (window.location.search) {
      window.history.replaceState({}, '', window.location.pathname)
    }

    if (!initialTicket) {
      toast.error(i18next.t('Invalid or expired authorization ticket'))
      return
    }

    if (popupMarker && (mode === 'bind' || mode === 'verify')) {
      const opener = window.opener
      if (!opener || opener.closed) {
        toast.error(i18next.t('OAuth window is no longer available.'))
        return
      }

      let cancelResultTimeout: () => void = () => undefined
      let delayedClose: number | undefined
      const handlePopupResult = (event: MessageEvent<unknown>) => {
        if (
          event.origin !== window.location.origin ||
          event.source !== opener
        ) {
          return
        }
        const result =
          event.data as Partial<AgentOAuthPopupResultMessage> | null
        if (
          !result ||
          result.type !== AGENT_OAUTH_POPUP_RESULT_MESSAGE ||
          result.intent !== mode ||
          result.provider !== popupMarker.provider
        ) {
          return
        }
        cancelResultTimeout()
        if (result.success) {
          if (mode === 'bind') {
            toast.success(i18next.t('Binding successful!'))
          }
          window.close()
          return
        }
        const errText = result.message
          ? i18next.t(result.message)
          : i18next.t('OAuth failed')
        setErrorMessage(errText)
        handleServerError(result, i18next.t('OAuth failed'))
        delayedClose = window.setTimeout(() => window.close(), 1500)
      }

      window.addEventListener('message', handlePopupResult)
      cancelResultTimeout = startOAuthBindResponseDeadline(() => {
        const timeoutMsg = i18next.t(
          'OAuth authorization timed out. Please try again.'
        )
        setErrorMessage(timeoutMsg)
        toast.error(timeoutMsg)
        delayedClose = window.setTimeout(() => window.close(), 1500)
      })

      const ticketMessage: AgentOAuthPopupTicketMessage = {
        type: AGENT_OAUTH_POPUP_TICKET_MESSAGE,
        intent: mode,
        provider: popupMarker.provider,
        ticket: initialTicket,
      }
      opener.postMessage(ticketMessage, window.location.origin)

      return () => {
        window.removeEventListener('message', handlePopupResult)
        cancelResultTimeout()
        if (delayedClose !== undefined) window.clearTimeout(delayedClose)
      }
    }

    if (completedRef.current === initialTicket) return
    let active = true
    void (async () => {
      try {
        if (exchangeRef.current?.ticket !== initialTicket) {
          exchangeRef.current = {
            ticket: initialTicket,
            request: exchangeAgentOAuthTicket<LoginResult>(initialTicket, {
              authenticated: false,
            }),
          }
        }
        const response = await exchangeRef.current.request
        if (!active) return
        if (response?.success && response.data) {
          completedRef.current = initialTicket
          if (
            await handleLoginResult(
              response.data,
              consumeAgentOAuthLoginRedirect() ?? undefined
            )
          ) {
            toast.success(i18next.t('Signed in successfully!'))
          }
          return
        }
        const messageKey = getServerErrorMessageKey(response)
        const displayMessage = messageKey
          ? i18next.t(messageKey)
          : getServerMessage(response) || i18next.t('OAuth failed')
        setErrorMessage(displayMessage)
        handleServerError(response, displayMessage)
      } catch (error: unknown) {
        if (!active) return
        const authErr = AuthOperationError.from(
          error,
          i18next.t('OAuth failed')
        )
        setErrorMessage(
          getServerErrorMessage(authErr, i18next.t('OAuth failed'))
        )
        handleServerError(authErr)
      }
    })()

    return () => {
      active = false
    }
  }, [handleLoginResult, initialTicket, mode, popupMarker])

  const handleBackToSignIn = () => {
    const href =
      sanitizeAuthRedirect('/sign-in', window.location.origin) ?? '/sign-in'
    void navigate({ href, replace: true })
  }

  if (errorMessage) {
    return (
      <AuthLayout>
        <div className='w-full space-y-6 text-center'>
          <div className='flex flex-col items-center space-y-3'>
            <div className='bg-destructive/10 text-destructive flex h-14 w-14 items-center justify-center rounded-2xl'>
              <AlertCircle className='h-7 w-7' aria-hidden='true' />
            </div>
            <h2 className='text-xl font-semibold tracking-tight'>
              {t('Third-party authorization failed')}
            </h2>
            <p
              role='alert'
              className='text-muted-foreground max-w-sm text-sm leading-relaxed'
            >
              {errorMessage}
            </p>
          </div>
          {mode === 'login' && (
            <Button
              type='button'
              variant='outline'
              onClick={handleBackToSignIn}
              className='w-full'
            >
              {t('Back to sign in')}
            </Button>
          )}
        </div>
      </AuthLayout>
    )
  }

  return <OAuthCallbackScreen provider={provider} mode={mode} />
}

export const Route = createFileRoute('/oauth/agent-callback')({
  component: AgentOAuthCallbackPage,
})
