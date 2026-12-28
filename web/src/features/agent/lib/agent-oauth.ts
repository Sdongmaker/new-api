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
import { watchOAuthPopupClosed } from '@/features/auth/lib/oauth-bind-window'
import {
  getOAuthSessionStorage,
  type OAuthModeStorage,
} from '@/features/auth/lib/oauth-callback-mode'
import type {
  LoginResult,
  SecurityProof,
  VerificationOperation,
} from '@/features/auth/secure-verification/types'
import type { ApiResponse, SystemStatus } from '@/features/auth/types'
import type { AccountSecurityResult } from '@/features/profile/types'
import { api } from '@/lib/api'
import {
  AuthOperationError,
  authRequestOptions,
  authResult,
} from '@/lib/secure-verification'
import {
  getServerErrorMessageKey,
  getServerMessage,
} from '@/lib/server-error-message'

export type AgentOAuthIntent = 'login' | 'bind' | 'verify'

export interface AgentOAuthStartPayload {
  provider: string
  intent: AgentOAuthIntent
  scope?: string
  context?: Record<string, unknown>
}

export interface AgentOAuthStartResponse {
  authorization_url: string
  state: string
  expires_at: number
}

export interface AgentOAuthBindExchangeData extends AccountSecurityResult {
  intent: 'bind'
  provider: string
  bound: boolean
}

export interface AgentOAuthVerifyExchangeData {
  intent: 'verify'
  provider: string
  proof: SecurityProof
}

export interface AgentOAuthPopupMarker {
  provider: string
  intent: 'bind' | 'verify'
}

export interface AgentOAuthPopupTicketMessage {
  type: typeof AGENT_OAUTH_POPUP_TICKET_MESSAGE
  intent: 'bind' | 'verify'
  provider: string
  ticket: string
}

export interface AgentOAuthPopupResultMessage {
  type: typeof AGENT_OAUTH_POPUP_RESULT_MESSAGE
  intent: 'bind' | 'verify'
  provider: string
  success: boolean
  message?: string
}

export const AGENT_OAUTH_POPUP_TICKET_MESSAGE = 'agent-oauth-popup-ticket'
export const AGENT_OAUTH_POPUP_RESULT_MESSAGE = 'agent-oauth-popup-result'

const AGENT_OAUTH_POPUP_STORAGE_KEY = 'agent_oauth_popup_flow'
const AGENT_OAUTH_LOGIN_REDIRECT_KEY = 'agent_oauth_login_redirect'

export function isAgentSubdomainStatus(
  status: SystemStatus | null | undefined
): boolean {
  return Boolean(status?.agent_site ?? status?.data?.agent_site)
}

export function rememberAgentOAuthLoginRedirect(redirect?: string): void {
  if (!redirect) return
  try {
    window.sessionStorage.setItem(AGENT_OAUTH_LOGIN_REDIRECT_KEY, redirect)
  } catch {
    // Login can still complete using the default destination.
  }
}

export function consumeAgentOAuthLoginRedirect(): string | null {
  try {
    const value = window.sessionStorage.getItem(AGENT_OAUTH_LOGIN_REDIRECT_KEY)
    window.sessionStorage.removeItem(AGENT_OAUTH_LOGIN_REDIRECT_KEY)
    return value
  } catch {
    return null
  }
}

export function markAgentOAuthPopup(
  storage: OAuthModeStorage | null | undefined,
  provider: string,
  intent: 'bind' | 'verify'
): boolean {
  if (!storage || !provider) return false
  try {
    const marker = JSON.stringify({ provider, intent })
    storage.setItem(AGENT_OAUTH_POPUP_STORAGE_KEY, marker)
    return storage.getItem(AGENT_OAUTH_POPUP_STORAGE_KEY) === marker
  } catch {
    return false
  }
}

export function readAgentOAuthPopupMarker(
  storage:
    | (OAuthModeStorage & { removeItem?: (key: string) => void })
    | null
    | undefined
): AgentOAuthPopupMarker | null {
  if (!storage) return null
  try {
    const raw = storage.getItem(AGENT_OAUTH_POPUP_STORAGE_KEY)
    if (!raw) return null
    storage.removeItem?.(AGENT_OAUTH_POPUP_STORAGE_KEY)
    const parsed: unknown = JSON.parse(raw)
    if (
      !parsed ||
      typeof parsed !== 'object' ||
      !('provider' in parsed) ||
      !('intent' in parsed)
    ) {
      return null
    }
    const { provider, intent } = parsed as {
      provider: unknown
      intent: unknown
    }
    if (
      typeof provider === 'string' &&
      provider.length > 0 &&
      (intent === 'bind' || intent === 'verify')
    ) {
      return { provider, intent }
    }
  } catch {
    return null
  }
  return null
}

