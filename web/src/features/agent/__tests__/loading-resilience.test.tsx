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
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  cleanup,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import { AdminAgentsPage } from '../admin/index'
import * as agentApi from '../api'
import { SubUserLogsDrawer } from '../console/sub-user-dialogs'
import {
  AGENT_READ_QUERY_MAX_RETRIES,
  shouldRetryAgentReadQuery,
} from '../lib/helpers'
import type {
  AdminAgentSummary,
  AdminAgentsPageResponse,
  AgentPageResponse,
  AgentSubUserLogEntry,
  AgentSubUserRow,
} from '../types'

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  vi.unstubAllEnvs()
  useAuthStore.getState().auth.reset()
})

function createQueryClient() {
  return new QueryClient({
    defaultOptions: {
      queries: { retry: false },
      mutations: { retry: false },
    },
  })
}

const sampleAgentA: AdminAgentSummary = {
  id: 1,
  user_id: 10,
  code: 'AG-10001',
  name: 'Alice Studio',
  status: 1,
  level: 1,
  subdomain_prefix: 'alice',
  brand_name: 'Alice Studio',
  logo_url: '',
  footer_html: '',
  contact_info: 'alice@example.com',
  default_wholesale_ratio: '0.800000',
  allowed_models: [],
  allowed_groups: ['default'],
  default_sub_user_group: 'default',
  default_template_id: 1,
  allow_self_register: 1,
  allow_sub_online_topup: true,
  enforce_api_host_isolation: 0,
  register_welcome_quota: 0,
  max_sub_users: 500,
  initial_wallet_quota: 0,
  initial_used_quota: 0,
  remark: '',
  created_at: 1700000000,
  updated_at: 1700000000,
  username: 'alice_agent',
  wallet_quota: 5000000,
  sub_user_count: 2,
  pending_profit_quota: 0,
  settled_profit_quota: 0,
  subdomain_url: 'https://alice.28.al',
}

const sampleAgentB: AdminAgentSummary = {
  ...sampleAgentA,
  id: 2,
  user_id: 11,
  code: 'AG-10002',
  name: 'Bob Cloud',
  subdomain_prefix: 'bob',
  brand_name: 'Bob Cloud',
  username: 'bob_agent',
  subdomain_url: 'https://bob.28.al',
}

