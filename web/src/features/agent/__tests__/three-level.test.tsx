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
import type { ReactNode } from 'react'
import { afterEach, describe, expect, test, vi } from 'vitest'
import { toast } from 'sonner'

import { Wallet } from '@/features/wallet'
import * as walletApi from '@/features/wallet/api'
import * as libApi from '@/lib/api'
import { ROLE } from '@/lib/roles'
import { STATUS_QUERY_KEY } from '@/lib/status-query'
import { useAuthStore } from '@/stores/auth-store'
import { useSystemConfigStore } from '@/stores/system-config-store'

import { AgentFormDialog } from '../admin/agent-form-dialog'
import { AdminAgentsPage } from '../admin/index'
import { AdminReconcileDrawer } from '../admin/reconcile-drawer'
import * as agentApi from '../api'
import { ApplyAgentCard } from '../application/apply-agent-card'
import { AgentContactRechargeCard } from '../components/agent-contact-recharge-card'
import { AgentOnlineWallet } from '../components/agent-online-wallet'
import { ReconcilePanel, TreeReconcilePanel } from '../components/reconcile-panel'
import { AgentConsole } from '../console/index'
import { AgentLedgerTab } from '../console/ledger-tab'
import { AgentPricingTab } from '../console/pricing-tab'
import { AgentProfitsTab } from '../console/profits-tab'
import {
  CreateSubAgentDialog,
  EditSubAgentDialog,
  SubAgentQuotaDialog,
} from '../console/sub-agent-dialogs'
import { SubAgentWholesaleDrawer } from '../console/sub-agent-wholesale-drawer'
import { AgentSubAgentsTab } from '../console/sub-agents-tab'
import type {
  AdminAgentSummary,
  AgentOverviewStats,
  AgentReconcileReport,
  AgentTreeReconcileReport,
  SubAgentRow,
} from '../types'

const mockNavigate = vi.fn()

vi.mock('@tanstack/react-router', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@tanstack/react-router')>()
  return {
    ...actual,
    useNavigate: () => mockNavigate,
    useLocation: (opts?: { select?: (loc: { hash: string }) => unknown }) =>
      opts?.select ? opts.select({ hash: '' }) : { hash: '' },
    Link: (props: { to: string; className?: string; children?: ReactNode }) => (
      <a href={props.to} className={props.className}>
        {props.children}
      </a>
    ),
  }
})

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  mockNavigate.mockReset()
  useAuthStore.getState().auth.reset()
  useSystemConfigStore.getState().setConfig({ agentSite: undefined })
})

function createQueryClient() {
  const qc = new QueryClient({
    defaultOptions: {
      queries: { retry: false },
      mutations: { retry: false },
    },
  })
  qc.setQueryData(STATUS_QUERY_KEY, {
    price: 1,
    quota_per_unit: 500000,
    quota_display_type: 'USD',
    usd_exchange_rate: 1,
  })
  return qc
}

const sampleL1AdminRow: AdminAgentSummary = {
  id: 1,
  user_id: 10,
  code: 'AG-10001',
  name: 'Alice L1',
  status: 1,
  effective_status: 1,
  level: 1,
  parent_agent_id: 0,
  root_agent_id: 1,
  allow_create_sub_agent: 1,
  max_sub_agents: 10,
  direct_sub_agent_count: 2,
  subdomain_prefix: 'alice',
  brand_name: 'Alice AI',
  logo_url: '',
  footer_html: '',
  contact_info: 'tg:@alice',
  default_wholesale_ratio: '0.800000',
  allowed_models: ['gpt-4o'],
  allowed_groups: ['default'],
  default_sub_user_group: 'default',
  default_template_id: 1,
  allow_self_register: 1,
  allow_sub_online_topup: true,
  allow_self_online_topup: true,
  enforce_api_host_isolation: 0,
  register_welcome_quota: 0,
  max_sub_users: 500,
  initial_wallet_quota: 0,
  initial_used_quota: 0,
  remark: '',
  created_at: 1700000000,
  updated_at: 1700000000,
  username: 'alice_l1',
  wallet_quota: 5000000,
  sub_user_count: 3,
  pending_profit_quota: 0,
  settled_profit_quota: 100000,
  subdomain_url: 'https://alice.28.al',
}

const sampleL2AdminRow: AdminAgentSummary = {
  ...sampleL1AdminRow,
  id: 2,
  user_id: 20,
  code: 'AG-20002',
  name: 'Bob L2',
  status: 1,
  effective_status: 2,
  level: 2,
  parent_agent_id: 1,
  parent_code: 'AG-10001',
  parent_name: 'Alice L1',
  root_agent_id: 1,
  direct_sub_agent_count: 1,
  subdomain_prefix: 'bob',
  username: 'bob_l2',
  subdomain_url: 'https://bob.28.al',
}

const sampleL3AdminRow: AdminAgentSummary = {
  ...sampleL2AdminRow,
  id: 3,
  user_id: 30,
  code: 'AG-30003',
  name: 'Carol L3',
  status: 1,
  effective_status: 1,
  level: 3,
  parent_agent_id: 2,
  parent_code: 'AG-20002',
  parent_name: 'Bob L2',
  root_agent_id: 1,
  allow_create_sub_agent: 0,
  max_sub_agents: 0,
  direct_sub_agent_count: 0,
  subdomain_prefix: 'carol',
  username: 'carol_l3',
  subdomain_url: 'https://carol.28.al',
}

