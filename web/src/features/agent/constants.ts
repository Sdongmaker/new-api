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
}

export const AGENT_CONSOLE_TABS = [
  'overview',
  'sub-users',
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
  pricing: { labelKey: 'Pricing Templates' },
  ledger: { labelKey: 'Transfer Ledger' },
  profits: { labelKey: 'Profit Details' },
  'site-config': { labelKey: 'Domain & White-Label' },
  'audit-logs': { labelKey: 'Audit Logs' },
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