export async function startAgentOAuth(
  payload: AgentOAuthStartPayload,
  options?: {
    signal?: AbortSignal
    proofToken?: string
  }
): Promise<AgentOAuthStartResponse> {
  const res = await api.post<ApiResponse<AgentOAuthStartResponse>>(
    '/api/agent/oauth/start',
    {
      provider: payload.provider,
      intent: payload.intent,
      ...(payload.scope ? { scope: payload.scope } : {}),
      ...(payload.context ? { context: payload.context } : {}),
    },
    {
      withCredentials: true,
      skipAuthRefresh: payload.intent === 'login',
      ...(options?.proofToken
        ? { headers: { 'X-Security-Proof': options.proofToken } }
        : {}),
      ...(payload.intent === 'bind' ? { singleUseAuthorization: true } : {}),
      signal: options?.signal,
      skipBusinessError: true,
      skipErrorHandler: true,
    }
  )

  const data = res.data?.data
  if (
    res.data?.success &&
    data &&
    typeof data.authorization_url === 'string' &&
    data.authorization_url.length > 0
  ) {
    return data
  }

  throw new AuthOperationError(
    getServerErrorMessageKey(res.data) ||
      getServerMessage(res.data) ||
      'Failed to initialize OAuth',
    (res.data as { code?: string } | undefined)?.code
  )
}

export async function exchangeAgentOAuthTicket<T = LoginResult>(
  ticket: string,
  options?: {
    signal?: AbortSignal
    authenticated?: boolean
    skipAuthRefresh?: boolean
  }
): Promise<ApiResponse<T>> {
  const authenticated = options?.authenticated === true
  const res = await api.post<ApiResponse<T>>(
    '/api/agent/oauth/exchange',
    { ticket },
    {
      ...authRequestOptions,
      withCredentials: true,
      disableDuplicate: true,
      ...(authenticated
        ? { singleUseAuthorization: true }
        : { skipAuthRefresh: options?.skipAuthRefresh ?? true }),
      signal: options?.signal,
    }
  )
  return res.data
}

interface AgentOAuthPopupExchange {
  ticket: string
  signal: AbortSignal
  finish: (result: { success: boolean; message?: string }) => void
}

interface AgentOAuthPopupOptions {
  provider: string
  intent: 'bind' | 'verify'
  signal: AbortSignal
  prepare: (signal: AbortSignal) => Promise<{ url: string }>
}

/**
 * Opens a same-origin popup synchronously on user click, navigates it to the
 * brokered provider authorization URL, and waits for `/oauth/agent-callback`
 * to hand back the 60s opaque single-use ticket via strict same-origin postMessage.
 */