const sampleSubAgentRow: SubAgentRow = {
  id: 2,
  code: 'AG-20002',
  user_id: 20,
  username: 'bob_l2',
  name: 'Bob L2',
  brand_name: 'Bob AI',
  subdomain_prefix: 'bob',
  subdomain_url: 'https://bob.28.al',
  contact_info: '@bob_tg',
  logo_url: '',
  level: 2,
  status: 1,
  effective_status: 1,
  default_wholesale_ratio: '0.900000',
  allowed_models: ['gpt-4o'],
  allowed_groups: ['default'],
  default_sub_user_group: 'default',
  max_sub_users: 500,
  allow_create_sub_agent: 1,
  max_sub_agents: 5,
  allow_self_register: 1,
  allow_sub_online_topup: true,
  allow_self_online_topup: true,
  enforce_api_host_isolation: 0,
  wallet_quota: 10000000,
  max_recallable_quota: 4000000,
  direct_sub_user_count: 4,
  direct_sub_agent_count: 1,
  settled_override_profit: 250000,
  pending_override_profit: 50000,
  remark: '',
  created_at: 1700000000,
  updated_at: 1700000000,
}

const sampleL2Reconcile: AgentReconcileReport = {
  agent_id: 2,
  agent_user_id: 20,
  level: 2,
  platform_net_funded: 0,
  parent_net_funded: 10000000,
  agent_online_funded: 2000000,
  sub_users_online_topup: 0,
  override_settled_profit: 500000,
  lhs_total: 12500000,
  agent_wallet_quota: 6000000,
  sub_users_wallet_quota: 2000000,
  net_transferred_to_sub_agents: 3000000,
  agent_self_net_consumed: 500000,
  sub_users_wholesale_consumed: 800000,
  pending_profit_quota: 200000,
  rhs_total: 12500000,
  diff: 0,
  balanced: true,
  pending_override_profit: 150000,
  settled_profit_quota: 600000,
  reversed_profit_quota: 0,
  sub_users_retail_consumed: 1000000,
  direct_sub_agent_count: 1,
  batch_update_warning: false,
  computed_at: 1700000000,
}

const sampleTreeReconcile: AgentTreeReconcileReport = {
  root_agent_id: 1,
  root_agent_user_id: 10,
  agent_count: 3,
  tree_platform_net_funded: 20000000,
  tree_agent_online_funded: 2000000,
  tree_sub_users_online_topup: 1000000,
  lhs_total: 23000000,
  tree_agents_wallet_quota: 11000000,
  tree_sub_users_wallet_quota: 5000000,
  root_agent_self_net_consumed: 1000000,
  tree_downstream_wholesale_consumed: 5500000,
  tree_pending_profit_quota: 500000,
  rhs_total: 23000000,
  diff: 0,
  balanced: true,
  tree_settled_profit_quota: 1200000,
  tree_reversed_profit_quota: 0,
  batch_update_warning: false,
  computed_at: 1700000000,
  nodes: [
    {
      agent_id: 1,
      code: 'AG-10001',
      name: 'Alice L1',
      level: 1,
      parent_agent_id: 0,
      subdomain_prefix: 'alice',
      status: 1,
      effective_status: 1,
      reconcile: { ...sampleL2Reconcile, agent_id: 1, level: 1, diff: 0 },
    },
    {
      agent_id: 2,
      code: 'AG-20002',
      name: 'Bob L2',
      level: 2,
      parent_agent_id: 1,
      subdomain_prefix: 'bob',
      status: 1,
      effective_status: 1,
      reconcile: sampleL2Reconcile,
    },
  ],
}

const sampleOverviewStats: AgentOverviewStats = {
  agent_wallet_quota: 6000000,
  sub_users_wallet_quota: 2000000,
  active_sub_users: 2,
  total_sub_users: 2,
  direct_sub_agent_count: 1,
  parent_net_funded: 10000000,
  override_settled_profit: 500000,
  pending_override_profit: 150000,
  net_transferred_to_sub_agents: 3000000,
  today_retail_quota: 100000,
  today_profit_quota: 20000,
  month_retail_quota: 1000000,
  month_profit_quota: 200000,
  pending_profit_quota: 350000,
  settled_profit_quota: 600000,
  reconcile: sampleL2Reconcile,
}

