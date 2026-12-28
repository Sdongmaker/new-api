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
import type { StatusVariant } from '@/components/status-badge'

export const AGENT_STATUS = {
  ACTIVE: 1,
  SUSPENDED: 2,
  DISABLED: 3,
} as const

export const AGENT_LEVEL = {
  L1: 1,
  L2: 2,
  L3: 3,
} as const

export const AGENT_LEVEL_META: Record<
  number,
  { labelKey: string; variant: StatusVariant }
> = {
  [AGENT_LEVEL.L1]: { labelKey: 'L1', variant: 'info' },
  [AGENT_LEVEL.L2]: { labelKey: 'L2', variant: 'purple' },
  [AGENT_LEVEL.L3]: { labelKey: 'L3', variant: 'teal' },
}

export const AGENT_STATUS_META: Record<
  number,
  { labelKey: string; variant: StatusVariant }
> = {
  [AGENT_STATUS.ACTIVE]: { labelKey: 'Active', variant: 'success' },
  [AGENT_STATUS.SUSPENDED]: { labelKey: 'Suspended', variant: 'warning' },
  [AGENT_STATUS.DISABLED]: { labelKey: 'Disabled', variant: 'danger' },
}

export const SUB_USER_STATUS = {
  ACTIVE: 1,
  DISABLED: 2,
} as const

export const SUB_USER_STATUS_META: Record<
  number,
  { labelKey: string; variant: StatusVariant }
> = {
  [SUB_USER_STATUS.ACTIVE]: { labelKey: 'Active', variant: 'success' },
  [SUB_USER_STATUS.DISABLED]: { labelKey: 'Frozen', variant: 'danger' },
}

export const PROFIT_STATUS_META: Record<
  string,
  { labelKey: string; variant: StatusVariant }
> = {
  pending: { labelKey: 'Pending', variant: 'warning' },
  settled: { labelKey: 'Settled', variant: 'success' },
  reversed: { labelKey: 'Reversed', variant: 'danger' },
}

export const AGENT_APPLICATION_STATUS = {
  PENDING: 'pending',
  APPROVED: 'approved',
  REJECTED: 'rejected',
  WITHDRAWN: 'withdrawn',
} as const

export const AGENT_APPLICATION_STATUS_META: Record<
  string,
  { labelKey: string; variant: StatusVariant }
> = {
  pending: { labelKey: 'Pending Review', variant: 'warning' },
  approved: { labelKey: 'Approved', variant: 'success' },
  rejected: { labelKey: 'Rejected', variant: 'danger' },
  withdrawn: { labelKey: 'Withdrawn', variant: 'neutral' },
}

export const LEDGER_TYPE_META: Record<
  string,
  { labelKey: string; variant: StatusVariant; sign: '+' | '-' | '~' }
> = {
  agent_init_balance: {
    labelKey: 'Initial Balance',
    variant: 'info',
    sign: '+',
  },
  platform_fund: {
    labelKey: 'Platform Fund',
    variant: 'success',
    sign: '+',
  },
  platform_deduct: {
    labelKey: 'Platform Deduct',
    variant: 'danger',
    sign: '-',
  },
  transfer_to_sub: {
    labelKey: 'Transfer to Sub-User',
    variant: 'blue',
    sign: '-',
  },
  recall_from_sub: {
    labelKey: 'Recall from Sub-User',
    variant: 'teal',
    sign: '+',
  },
  register_bonus: {
    labelKey: 'Registration Bonus',
    variant: 'purple',
    sign: '-',
  },
  profit_settle: {
    labelKey: 'Profit Settled',
    variant: 'success',
    sign: '+',
  },
  profit_reversal: {
    labelKey: 'Profit Reversal',
    variant: 'danger',
    sign: '-',
  },
  sub_online_topup: {
    labelKey: 'Customer Online Top-Up',
    variant: 'success',
    sign: '+',
  },
  agent_online_fund: {
    labelKey: 'Agent Online Self-Funding',
    variant: 'success',
    sign: '+',
  },
  transfer_to_sub_agent: {
    labelKey: 'Transfer to Sub-Agent',
    variant: 'blue',
    sign: '-',
  },
  recall_from_sub_agent: {
    labelKey: 'Recall from Sub-Agent',
    variant: 'teal',
    sign: '+',
  },
  parent_fund: {
    labelKey: 'Parent Agent Fund',
    variant: 'success',
    sign: '+',
  },
  parent_recall: {
    labelKey: 'Parent Agent Recall',
    variant: 'warning',
    sign: '-',
  },
}