export function openAgentOAuthPopup(
  options: AgentOAuthPopupOptions
): Promise<AgentOAuthPopupExchange> {
  if (options.signal.aborted) return Promise.reject(options.signal.reason)
  const popup = window.open('', '_blank')
  if (!popup) {
    return Promise.reject(new AuthOperationError('OAuth pop-up was blocked'))
  }
  const controller = new AbortController()
  return new Promise((resolve, reject) => {
    let received = false
    let finished = false
    let stopCloseWatcher: () => void = () => undefined

    const cleanup = () => {
      window.removeEventListener('message', onMessage)
      options.signal.removeEventListener('abort', onAbort)
      stopCloseWatcher()
      clearTimeout(deadline)
    }
    const fail = (error: unknown) => {
      if (finished) return
      finished = true
      const failure = AuthOperationError.from(error)
      controller.abort(failure)
      cleanup()
      if (!popup.closed) popup.close()
      reject(failure)
    }
    const onAbort = () => fail(options.signal.reason)
    const finish: AgentOAuthPopupExchange['finish'] = (result) => {
      if (finished) return
      finished = true
      cleanup()
      if (!popup.closed) {
        const msg: AgentOAuthPopupResultMessage = {
          type: AGENT_OAUTH_POPUP_RESULT_MESSAGE,
          intent: options.intent,
          provider: options.provider,
          ...result,
        }
        popup.postMessage(msg, window.location.origin)
        popup.close()
      }
    }
    const onMessage = (event: MessageEvent<unknown>) => {
      if (
        received ||
        finished ||
        event.origin !== window.location.origin ||
        event.source !== popup
      ) {
        return
      }
      const message = event.data as Partial<AgentOAuthPopupTicketMessage> | null
      if (
        !message ||
        message.type !== AGENT_OAUTH_POPUP_TICKET_MESSAGE ||
        message.intent !== options.intent ||
        message.provider !== options.provider ||
        typeof message.ticket !== 'string' ||
        message.ticket.length === 0
      ) {
        return
      }
      received = true
      stopCloseWatcher()
      clearTimeout(deadline)
      window.removeEventListener('message', onMessage)
      resolve({
        ticket: message.ticket,
        signal: controller.signal,
        finish,
      })
    }

    window.addEventListener('message', onMessage)
    options.signal.addEventListener('abort', onAbort, { once: true })
    stopCloseWatcher = watchOAuthPopupClosed(popup, () =>
      fail(
        new AuthOperationError(
          'OAuth authorization was cancelled.',
          'AUTH_CANCELLED'
        )
      )
    )
    const deadline = setTimeout(
      () =>
        fail(
          new AuthOperationError(
            'OAuth authorization timed out. Please try again.'
          )
        ),
      10 * 60_000
    )

    void options
      .prepare(controller.signal)
      .then(({ url }) => {
        if (finished || popup.closed) return
        if (
          !markAgentOAuthPopup(
            getOAuthSessionStorage(popup),
            options.provider,
            options.intent
          )
        ) {
          throw new AuthOperationError('OAuth popup storage is unavailable.')
        }
        popup.location.replace(url)
      })
      .catch(fail)
  })
}

export async function completeAgentOAuthBindPopup(
  provider: string,
  authorizationUrl: string,
  signal: AbortSignal
): Promise<AccountSecurityResult> {
  let exchange: AgentOAuthPopupExchange | undefined
  try {
    exchange = await openAgentOAuthPopup({
      provider,
      intent: 'bind',
      signal,
      prepare: async () => ({ url: authorizationUrl }),
    })
    const outcome = await authResult<AgentOAuthBindExchangeData>(
      api.post(
        '/api/agent/oauth/exchange',
        { ticket: exchange.ticket },
        {
          ...authRequestOptions,
          withCredentials: true,
          singleUseAuthorization: true,
          disableDuplicate: true,
          signal: exchange.signal,
        }
      )
    )
    exchange.signal.throwIfAborted()
    exchange.finish({ success: true })
    return { notification_warning: Boolean(outcome.notification_warning) }
  } catch (error) {
    const failure = AuthOperationError.from(
      exchange?.signal.aborted ? exchange.signal.reason : error
    )
    exchange?.finish({ success: false, message: failure.message })
    throw failure
  }
}

export async function verifyAgentOAuth(
  provider: string,
  operation: VerificationOperation,
  signal: AbortSignal
): Promise<SecurityProof> {
  const exchange = await openAgentOAuthPopup({
    provider,
    intent: 'verify',
    signal,
    prepare: async (popupSignal) => {
      const startRes = await startAgentOAuth(
        {
          provider,
          intent: 'verify',
          scope: operation.scope,
          context: operation.context,
        },
        { signal: popupSignal }
      )
      return { url: startRes.authorization_url }
    },
  })
  try {
    const outcome = await authResult<AgentOAuthVerifyExchangeData>(
      api.post(
        '/api/agent/oauth/exchange',
        { ticket: exchange.ticket },
        {
          ...authRequestOptions,
          withCredentials: true,
          singleUseAuthorization: true,
          disableDuplicate: true,
          signal: exchange.signal,
        }
      )
    )
    exchange.signal.throwIfAborted()
    if (!outcome?.proof) {
      throw new AuthOperationError('Verification proof was not returned')
    }
    exchange.finish({ success: true })
    return outcome.proof
  } catch (error) {
    const failure = AuthOperationError.from(
      exchange.signal.aborted ? exchange.signal.reason : error
    )
    exchange.finish({ success: false, message: failure.message })
    throw failure
  }
}