describe('3-Level Agent System PR-3 Frontend UI', () => {
  test('AgentConsole shows Sub-Agents tab and level badge for L1, hides Sub-Agents tab for L3, and displays cascaded suspension banner', async () => {
    vi.spyOn(agentApi, 'getAgentOverview').mockResolvedValue(sampleOverviewStats)

    useAuthStore.getState().auth.setUser({
      id: 10,
      username: 'alice_l1',
      role: ROLE.USER,
      agent_info: {
        is_agent: true,
        is_sub_user: false,
        agent_id: 1,
        agent_code: 'AG-10001',
        agent_status: 1,
        effective_status: 1,
        level: 1,
        allow_create_sub_agent: true,
        max_sub_agents: 10,
        subdomain_url: 'https://alice.28.al',
      },
    })

    const qc = createQueryClient()
    const { rerender } = render(
      <QueryClientProvider client={qc}>
        <AgentConsole activeTab='overview' />
      </QueryClientProvider>
    )

    expect(screen.getByText('L1')).toBeVisible()
    expect(screen.getByRole('tab', { name: 'Sub-Agents' })).toBeVisible()
    expect(screen.getByRole('button', { name: 'Open My Site' })).toHaveAttribute(
      'href',
      'https://alice.28.al'
    )
    expect(await screen.findByText('Direct Sub-Agents')).toBeVisible()

    // Switch to L3 agent with cascaded parent suspension (raw status 1, effective status 2)
    useAuthStore.getState().auth.setUser({
      id: 30,
      username: 'carol_l3',
      role: ROLE.USER,
      agent_info: {
        is_agent: true,
        is_sub_user: false,
        agent_id: 3,
        agent_code: 'AG-30003',
        agent_status: 1,
        effective_status: 2,
        level: 3,
        allow_create_sub_agent: false,
        max_sub_agents: 0,
        subdomain_url: 'https://carol.28.al',
      },
    })

    rerender(
      <QueryClientProvider client={qc}>
        <AgentConsole activeTab='overview' />
      </QueryClientProvider>
    )

    expect(screen.getByText('L3')).toBeVisible()
    expect(screen.queryByRole('tab', { name: 'Sub-Agents' })).toBeNull()
    expect(screen.queryByRole('button', { name: 'Open My Site' })).toBeNull()
    expect(
      screen.getByText('Agent Account Suspended (via Parent)')
    ).toBeVisible()
  })

  test('CreateSubAgentDialog clamps max_sub_agents to min(parent, 100), hides for L2, normalizes prefix preview, and rotates idempotency key', async () => {
    const user = userEvent.setup()
    vi.spyOn(agentApi, 'getAgentPricingCatalog').mockResolvedValue({
      default_wholesale_ratio: '0.800000',
      effective_default_wholesale_ratio: '0.800000',
      items: [],
    })
    vi.spyOn(agentApi, 'listAgentUsableGroups').mockResolvedValue(['default'])

    const qc = createQueryClient()
    const { rerender } = render(
      <QueryClientProvider client={qc}>
        <CreateSubAgentDialog
          open
          onOpenChange={() => undefined}
          parentLevel={1}
          parentMaxSubAgents={5}
          rootDomain='28.al'
        />
      </QueryClientProvider>
    )

    // L1 parent with max_sub_agents=5 clamps toggle-ON default to 5 (never 10!)
    const allowSwitch = screen.getByRole('switch', {
      name: 'Allow Creating Sub-Agents',
    })
    expect(allowSwitch).toBeVisible()
    await user.click(allowSwitch)
    const maxInput = screen.getByLabelText('Max Direct Sub-Agents')
    expect(maxInput).toHaveValue(5)
    expect(screen.getByText('Allowed range: 1–5')).toBeVisible()

    // Exceeding parent limit (6 > 5) triggers client-side range validation
    await user.type(screen.getByLabelText('Username'), 'bob_new')
    await user.type(screen.getByLabelText('Password'), 'StrongPass123!')
    await user.type(screen.getByLabelText('Agent Name'), 'Bob New')
    const prefixInput = screen.getByLabelText('Subdomain Prefix')
    await user.click(prefixInput)
    await user.paste('https://Bob-Sub.28.al/login')
    expect(prefixInput).toHaveValue('bob-sub')
    expect(screen.getByText('https://bob-sub.28.al')).toBeVisible()

    await user.clear(maxInput)
    await user.type(maxInput, '6')
    await user.click(screen.getByRole('button', { name: 'Create Sub-Agent' }))
    expect(
      await screen.findByText(
        'Max sub-agents must be an integer between 1 and 5'
      )
    ).toBeVisible()

    // Initial transfer rotates idempotency key on amount change
    const initialInput = screen.getByLabelText(
      'Initial Quota Transfer (USD, Optional)'
    )
    await user.type(initialInput, '5')
    const keyEl1 = screen.getByText(/^subag-init-/)
    const firstKey = keyEl1.textContent
    await user.type(initialInput, '0')
    const keyEl2 = screen.getByText(/^subag-init-/)
    expect(keyEl2.textContent).not.toBe(firstKey)

    // L2 parent creating L3 strictly hides Allow Creating Sub-Agents
    rerender(
      <QueryClientProvider client={qc}>
        <CreateSubAgentDialog
          open
          onOpenChange={() => undefined}
          parentLevel={2}
          parentMaxSubAgents={5}
          rootDomain='28.al'
        />
      </QueryClientProvider>
    )
    expect(
      screen.queryByRole('switch', { name: 'Allow Creating Sub-Agents' })
    ).toBeNull()
  })

  test('EditSubAgentDialog handles PR #9 has_downstream_inversions boolean, sends max_sub_agents=0 when disabled, and confirms cascade', async () => {
    const user = userEvent.setup()
    const toastWarningSpy = vi
      .spyOn(toast, 'warning')
      .mockImplementation(() => '')
    vi.spyOn(agentApi, 'getAgentPricingCatalog').mockResolvedValue({
      default_wholesale_ratio: '0.800000',
      effective_default_wholesale_ratio: '0.800000',
      items: [],
    })
    vi.spyOn(agentApi, 'listAgentUsableGroups').mockResolvedValue(['default'])
    const updateSpy = vi.spyOn(agentApi, 'updateSubAgent').mockResolvedValue({
      ...sampleSubAgentRow,
      status: 2,
      allow_create_sub_agent: 0,
      max_sub_agents: 0,
      has_downstream_inversions: true,
      inversion_warnings: [],
    })

    const qc = createQueryClient()
    render(
      <QueryClientProvider client={qc}>
        <EditSubAgentDialog
          open
          onOpenChange={() => undefined}
          subAgent={sampleSubAgentRow}
          parentLevel={1}
          parentMaxSubAgents={10}
        />
      </QueryClientProvider>
    )

    const prefixField = screen.getByLabelText('Subdomain Prefix')
    expect(prefixField).toHaveValue('bob')
    expect(prefixField).toBeDisabled()
    expect(
      screen.getByText(
        'Subdomain prefix can only be modified by the platform administrator.'
      )
    ).toBeVisible()

    // Base UI Select trigger must show localized "Active", NEVER raw "1"
    const comboboxes = screen.getAllByRole('combobox')
    const statusTrigger = comboboxes.find((cb) =>
      cb.textContent?.includes('Active')
    )
    expect(statusTrigger).toBeDefined()
    if (!statusTrigger) throw new Error('Expected status combobox')
    expect(statusTrigger.textContent?.trim()).not.toBe('1')

    // Toggle Allow Creating Sub-Agents OFF -> payload must send max_sub_agents: 0
    await user.click(
      screen.getByRole('switch', { name: 'Allow Creating Sub-Agents' })
    )

    // Change status to Suspended and click Save -> must open ConfirmDialog cascade warning
    await user.click(statusTrigger)
    await user.click(await screen.findByRole('option', { name: 'Suspended' }))
    await user.click(screen.getByRole('button', { name: 'Save Changes' }))

    expect(
      await screen.findByText('Confirm Suspend Sub-Agent')
    ).toBeVisible()
    expect(updateSpy).not.toHaveBeenCalled()

    await user.click(screen.getByRole('button', { name: 'Suspend Sub-Agent' }))
    await waitFor(() => expect(updateSpy).toHaveBeenCalledTimes(1))
    expect(updateSpy.mock.calls[0]?.[1]).toMatchObject({
      allow_create_sub_agent: 0,
      max_sub_agents: 0,
    })
    expect(toastWarningSpy).toHaveBeenCalledWith(
      'One or more downstream pricing rules hit the cost floor (0% margin) due to the wholesale increase.'
    )
  })

  test('SubAgentQuotaDialog enforces max_recallable_quota cap and rotates idempotency key', async () => {
    const user = userEvent.setup()
    const recallSpy = vi.spyOn(agentApi, 'recallSubAgentQuota')
    const qc = createQueryClient()

    render(
      <QueryClientProvider client={qc}>
        <SubAgentQuotaDialog
          open
          onOpenChange={() => undefined}
          subAgent={sampleSubAgentRow}
          mode='recall'
        />
      </QueryClientProvider>
    )

    expect(
      screen.getByText(
        "Child agent's online self-funding and earned profits cannot be recalled. Maximum recallable quota is capped at net parent transfers."
      )
    ).toBeVisible()

    const amountInput = screen.getByLabelText('Amount')
    const initialKey = screen.getByText(/^subag-recall-/).textContent
    // max_recallable_quota is 4,000,000 ($8). Entering $10 exceeds cap.
    await user.type(amountInput, '10')
    expect(
      screen.getByText('Recall amount exceeds maximum recallable quota')
    ).toBeVisible()
    expect(
      screen.getByRole('button', { name: 'Confirm Recall' })
    ).toBeDisabled()
    expect(screen.getByText(/^subag-recall-/).textContent).not.toBe(initialKey)
    expect(recallSpy).not.toHaveBeenCalled()

    await user.clear(amountInput)
    await user.type(amountInput, '8')
    expect(
      screen.getByRole('button', { name: 'Confirm Recall' })
    ).toBeEnabled()
  })

  test('ReconcilePanel renders Parent Net Funded, LHS-4, RHS-3, Pending Override Profit, and AdminReconcileDrawer renders Whole Tree Balance', async () => {
    const user = userEvent.setup()
    vi.spyOn(agentApi, 'getAdminAgentReconcile').mockResolvedValue({
      reconcile: sampleL2Reconcile,
      recent_ledgers: [],
    })
    const treeSpy = vi
      .spyOn(agentApi, 'getAdminAgentTreeReconcile')
      .mockResolvedValue(sampleTreeReconcile)

    render(<ReconcilePanel report={sampleL2Reconcile} />)
    expect(screen.getAllByText('Parent Net Funded').length).toBeGreaterThan(0)
    expect(
      screen.getAllByText('Override Settled Profit').length
    ).toBeGreaterThan(0)
    expect(
      screen.getAllByText('Net Transferred to Sub-Agents').length
    ).toBeGreaterThan(0)
    expect(screen.getByText('Pending Override Profit')).toBeVisible()

    await user.click(screen.getByRole('button', { name: 'Technical Details' }))
    expect(screen.getAllByText('LHS-4').length).toBeGreaterThan(0)
    expect(screen.getAllByText('RHS-3').length).toBeGreaterThan(0)

    cleanup()

    const qc = createQueryClient()
    render(
      <QueryClientProvider client={qc}>
        <AdminReconcileDrawer
          open
          onOpenChange={() => undefined}
          agent={sampleL1AdminRow}
          canSettle
        />
      </QueryClientProvider>
    )

    const treeTab = await screen.findByRole('tab', {
      name: 'Whole Tree Balance',
    })
    await user.click(treeTab)
    await waitFor(() => expect(treeSpy).toHaveBeenCalledWith(1))
    expect(await screen.findByText('Tree Balanced')).toBeVisible()
    expect(screen.getByText('Per-Node Breakdown (2)')).toBeVisible()
    expect(screen.getByText('AG-20002')).toBeVisible()
  })

  test('AdminAgentsPage hides Fund on L2/L3 rows, shows Level & Parent columns, cascaded status, and localized Level SelectValue', async () => {
    const user = userEvent.setup()
    const listSpy = vi.spyOn(agentApi, 'listAdminAgents').mockResolvedValue({
      page: 1,
      page_size: 20,
      total: 3,
      items: [sampleL1AdminRow, sampleL2AdminRow, sampleL3AdminRow],
    })
    vi.spyOn(agentApi, 'listAdminAgentApplications').mockResolvedValue({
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

    const qc = createQueryClient()
    render(
      <QueryClientProvider client={qc}>
        <AdminAgentsPage />
      </QueryClientProvider>
    )

    expect((await screen.findAllByText('AG-10001')).length).toBeGreaterThanOrEqual(
      2
    )
    expect(screen.getByText('Platform')).toBeVisible()
    expect(screen.getByText('Suspended (via Parent)')).toBeVisible()
    expect(screen.getByText('Sub-Agents: 2')).toBeVisible()

    // L1 row has Fund button; L2 and L3 rows MUST NOT have Fund button
    const rows = screen.getAllByRole('row')
    const l1Row = rows.find((r) => r.textContent?.includes('alice_l1'))
    const l2Row = rows.find((r) => r.textContent?.includes('bob_l2'))
    const l3Row = rows.find((r) => r.textContent?.includes('carol_l3'))
    expect(l1Row).toBeDefined()
    expect(l2Row).toBeDefined()
    expect(l3Row).toBeDefined()
    if (!l1Row || !l2Row || !l3Row) throw new Error('Expected all 3 agent rows')
    expect(within(l1Row).getByRole('button', { name: 'Fund' })).toBeVisible()
    expect(within(l2Row).queryByRole('button', { name: 'Fund' })).toBeNull()
    expect(within(l3Row).queryByRole('button', { name: 'Fund' })).toBeNull()
    expect(within(l2Row).getByRole('button', { name: 'Edit' })).toBeVisible()
    expect(within(l3Row).getByRole('button', { name: 'Edit' })).toBeVisible()

    // Verify ALL combobox triggers show localized labels, NEVER raw "all"
    const comboboxes = screen.getAllByRole('combobox')
    for (const cb of comboboxes) {
      expect(cb.textContent?.trim()).not.toBe('all')
    }
    const levelTrigger = comboboxes.find((cb) =>
      cb.textContent?.includes('All Levels')
    )
    expect(levelTrigger).toBeDefined()
    if (!levelTrigger) throw new Error('Expected level filter combobox')
    await user.click(levelTrigger)
    await user.click(await screen.findByRole('option', { name: 'L2' }))
    await waitFor(() =>
      expect(listSpy).toHaveBeenLastCalledWith(
        expect.objectContaining({ level: 2 })
      )
    )
  })

  test('Admin AgentFormDialog defaults allow_self_online_topup ON, toggles max_sub_agents to 10 on L1, and hides sub-agent fields on L3', async () => {
    const user = userEvent.setup()
    vi.spyOn(agentApi, 'getAdminReservedPrefixes').mockResolvedValue({
      root_domain: '28.al',
      primary_domain: 'new.28.al',
      builtin: ['new'],
      env_configured: [],
      merged: ['new'],
    })
    vi.spyOn(agentApi, 'listPlatformPricingModels').mockResolvedValue([])
    vi.spyOn(agentApi, 'listAdminPlatformGroups').mockResolvedValue(['default'])

    const qc = createQueryClient()
    const { rerender } = render(
      <QueryClientProvider client={qc}>
        <AgentFormDialog open onOpenChange={() => undefined} />
      </QueryClientProvider>
    )

    expect(
      screen.getByRole('switch', { name: 'Allow Agent Online Self-Funding' })
    ).toHaveAttribute('aria-checked', 'true')
    const subAgentsSwitch = screen.getByRole('switch', {
      name: 'Allow Creating Sub-Agents',
    })
    await user.click(subAgentsSwitch)
    expect(screen.getByLabelText('Max Direct Sub-Agents')).toHaveValue(10)

    rerender(
      <QueryClientProvider client={qc}>
        <AgentFormDialog
          open
          onOpenChange={() => undefined}
          agent={sampleL3AdminRow}
        />
      </QueryClientProvider>
    )
    expect(
      screen.queryByRole('switch', { name: 'Allow Creating Sub-Agents' })
    ).toBeNull()
  })

  test('AgentPricingTab displays top alert banner and Cost Floor Active (0% Margin) badge when cost_floor_triggered is true', async () => {
    vi.spyOn(agentApi, 'listAgentPricingTemplates').mockResolvedValue([
      {
        id: 1,
        agent_id: 2,
        name: 'Default',
        description: '',
        default_markup_ratio: '1.2',
        is_default: 1,
        version: 1,
        created_at: 1700000000,
        updated_at: 1700000000,
        bound_sub_users: 1,
        rule_count: 1,
      },
    ])
    vi.spyOn(agentApi, 'getAgentPricingCatalog').mockResolvedValue({
      default_wholesale_ratio: '1.200000',
      effective_default_wholesale_ratio: '1.200000',
      items: [
        {
          model_name: 'gpt-4o',
          quota_type: 0,
          platform_model_price: 0,
          platform_model_ratio: 1.5,
          supports_fixed_price: false,
          wholesale_eff_ratio: '1.200000',
          wholesale_rule_type: 'default_wholesale_ratio',
          cost_floor_triggered: true,
        },
      ],
    })
    vi.spyOn(agentApi, 'getAgentPricingTemplateRules').mockResolvedValue({
      template: {
        id: 1,
        agent_id: 2,
        name: 'Default',
        description: '',
        default_markup_ratio: '1.2',
        is_default: 1,
        version: 1,
        created_at: 1700000000,
        updated_at: 1700000000,
      },
      rules: [],
    })

    const qc = createQueryClient()
    render(
      <QueryClientProvider client={qc}>
        <AgentPricingTab readOnly={false} />
      </QueryClientProvider>
    )

    expect(
      await screen.findByText('Cost Floor Active on 1 model(s) (0% Margin)')
    ).toBeVisible()
    expect(
      await screen.findByText('Cost Floor Active (0% Margin)')
    ).toBeVisible()
  })

  test('AgentProfitsTab shows child_agent_name for override profit (never #0) and Direct Customer for leaf hops', async () => {
    vi.spyOn(agentApi, 'listAgentProfits').mockResolvedValue({
      page: 1,
      page_size: 20,
      total: 2,
      items: [
        {
          id: 11,
          source_event_key: 'evt:1',
          source_log_id: 100,
          source_request_id: 'req-1',
          source_task_id: '',
          agent_id: 1,
          source_agent_id: 2,
          child_agent_id: 2,
          child_agent_name: 'Bob L2',
          child_agent_code: 'AG-20002',
          beneficiary_level: 1,
          consume_source: 'agent_self',
          is_leaf_hop: 0,
          sub_user_id: 0,
          model_name: 'gpt-4o',
          is_async_task: 0,
          upstream_group_ratio: '1.0',
          wholesale_ratio: '0.8',
          retail_ratio: '0.9',
          pricing_snapshot: '',
          retail_quota: 90000,
          wholesale_quota: 80000,
          profit_quota: 10000,
          status: 'settled',
          settle_eligible: 1,
          settle_after: 0,
          settled_at: 1700000100,
          settlement_batch_id: 'b1',
          ledger_id: 5,
          reversed_at: 0,
          reverse_reason: '',
          reverse_ledger_id: 0,
          created_at: 1700000000,
          updated_at: 1700000100,
        },
        {
          id: 12,
          source_event_key: 'evt:2',
          source_log_id: 101,
          source_request_id: 'req-2',
          source_task_id: '',
          agent_id: 1,
          is_leaf_hop: 1,
          sub_user_id: 88,
          model_name: 'claude-3-5-sonnet',
          is_async_task: 0,
          upstream_group_ratio: '1.0',
          wholesale_ratio: '0.8',
          retail_ratio: '1.2',
          pricing_snapshot: '',
          retail_quota: 120000,
          wholesale_quota: 80000,
          profit_quota: 40000,
          status: 'pending',
          settle_eligible: 1,
          settle_after: 0,
          settled_at: 0,
          settlement_batch_id: '',
          ledger_id: 0,
          reversed_at: 0,
          reverse_reason: '',
          reverse_ledger_id: 0,
          created_at: 1700000000,
          updated_at: 1700000000,
        },
      ],
    })

    const qc = createQueryClient()
    render(
      <QueryClientProvider client={qc}>
        <AgentProfitsTab />
      </QueryClientProvider>
    )

    expect(await screen.findByText('Bob L2 (AG-20002)')).toBeVisible()
    expect(screen.getByText('Sub-Agent Override')).toBeVisible()
    expect(screen.getByText('Sub-Agent Self-Use')).toBeVisible()
    expect(screen.getByText('Direct Customer')).toBeVisible()
    expect(screen.getByText('#88')).toBeVisible()
    expect(screen.queryByText('#0')).toBeNull()
  })

  test('AgentLedgerTab renders related agent info, hides parent wallet on parent_fund, and uses localized Select labels', async () => {
    vi.spyOn(agentApi, 'listAgentLedger').mockResolvedValue({
      page: 1,
      page_size: 20,
      total: 1,
      items: [
        {
          id: 50,
          idempotency_key: 'peer:abc12345',
          agent_id: 2,
          related_agent_id: 1,
          related_agent_name: 'Alice L1',
          related_agent_code: 'AG-10001',
          sub_user_id: 0,
          type: 'parent_fund',
          amount: 5000000,
          agent_quota_before: 0,
          agent_quota_after: 5000000,
          sub_quota_before: 0,
          sub_quota_after: 0,
          operator_user_id: 10,
          operator_role: 'agent',
          ref_id: 'parent_agent:1',
          remark: 'Initial transfer on child agent creation',
          created_at: 1700000000,
        },
      ],
    })

    const qc = createQueryClient()
    render(
      <QueryClientProvider client={qc}>
        <AgentLedgerTab />
      </QueryClientProvider>
    )

    expect(await screen.findByText('Parent Agent Fund')).toBeVisible()
    expect(screen.getByText('Alice L1')).toBeVisible()
    expect(screen.getByText('(AG-10001)')).toBeVisible()
    // Counterparty balance column must render "-" for parent_fund (never $0 -> $0)
    expect(screen.queryByText('$0.00 -> $0.00')).toBeNull()
    expect(screen.getByText('-')).toBeVisible()
    // Select trigger must show "All Ledger Types", never raw "all"
    const ledgerComboboxes = screen.getAllByRole('combobox')
    expect(
      ledgerComboboxes.some((cb) =>
        cb.textContent?.includes('All Ledger Types')
      )
    ).toBe(true)
    for (const cb of ledgerComboboxes) {
      expect(cb.textContent?.trim()).not.toBe('all')
    }
  })

  test('AgentOnlineWallet and Wallet hide online payment form when effective_allow_self_online_topup is false', async () => {
    vi.spyOn(libApi, 'getSelf').mockResolvedValue({
      success: true,
      data: {
        id: 20,
        username: 'bob_l2',
        quota: 5000000,
        used_quota: 0,
        request_count: 0,
        aff_quota: 0,
        aff_history_quota: 0,
        aff_count: 0,
        group: 'default',
      },
    } as never)
    vi.spyOn(walletApi, 'getTopupInfo').mockResolvedValue({
      success: true,
      data: {
        enable_online_topup: true,
        enable_stripe_topup: false,
        enable_creem_topup: false,
        enable_waffo_topup: false,
        enable_waffo_pancake_topup: false,
        enable_redemption: false,
        payment_compliance_confirmed: true,
        pay_methods: [{ name: 'Alipay', type: 'alipay', min_topup: 1 }],
        min_topup: 1,
        stripe_min_topup: 1,
        amount_options: [10],
        discount: {},
        topup_link: '',
      },
    })

    const l2NoSelfTopup = {
      is_agent: true,
      is_sub_user: false,
      agent_id: 2,
      agent_code: 'AG-20002',
      agent_status: 1,
      effective_status: 1,
      level: 2,
      allow_self_online_topup: false,
      effective_allow_self_online_topup: false,
      subdomain_url: 'https://bob.28.al',
    }
    useAuthStore.getState().auth.setUser({
      id: 20,
      username: 'bob_l2',
      role: ROLE.USER,
      agent_info: l2NoSelfTopup,
    })

    const qc = createQueryClient()
    const { rerender } = render(
      <QueryClientProvider client={qc}>
        <Wallet />
      </QueryClientProvider>
    )

    expect(
      await screen.findByText(
        'Online self-funding is disabled for your agent account. Please contact your parent agent for quota allocation.'
      )
    ).toBeVisible()
    expect(screen.queryByText('Add Funds')).toBeNull()

    // Direct render of AgentOnlineWallet also hides RechargeFormCard
    rerender(
      <QueryClientProvider client={qc}>
        <AgentOnlineWallet agentInfo={l2NoSelfTopup} />
      </QueryClientProvider>
    )
    expect(
      await screen.findByText(
        'Online self-funding is disabled for your agent account. Please contact your parent agent for quota allocation.'
      )
    ).toBeVisible()
    expect(screen.queryByText('Add Funds')).toBeNull()
  })

  test('AgentSubAgentsTab, SubAgentWholesaleDrawer, and ApplyAgentCard render level badges and localized Select labels', async () => {
    vi.spyOn(agentApi, 'listSubAgents').mockResolvedValue({
      page: 1,
      page_size: 20,
      total: 1,
      items: [sampleSubAgentRow],
    })
    vi.spyOn(agentApi, 'getSubAgentWholesaleRules').mockResolvedValue({
      agent_id: 2,
      default_wholesale_ratio: '0.900000',
      parent_wholesale_ratio: '0.800000',
      rules: [
        {
          id: 1,
          scope: 'wholesale',
          agent_id: 2,
          template_id: 0,
          model_name: 'gpt-4o',
          rule_type: 'ratio',
          rule_value: '0.900000',
          enabled: 1,
          updated_by: 10,
          created_at: 1700000000,
          updated_at: 1700000000,
        },
      ],
    })
    vi.spyOn(agentApi, 'getAgentPricingCatalog').mockResolvedValue({
      default_wholesale_ratio: '0.800000',
      effective_default_wholesale_ratio: '0.800000',
      items: [
        {
          model_name: 'gpt-4o',
          quota_type: 0,
          platform_model_price: 0,
          platform_model_ratio: 1.5,
          supports_fixed_price: false,
          wholesale_eff_ratio: '0.800000',
          wholesale_rule_type: 'default_wholesale_ratio',
        },
      ],
    })

    useAuthStore.getState().auth.setUser({
      id: 10,
      username: 'alice_l1',
      role: ROLE.USER,
      agent_info: {
        is_agent: true,
        is_sub_user: false,
        agent_id: 1,
        agent_code: 'AG-10001',
        agent_status: 1,
        effective_status: 1,
        level: 1,
        allow_create_sub_agent: true,
        max_sub_agents: 10,
        subdomain_prefix: 'alice',
        subdomain_url: 'https://alice.28.al',
      },
    })

    const qc = createQueryClient()
    render(
      <QueryClientProvider client={qc}>
        <AgentSubAgentsTab readOnly={false} directSubAgentCount={1} />
        <SubAgentWholesaleDrawer
          open
          onOpenChange={() => undefined}
          subAgent={sampleSubAgentRow}
          readOnly={false}
        />
        <ApplyAgentCard />
      </QueryClientProvider>
    )

    expect(await screen.findByText('AG-20002')).toBeVisible()
    expect(screen.getByText('Quota: 1 / 10')).toBeVisible()
    expect(screen.getByText('L1')).toBeVisible()
    expect(screen.getByText('L2')).toBeVisible()

    // Ensure zero Base UI Select triggers show raw enum strings
    const comboboxes = await screen.findAllByRole('combobox')
    expect(comboboxes.length).toBeGreaterThanOrEqual(2)
    for (const cb of comboboxes) {
      const txt = cb.textContent?.trim() ?? ''
      expect(['all', '1', '2', '3', 'ratio', 'fixed_price']).not.toContain(txt)
    }
  })

  test('SubAgentWholesaleDrawer handles has_downstream_inversions boolean and disables Save on rulesQuery or catalogQuery error', async () => {
    const user = userEvent.setup()
    vi.spyOn(agentApi, 'getSubAgentWholesaleRules').mockResolvedValueOnce({
      agent_id: 2,
      default_wholesale_ratio: '0.900000',
      parent_wholesale_ratio: '0.800000',
      rules: [],
    })
    vi.spyOn(agentApi, 'getAgentPricingCatalog').mockResolvedValueOnce({
      default_wholesale_ratio: '0.800000',
      effective_default_wholesale_ratio: '0.800000',
      items: [],
    })
    vi.spyOn(agentApi, 'updateSubAgentWholesaleRules').mockResolvedValueOnce({
      agent_id: 2,
      default_wholesale_ratio: '0.950000',
      rules: [],
      has_downstream_inversions: true,
      inversion_warnings: [],
    })

    const qc = createQueryClient()
    render(
      <QueryClientProvider client={qc}>
        <SubAgentWholesaleDrawer
          open
          onOpenChange={() => undefined}
          subAgent={sampleSubAgentRow}
          readOnly={false}
        />
      </QueryClientProvider>
    )

    const saveBtn = await screen.findByRole('button', {
      name: 'Save Wholesale Rules',
    })
    await waitFor(() => expect(saveBtn).toBeEnabled())
    await user.click(saveBtn)
    expect(
      await screen.findByText('Downstream Cost-Floor Warning')
    ).toBeVisible()
    expect(
      screen.getByText(
        'One or more downstream pricing rules hit the cost floor (0% margin) due to the wholesale increase.'
      )
    ).toBeVisible()

    cleanup()

    // rulesQuery.isError disables Save and shows retryable ErrorState
    vi.spyOn(agentApi, 'getSubAgentWholesaleRules').mockRejectedValueOnce(
      new Error('network error')
    )
    vi.spyOn(agentApi, 'getAgentPricingCatalog').mockResolvedValueOnce({
      default_wholesale_ratio: '0.800000',
      effective_default_wholesale_ratio: '0.800000',
      items: [],
    })
    render(
      <QueryClientProvider client={createQueryClient()}>
        <SubAgentWholesaleDrawer
          open
          onOpenChange={() => undefined}
          subAgent={sampleSubAgentRow}
          readOnly={false}
        />
      </QueryClientProvider>
    )
    expect(await screen.findByRole('button', { name: 'Retry' })).toBeVisible()
    expect(
      screen.getByRole('button', { name: 'Save Wholesale Rules' })
    ).toBeDisabled()

    cleanup()

    // catalogQuery.isError also disables Save and shows retryable ErrorState
    vi.spyOn(agentApi, 'getSubAgentWholesaleRules').mockResolvedValueOnce({
      agent_id: 2,
      default_wholesale_ratio: '0.900000',
      parent_wholesale_ratio: '0.800000',
      rules: [],
    })
    vi.spyOn(agentApi, 'getAgentPricingCatalog').mockRejectedValueOnce(
      new Error('catalog down')
    )
    render(
      <QueryClientProvider client={createQueryClient()}>
        <SubAgentWholesaleDrawer
          open
          onOpenChange={() => undefined}
          subAgent={sampleSubAgentRow}
          readOnly={false}
        />
      </QueryClientProvider>
    )
    expect(await screen.findByRole('button', { name: 'Retry' })).toBeVisible()
    expect(
      screen.getByRole('button', { name: 'Save Wholesale Rules' })
    ).toBeDisabled()
  })

  test('CreateSubAgentDialog shows ErrorState and disables submit when pricingCatalog fails to load', async () => {
    vi.spyOn(agentApi, 'getAgentPricingCatalog').mockRejectedValueOnce(
      new Error('catalog failed')
    )
    vi.spyOn(agentApi, 'listAgentUsableGroups').mockResolvedValueOnce([
      'default',
    ])

    render(
      <QueryClientProvider client={createQueryClient()}>
        <CreateSubAgentDialog
          open
          onOpenChange={() => undefined}
          parentLevel={1}
          parentMaxSubAgents={10}
          rootDomain='28.al'
        />
      </QueryClientProvider>
    )

    expect(await screen.findByRole('button', { name: 'Retry' })).toBeVisible()
    expect(
      screen.getByRole('button', { name: 'Create Sub-Agent' })
    ).toBeDisabled()
  })

  test('L2/L3 wallet states prioritize suspended notice over disabled self-topup and emit zero platform admin/operator copy', async () => {
    vi.spyOn(libApi, 'getSelf').mockResolvedValue({
      success: true,
      data: {
        id: 20,
        username: 'bob_l2',
        quota: 5000000,
        used_quota: 0,
        request_count: 0,
        aff_quota: 0,
        aff_history_quota: 0,
        aff_count: 0,
        group: 'default',
      },
    } as never)
    vi.spyOn(walletApi, 'getTopupInfo').mockResolvedValue({
      success: true,
      data: {
        enable_online_topup: false,
        enable_stripe_topup: false,
        enable_creem_topup: false,
        enable_waffo_topup: false,
        enable_waffo_pancake_topup: false,
        enable_redemption: false,
        payment_compliance_confirmed: false,
        pay_methods: [],
        min_topup: 1,
        stripe_min_topup: 1,
        amount_options: [],
        discount: {},
        topup_link: '',
      },
    })

    // 1. Suspended L2 with effective_allow_self_online_topup=false MUST show suspended notice, NOT "disabled"
    const suspendedL2 = {
      is_agent: true,
      is_sub_user: false,
      agent_id: 2,
      agent_code: 'AG-20002',
      agent_status: 2,
      effective_status: 2,
      level: 2,
      allow_self_online_topup: true,
      effective_allow_self_online_topup: false,
      subdomain_url: 'https://bob.28.al',
    }
    const { container, rerender } = render(
      <QueryClientProvider client={createQueryClient()}>
        <AgentContactRechargeCard agentInfo={suspendedL2} />
      </QueryClientProvider>
    )
    expect(
      screen.getByText(
        'Online self-funding is unavailable while your agent account is inactive or suspended. Please contact your parent agent for assistance.'
      )
    ).toBeVisible()
    expect(container.textContent).not.toMatch(/administrator|operator/i)

    // 2. Active L2 with no payment gateways configured -> parent-agent guidance, zero platform operator/admin copy
    const activeL2 = {
      ...suspendedL2,
      agent_status: 1,
      effective_status: 1,
      effective_allow_self_online_topup: true,
    }
    rerender(
      <QueryClientProvider client={createQueryClient()}>
        <AgentOnlineWallet agentInfo={activeL2} />
      </QueryClientProvider>
    )
    expect(
      await screen.findByText(
        'Online top-up is currently unavailable. Please contact your parent agent for quota allocation.'
      )
    ).toBeVisible()
    expect(container.textContent).not.toMatch(/administrator|operator/i)
  })

  test('TreeReconcilePanel renders batch_update_warning alert and SubAgentsTab blocks non-HTTPS subdomain URLs', async () => {
    vi.spyOn(agentApi, 'listSubAgents').mockResolvedValue({
      page: 1,
      page_size: 20,
      total: 1,
      items: [
        {
          ...sampleSubAgentRow,
          subdomain_url: 'http://insecure.28.al',
        },
      ],
    })
    useAuthStore.getState().auth.setUser({
      id: 10,
      username: 'alice_l1',
      role: ROLE.USER,
      agent_info: {
        is_agent: true,
        is_sub_user: false,
        agent_id: 1,
        level: 1,
        allow_create_sub_agent: true,
        max_sub_agents: 10,
        subdomain_url: 'https://alice.28.al',
      },
    })

    render(
      <QueryClientProvider client={createQueryClient()}>
        <TreeReconcilePanel
          report={{ ...sampleTreeReconcile, batch_update_warning: true }}
        />
        <AgentSubAgentsTab readOnly={false} directSubAgentCount={1} />
      </QueryClientProvider>
    )

    expect(screen.getByText('Batch update mode is enabled')).toBeVisible()
    expect(await screen.findByText('http://insecure.28.al')).toBeVisible()
    expect(
      screen.queryByRole('link', { name: /insecure\.28\.al/ })
    ).toBeNull()
  })
})