export const AGENT_CONSOLE_TABS = [
  'overview',
  'sub-users',
  'sub-agents',
  'pricing',
  'ledger',
  'profits',
  'site-config',
  'audit-logs',
] as const

export type AgentConsoleTab = (typeof AGENT_CONSOLE_TABS)[number]

export const AGENT_CONSOLE_TAB_META: Record<
  AgentConsoleTab,
  { labelKey: string }
> = {
  overview: { labelKey: 'Overview & Reconciliation' },
  'sub-users': { labelKey: 'Customers' },
  'sub-agents': { labelKey: 'Sub-Agents' },
  pricing: { labelKey: 'Pricing Templates' },
  ledger: { labelKey: 'Transfer Ledger' },
  profits: { labelKey: 'Profit Details' },
  'site-config': { labelKey: 'Domain & White-Label' },
  'audit-logs': { labelKey: 'Activity Logs' },
}

export const AUDIT_ACTION_LABEL_KEYS: Record<string, string> = {
  'agent.create': 'Create Agent',
  'agent.update': 'Update Agent',
  'agent.fund': 'Fund / Deduct Agent',
  'agent.deduct': 'Deduct Agent',
  'agent_application.submit': 'Submit Application',
  'agent_application.withdraw': 'Withdraw Application',
  'agent_application.abandon_pending_orders': 'Abandon Unpaid Orders',
  'agent_application.approve': 'Approve Application',
  'agent_application.reject': 'Reject Application',
  'domain.update': 'Update Portal & Domain',
  'pricing.wholesale_update': 'Update Wholesale Rules',
  'pricing.template_create': 'Create Pricing Template',
  'pricing.template_update': 'Update Pricing Template',
  'pricing.template_delete': 'Delete Pricing Template',
  'pricing.update': 'Update Retail Prices',
  'pricing.batch_bind': 'Batch Bind Customers',
  'sub_user.create': 'Create Customer',
  'sub_user.update': 'Update Customer Policy',
  'sub_user.reset_password': 'Reset Customer Password',
  'sub_user.transfer': 'Allocate Quota',
  'sub_user.recall': 'Recall Quota',
  'sub_agent.create': 'Create Sub-Agent',
  'sub_agent.update': 'Update Sub-Agent',
  'sub_agent.wholesale_update': 'Update Sub-Agent Wholesale Rules',
  'sub_agent.transfer': 'Allocate Quota to Sub-Agent',
  'sub_agent.recall': 'Recall Quota from Sub-Agent',
  'profit.settle_now': 'Settle Due Profit Now',
}

export const ADMIN_AUDIT_ACTION_KEYS = [
  'agent.create',
  'agent.update',
  'agent.fund',
  'agent.deduct',
  'agent_application.submit',
  'agent_application.withdraw',
  'agent_application.abandon_pending_orders',
  'agent_application.approve',
  'agent_application.reject',
  'pricing.wholesale_update',
  'profit.settle_now',
  'domain.update',
  'pricing.template_create',
  'pricing.template_update',
  'pricing.template_delete',
  'pricing.update',
  'pricing.batch_bind',
  'sub_user.create',
  'sub_user.update',
  'sub_user.reset_password',
  'sub_user.transfer',
  'sub_user.recall',
  'sub_agent.create',
  'sub_agent.update',
  'sub_agent.wholesale_update',
  'sub_agent.transfer',
  'sub_agent.recall',
] as const

