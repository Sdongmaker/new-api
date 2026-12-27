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
import { createFileRoute, redirect } from '@tanstack/react-router'

import { AgentConsole } from '@/features/agent/console'
import {
  AGENT_CONSOLE_TABS,
  AGENT_DEFAULT_TAB,
  type AgentConsoleTab,
} from '@/features/agent/constants'

export const Route = createFileRoute('/_authenticated/agent/$tab')({
  beforeLoad: ({ params }) => {
    const validTabs = AGENT_CONSOLE_TABS as readonly string[]
    if (!validTabs.includes(params.tab)) {
      throw redirect({
        to: '/agent/$tab',
        params: { tab: AGENT_DEFAULT_TAB },
      })
    }
  },
  component: AgentTabRoute,
})

function AgentTabRoute() {
  const { tab } = Route.useParams()
  return <AgentConsole activeTab={tab as AgentConsoleTab} />
}
