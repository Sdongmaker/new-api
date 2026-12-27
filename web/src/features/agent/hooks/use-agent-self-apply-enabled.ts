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
import { QueryClient, QueryClientContext, useQuery } from '@tanstack/react-query'
import { useContext } from 'react'

import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'
import { useSystemConfigStore } from '@/stores/system-config-store'

import { getAgentApplicationEligibility } from '../api'
import { AGENT_QUERY_KEYS } from '../constants'

// Fallback client used only if a component/hook is tested outside QueryClientProvider;
// `enabled` stays false in that case so no request is ever issued.
const noopQueryClient = new QueryClient({
  defaultOptions: { queries: { enabled: false, retry: false } },
})

/**
 * Returns true when the current user is a direct regular user on the primary site
 * AND the server has agent self-application enabled.
 * Shares the same React Query cache entry as `ApplyAgentCard`.
 */
export function useAgentSelfApplyEnabled(): boolean {
  const queryClient = useContext(QueryClientContext)
  const user = useAuthStore((s) => s.auth.user)
  const agentSite = useSystemConfigStore((s) => s.config.agentSite)
  const systemConfigLoading = useSystemConfigStore((s) => s.loading)

  const isCandidate =
    Boolean(queryClient) &&
    !systemConfigLoading &&
    !agentSite &&
    user?.role === ROLE.USER &&
    !user?.agent_info?.is_agent &&
    !user?.agent_info?.is_sub_user

  const query = useQuery(
    {
      queryKey: AGENT_QUERY_KEYS.applicationEligibility,
      queryFn: getAgentApplicationEligibility,
      enabled: isCandidate,
      staleTime: 5 * 60 * 1000,
      retry: false,
      meta: { errorToast: false },
    },
    queryClient ?? noopQueryClient
  )

  return isCandidate && Boolean(query.data?.enabled)
}
