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
import type { AgentPortalScenario, AgentSiteInfo } from '../types'

export interface OverviewRequestGuide {
  endpoint: string
  model: string
  scenario: AgentPortalScenario
}

function normalizeBaseOrigin(sourceUrl: string | undefined, origin: string): string {
  const raw = sourceUrl?.trim() || origin.trim()
  if (!raw) return ''
  const withoutSlash = raw.replace(/\/+$/, '')
  return withoutSlash
    .replace(/\/v1\/chat\/completions$/i, '')
    .replace(/\/v1\/images\/generations$/i, '')
    .replace(/\/v1$/i, '')
}

export function resolveOverviewRequestGuide(args: {
  agentSite?: AgentSiteInfo
  apiInfoUrl?: string
  availableModels?: readonly string[]
  origin: string
}): OverviewRequestGuide {
  const baseOrigin = normalizeBaseOrigin(args.apiInfoUrl, args.origin)

  if (!args.agentSite) {
    return {
      endpoint: `${baseOrigin}/v1/chat/completions`,
      model: args.availableModels?.[0] ?? 'gpt-4o-mini',
      scenario: 'chat',
    }
  }

  const apiGuide = args.agentSite.portal_config?.api_guide
  const scenario: AgentPortalScenario = apiGuide?.preferred_scenario ?? 'general'
  const recommendedModel = apiGuide?.recommended_model?.trim()
  const fallbackModel =
    args.availableModels?.[0] ??
    (scenario === 'image' ? 'gpt-image-1' : 'your-model')
  const model = recommendedModel || fallbackModel

  if (scenario === 'image') {
    return {
      endpoint: `${baseOrigin}/v1/images/generations`,
      model,
      scenario,
    }
  }

  return {
    endpoint: `${baseOrigin}/v1/chat/completions`,
    model,
    scenario,
  }
}

function escapePosixSingleQuoted(value: string): string {
  return value.replaceAll("'", "'\\''")
}

function escapeJsSingleQuoted(value: string): string {
  return value
    .replaceAll('\\', '\\\\')
    .replaceAll("'", "\\'")
    .replaceAll('\n', '\\n')
    .replaceAll('\r', '\\r')
}

export function buildOverviewCurlCommand(args: {
  endpoint: string
  apiKey: string
  model: string
  scenario?: AgentPortalScenario
}): string {
  const safeEndpoint = `'${escapePosixSingleQuoted(args.endpoint)}'`
  const safeAuthHeader = `'Authorization: Bearer ${escapePosixSingleQuoted(args.apiKey)}'`
  const payload =
    args.scenario === 'image'
      ? {
          model: args.model,
          prompt: 'A serene minimalist studio desk in morning light',
          size: '1024x1024',
        }
      : {
          model: args.model,
          messages: [{ role: 'user', content: 'Say hello in one sentence.' }],
        }
  const safeBody = `'${escapePosixSingleQuoted(JSON.stringify(payload))}'`

  return [
    `curl ${safeEndpoint} \\`,
    '  -H "Content-Type: application/json" \\',
    `  -H ${safeAuthHeader} \\`,
    `  -d ${safeBody}`,
  ].join('\n')
}

export function buildSetupGuideBackdropCode(
  defaultPattern: string,
  agentSite?: AgentSiteInfo,
  fallbackModel?: string
): string {
  if (!agentSite) {
    return defaultPattern
  }

  const apiGuide = agentSite.portal_config?.api_guide
  const scenario = apiGuide?.preferred_scenario ?? 'general'
  const model =
    apiGuide?.recommended_model?.trim() || fallbackModel || 'your-model'
  const safeModel = escapeJsSingleQuoted(model)

  if (scenario === 'image') {
    return [
      'const image = await client.images.generate({',
      `  model: '${safeModel}',`,
      "  prompt: 'Minimalist studio lighting',",
      '})',
      '',
      'if (image.data?.[0]?.url) {',
      '  console.log(image.data[0].url)',
      '}',
    ].join('\n')
  }

  return [
    'const request = await client.chat.completions.create({',
    `  model: '${safeModel}',`,
    "  messages: [{ role: 'user', content: 'Hello!' }],",
    '})',
    '',
    'if (request.choices?.[0]?.message) {',
    '  console.log(request.choices[0].message)',
    '}',
  ].join('\n')
}