export const AGENT_AUDIT_ACTION_KEYS = [
  'sub_user.create',
  'sub_user.update',
  'sub_user.reset_password',
  'sub_user.transfer',
  'sub_user.recall',
  'sub_agent.create',
  'sub_agent.update',
  'sub_agent.wholesale_update',
  'sub_agent.transfer',
  'sub_agent.recall',
  'pricing.template_create',
  'pricing.template_update',
  'pricing.template_delete',
  'pricing.update',
  'pricing.batch_bind',
  'domain.update',
  'agent.update',
  'agent.fund',
  'agent_application.approve',
] as const

export const AUDIT_TARGET_TYPE_LABEL_KEYS: Record<string, string> = {
  agent: 'Agent',
  agent_application: 'Application',
  user: 'User',
  sub_user: 'Customer',
  sub_agent: 'Sub-Agent',
  domain: 'Portal & Domain',
  pricing_template: 'Pricing Template',
  price_rule: 'Price Rule',
}

export const AUDIT_ACTOR_ROLE_LABEL_KEYS: Record<string, string> = {
  root: 'Root Admin',
  admin: 'Admin',
  agent: 'Agent',
  user: 'User',
  system: 'System',
}

export const AGENT_DEFAULT_TAB: AgentConsoleTab = 'overview'

export const AGENT_QUERY_KEYS = {
  all: ['agent'] as const,
  adminList: (params: Record<string, unknown>) =>
    ['agent', 'admin', 'list', params] as const,
  adminDetail: (id: number) => ['agent', 'admin', 'detail', id] as const,
  adminWholesaleRules: (id: number) =>
    ['agent', 'admin', 'wholesale-rules', id] as const,
  adminReconcile: (id: number) => ['agent', 'admin', 'reconcile', id] as const,
  adminTreeReconcile: (id: number) =>
    ['agent', 'admin', 'reconcile-tree', id] as const,
  adminReservedPrefixes: ['agent', 'admin', 'reserved-prefixes'] as const,
  adminAuditLogs: (params: Record<string, unknown>) =>
    ['agent', 'admin', 'audit-logs', params] as const,
  platformPricingModels: ['agent', 'platform', 'pricing-models'] as const,
  adminPlatformGroups: ['agent', 'admin', 'platform-groups'] as const,
  agentUsableGroups: ['agent', 'console', 'usable-groups'] as const,
  overview: ['agent', 'console', 'overview'] as const,
  reconcile: ['agent', 'console', 'reconcile'] as const,
  subUsers: (params: Record<string, unknown>) =>
    ['agent', 'console', 'sub-users', params] as const,
  subUserLogs: (userId: number, params: Record<string, unknown>) =>
    ['agent', 'console', 'sub-user-logs', userId, params] as const,
  subAgents: (params: Record<string, unknown>) =>
    ['agent', 'console', 'sub-agents', params] as const,
  subAgentWholesaleRules: (id: number) =>
    ['agent', 'console', 'sub-agent-wholesale-rules', id] as const,
  subAgentReconcile: (id: number) =>
    ['agent', 'console', 'sub-agent-reconcile', id] as const,
  pricingCatalog: ['agent', 'console', 'pricing-catalog'] as const,
  pricingTemplates: ['agent', 'console', 'pricing-templates'] as const,
  pricingTemplateRules: (templateId: number) =>
    ['agent', 'console', 'pricing-template-rules', templateId] as const,
  ledger: (params: Record<string, unknown>) =>
    ['agent', 'console', 'ledger', params] as const,
  profits: (params: Record<string, unknown>) =>
    ['agent', 'console', 'profits', params] as const,
  siteConfig: ['agent', 'console', 'site-config'] as const,
  auditLogs: (params: Record<string, unknown>) =>
    ['agent', 'console', 'audit-logs', params] as const,
  applicationEligibility: ['agent', 'application', 'eligibility'] as const,
  myApplications: ['agent', 'application', 'mine'] as const,
  adminApplications: (params: Record<string, unknown>) =>
    ['agent', 'admin', 'applications', params] as const,
  adminApplicationsPendingCount: [
    'agent',
    'admin',
    'applications',
    'pending-count',
  ] as const,
} as const
