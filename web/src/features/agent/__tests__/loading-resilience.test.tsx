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
import { cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import { AdminAgentsPage } from '../admin/index'
import * as agentApi from '../api'
import {
  AGENT_READ_QUERY_MAX_RETRIES,
  shouldRetryAgentReadQuery,
} from '../lib/helpers'
import type { AdminAgentSummary, AdminAgentsPageResponse } from '../types'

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
    let resolveNextPage: ((value: AdminAgentsPageResponse) => void) | null =
      null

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
            resolveNextPage = resolve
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

    resolveNextPage?.({
      page: 1,
      page_size: 20,
      total: 1,
      items: [sampleAgentB],
      pending_applications_count: 1,
    })

    expect(await screen.findByText('Bob Cloud')).toBeVisible()
  })

  test('shouldRetryAgentReadQuery enforces bounded max 1 retry in production and skips 401/403/unavailable errors', () => {
    vi.stubEnv('MODE', 'production')

    const timeoutErr = Object.assign(new Error('timeout of 15000ms exceeded'), {
      code: 'ECONNABORTED',
    })
    expect(AGENT_READ_QUERY_MAX_RETRIES).toBe(1)
    expect(shouldRetryAgentReadQuery(0, timeoutErr)).toBe(true)
    expect(shouldRetryAgentReadQuery(1, timeoutErr)).toBe(false)

    const auth401 = { response: { status: 401 } }
    const auth403 = { response: { status: 403 } }
    const siteUnavailable = {
      response: {
        status: 404,
        data: { code: 'AGENT_SITE_UNAVAILABLE' },
      },
    }
    expect(shouldRetryAgentReadQuery(0, auth401)).toBe(false)
    expect(shouldRetryAgentReadQuery(0, auth403)).toBe(false)
    expect(shouldRetryAgentReadQuery(0, siteUnavailable)).toBe(false)
  })
})