describe('Agent weak-network loading resilience & piggybacked pending count', () => {
  test('listAdminAgents and agent GET reads pass 15s timeout while financial mutations keep default timeout', async () => {
    const getSpy = vi.spyOn(api, 'get').mockResolvedValue({
      data: {
        success: true,
        data: {
          page: 1,
          page_size: 20,
          total: 1,
          items: [sampleAgentA],
          pending_applications_count: 3,
        },
      },
    } as never)
    const postSpy = vi.spyOn(api, 'post').mockResolvedValue({
      data: {
        success: true,
        data: { ledger: { id: 1 }, replayed: false },
      },
    } as never)

    const res = await agentApi.listAdminAgents({ p: 1, page_size: 20 })
    expect(res.pending_applications_count).toBe(3)
    expect(getSpy).toHaveBeenCalledWith('/api/admin/agents', {
      params: { p: 1, page_size: 20 },
      timeout: agentApi.AGENT_READ_TIMEOUT_MS,
    })
    expect(agentApi.AGENT_READ_TIMEOUT_MS).toBe(15_000)

    await agentApi.getAgentOverview()
    expect(getSpy).toHaveBeenCalledWith('/api/agent/overview', {
      timeout: 15_000,
    })

    await agentApi.fundAdminAgent(1, {
      action: 'fund',
      amount: 1000,
      idempotency_key: 'fund-key-1',
      remark: 'topup',
    })
    expect(postSpy).toHaveBeenCalledWith('/api/admin/agents/1/fund', {
      action: 'fund',
      amount: 1000,
      idempotency_key: 'fund-key-1',
      remark: 'topup',
    })
  })

  test('AdminAgentsPage mounts with only GET /api/admin/agents when pending_applications_count is returned and renders badge', async () => {
    const listAgentsSpy = vi
      .spyOn(agentApi, 'listAdminAgents')
      .mockResolvedValue({
        page: 1,
        page_size: 20,
        total: 1,
        items: [sampleAgentA],
        pending_applications_count: 4,
      })
    const listAppsSpy = vi
      .spyOn(agentApi, 'listAdminAgentApplications')
      .mockResolvedValue({
        page: 1,
        page_size: 1,
        total: 0,
        pending_count: 0,
        items: [],
      })

    useAuthStore.getState().auth.setUser({
      id: 1,
      username: 'root',
      role: ROLE.SUPER_ADMIN,
    })

    render(
      <QueryClientProvider client={createQueryClient()}>
        <AdminAgentsPage />
      </QueryClientProvider>
    )

    expect(await screen.findByText('Alice Studio')).toBeVisible()
    expect(screen.getByText('4')).toBeVisible()
    expect(listAgentsSpy).toHaveBeenCalledTimes(1)
    expect(listAppsSpy).not.toHaveBeenCalled()
  })

  test('AdminAgentsPage skips fallback request when piggybacked pending_applications_count is 0', async () => {
    vi.spyOn(agentApi, 'listAdminAgents').mockResolvedValue({
      page: 1,
      page_size: 20,
      total: 1,
      items: [sampleAgentA],
      pending_applications_count: 0,
    })
    const listAppsSpy = vi.spyOn(agentApi, 'listAdminAgentApplications')

    useAuthStore.getState().auth.setUser({
      id: 1,
      username: 'root',
      role: ROLE.SUPER_ADMIN,
    })

    render(
      <QueryClientProvider client={createQueryClient()}>
        <AdminAgentsPage />
      </QueryClientProvider>
    )

    expect(await screen.findByText('Alice Studio')).toBeVisible()
    expect(listAppsSpy).not.toHaveBeenCalled()
  })

  test('AdminAgentsPage transitions cleanly to ErrorState on timeout and recovers on Retry', async () => {
    const user = userEvent.setup()
    const timeoutErr = Object.assign(new Error('timeout of 15000ms exceeded'), {
      code: 'ECONNABORTED',
    })
    const listAgentsSpy = vi
      .spyOn(agentApi, 'listAdminAgents')
      .mockRejectedValueOnce(timeoutErr)
      .mockResolvedValueOnce({
        page: 1,
        page_size: 20,
        total: 1,
        items: [sampleAgentA],
        pending_applications_count: 2,
      })
    const listAppsSpy = vi.spyOn(agentApi, 'listAdminAgentApplications')

    useAuthStore.getState().auth.setUser({
      id: 1,
      username: 'root',
      role: ROLE.SUPER_ADMIN,
    })

    render(
      <QueryClientProvider client={createQueryClient()}>
        <AdminAgentsPage />
      </QueryClientProvider>
    )

    const retryBtn = await screen.findByRole('button', { name: 'Retry' })
    expect(retryBtn).toBeVisible()
    expect(listAppsSpy).not.toHaveBeenCalled()

    await user.click(retryBtn)

    expect(await screen.findByText('Alice Studio')).toBeVisible()
    expect(screen.getByText('2')).toBeVisible()
    expect(listAgentsSpy).toHaveBeenCalledTimes(2)
    expect(listAppsSpy).not.toHaveBeenCalled()
  })

  test('AdminAgentsPage keeps previous rows visible without blank loading flash while filtering', async () => {
    const user = userEvent.setup()
    const deferred: { resolve?: (value: AdminAgentsPageResponse) => void } = {}

    const listAgentsSpy = vi
      .spyOn(agentApi, 'listAdminAgents')
      .mockResolvedValueOnce({
        page: 1,
        page_size: 20,
        total: 1,
        items: [sampleAgentA],
        pending_applications_count: 1,
      })
      .mockImplementationOnce(
        () =>
          new Promise<AdminAgentsPageResponse>((resolve) => {
            deferred.resolve = resolve
          })
      )

    useAuthStore.getState().auth.setUser({
      id: 1,
      username: 'root',
      role: ROLE.SUPER_ADMIN,
    })

    render(
      <QueryClientProvider client={createQueryClient()}>
        <AdminAgentsPage />
      </QueryClientProvider>
    )

    expect(await screen.findByText('Alice Studio')).toBeVisible()

    const searchInput = screen.getByPlaceholderText(
      'Search name, code, or prefix...'
    )
    await user.type(searchInput, 'bob')

    await waitFor(() => expect(listAgentsSpy).toHaveBeenCalledTimes(2))

    // Previous row stays rendered (keepPreviousData) instead of flashing blank LoadingState.
    expect(screen.getByText('Alice Studio')).toBeVisible()
    expect(screen.queryByText('Loading...')).toBeNull()

    deferred.resolve?.({
      page: 1,
      page_size: 20,
      total: 1,
      items: [sampleAgentB],
      pending_applications_count: 1,
    })

    expect(await screen.findByText('Bob Cloud')).toBeVisible()
  })

  test('AdminAgentsPage preserves fresher pending badge count across tab switches without reverting to stale cache', async () => {
    const user = userEvent.setup()
    let now = 1_700_000_000_000
    vi.spyOn(Date, 'now').mockImplementation(() => now)

    vi.spyOn(agentApi, 'listAdminAgents').mockResolvedValue({
      page: 1,
      page_size: 20,
      total: 1,
      items: [sampleAgentA],
      pending_applications_count: 3,
    })
    vi.spyOn(agentApi, 'listAdminAgentApplications').mockResolvedValue({
      page: 1,
      page_size: 1,
      total: 1,
      pending_count: 1,
      items: [],
    })

    useAuthStore.getState().auth.setUser({
      id: 1,
      username: 'root',
      role: ROLE.SUPER_ADMIN,
    })

    const qc = new QueryClient({
      defaultOptions: {
        queries: { retry: false, staleTime: 60_000 },
        mutations: { retry: false },
      },
    })

    render(
      <QueryClientProvider client={qc}>
        <AdminAgentsPage />
      </QueryClientProvider>
    )

    expect(await screen.findByText('Alice Studio')).toBeVisible()
    const applicationsTab = screen.getByRole('tab', { name: /Applications/i })
    expect(within(applicationsTab).getByText('3')).toBeVisible()

    // Advance clock deterministically so pendingBadgeQuery has a newer dataUpdatedAt than listQuery.
    now += 5_000
    await user.click(applicationsTab)
    expect(await within(applicationsTab).findByText('1')).toBeVisible()

    // Switching back to Agents tab while listQuery serves cached data keeps fresher count (1), never reverting to 3.
    await user.click(screen.getByRole('tab', { name: /^Agents$/i }))
    expect(await screen.findByText('Alice Studio')).toBeVisible()
    expect(within(applicationsTab).getByText('1')).toBeVisible()
    expect(within(applicationsTab).queryByText('3')).toBeNull()
  })

  test('SubUserLogsDrawer never leaks Customer A logs under Customer B while loading', async () => {
    const customerA: AgentSubUserRow = {
      id: 1,
      agent_id: 1,
      user_id: 101,
      status: 1,
      source: 'manual',
      pricing_template_id: 0,
      allowed_models: [],
      allowed_groups: ['default'],
      daily_quota_limit: 0,
      total_quota_limit: 0,
      remark: '',
      created_at: 1700000000,
      updated_at: 1700000000,
      username: 'customer_a',
      display_name: 'Customer A',
      email: 'a@example.com',
      user_status: 1,
      group: 'default',
      quota: 500000,
      used_quota: 10000,
      request_count: 5,
    }
    const customerB: AgentSubUserRow = {
      ...customerA,
      id: 2,
      user_id: 202,
      username: 'customer_b',
      display_name: 'Customer B',
      email: 'b@example.com',
    }

    const logA: AgentSubUserLogEntry = {
      id: 11,
      user_id: 101,
      created_at: 1700000100,
      type: 2,
      content: 'Customer A private log',
      username: 'customer_a',
      token_name: 'tok-a',
      model_name: 'gpt-4o-customer-a',
      quota: 1000,
      prompt_tokens: 100,
      completion_tokens: 50,
      use_time: 1,
      is_stream: false,
      group: 'default',
    }
    const logB: AgentSubUserLogEntry = {
      ...logA,
      id: 22,
      user_id: 202,
      content: 'Customer B private log',
      username: 'customer_b',
      token_name: 'tok-b',
      model_name: 'claude-customer-b',
    }

    const deferredB: {
      resolve?: (value: AgentPageResponse<AgentSubUserLogEntry>) => void
    } = {}

    const logsSpy = vi
      .spyOn(agentApi, 'listAgentSubUserLogs')
      .mockResolvedValueOnce({
        page: 1,
        page_size: 20,
        total: 1,
        items: [logA],
      })
      .mockImplementationOnce(
        () =>
          new Promise<AgentPageResponse<AgentSubUserLogEntry>>((resolve) => {
            deferredB.resolve = resolve
          })
      )

    const qc = createQueryClient()
    const { rerender } = render(
      <QueryClientProvider client={qc}>
        <SubUserLogsDrawer
          open
          onOpenChange={() => undefined}
          subUser={customerA}
        />
      </QueryClientProvider>
    )

    expect(await screen.findByText('gpt-4o-customer-a')).toBeVisible()
    expect(screen.getByText('Customer A private log')).toBeVisible()

    // Close drawer for Customer A.
    rerender(
      <QueryClientProvider client={qc}>
        <SubUserLogsDrawer
          open={false}
          onOpenChange={() => undefined}
          subUser={null}
        />
      </QueryClientProvider>
    )

    // Re-open permanently mounted drawer for Customer B while Customer B's request is in flight.
    rerender(
      <QueryClientProvider client={qc}>
        <SubUserLogsDrawer
          open
          onOpenChange={() => undefined}
          subUser={customerB}
        />
      </QueryClientProvider>
    )

    await waitFor(() => expect(logsSpy).toHaveBeenCalledTimes(2))
    expect(screen.getByText(/@customer_b/)).toBeVisible()
    // Customer A's rows MUST NEVER bleed under Customer B's header.
    expect(screen.queryByText('gpt-4o-customer-a')).toBeNull()
    expect(screen.queryByText('Customer A private log')).toBeNull()

    deferredB.resolve?.({
      page: 1,
      page_size: 20,
      total: 1,
      items: [logB],
    })

    expect(await screen.findByText('claude-customer-b')).toBeVisible()
    expect(screen.queryByText('gpt-4o-customer-a')).toBeNull()
  })

  test('shouldRetryAgentReadQuery skips deterministic 4xx and retries transient errors at most once in production', () => {
    vi.stubEnv('MODE', 'production')
    expect(AGENT_READ_QUERY_MAX_RETRIES).toBe(1)

    const nonRetryableStatuses = [400, 401, 403, 404, 409, 422]
    for (const status of nonRetryableStatuses) {
      expect(shouldRetryAgentReadQuery(0, { response: { status } })).toBe(false)
    }

    const siteUnavailable = {
      response: {
        status: 404,
        data: { code: 'AGENT_SITE_UNAVAILABLE' },
      },
    }
    expect(shouldRetryAgentReadQuery(0, siteUnavailable)).toBe(false)

    const retryableErrors: unknown[] = [
      { response: { status: 408 } },
      { response: { status: 429 } },
      { response: { status: 500 } },
      { response: { status: 503 } },
      Object.assign(new Error('timeout of 15000ms exceeded'), {
        code: 'ECONNABORTED',
      }),
      new Error('Network Error'),
    ]
    for (const err of retryableErrors) {
      expect(shouldRetryAgentReadQuery(0, err)).toBe(true)
      expect(shouldRetryAgentReadQuery(1, err)).toBe(false)
    }
  })
})
