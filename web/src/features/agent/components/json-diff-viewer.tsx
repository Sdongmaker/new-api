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
import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import { CopyButton } from '@/components/copy-button'

function formatJsonBlock(raw?: string | null): string {
  if (!raw || !raw.trim()) return ''
  try {
    return JSON.stringify(JSON.parse(raw), null, 2)
  } catch {
    return raw
  }
}

interface JsonDiffViewerProps {
  beforeJson?: string | null
  afterJson?: string | null
}

export function JsonDiffViewer(props: JsonDiffViewerProps) {
  const { t } = useTranslation()
  const beforeFormatted = useMemo(
    () => formatJsonBlock(props.beforeJson),
    [props.beforeJson]
  )
  const afterFormatted = useMemo(
    () => formatJsonBlock(props.afterJson),
    [props.afterJson]
  )

  if (!beforeFormatted && !afterFormatted) {
    return (
      <p className='text-muted-foreground text-sm'>
        {t('No snapshot payload recorded.')}
      </p>
    )
  }

  return (
    <div className='grid gap-4 md:grid-cols-2'>
      <div className='min-w-0 space-y-1.5'>
        <div className='flex items-center justify-between'>
          <span className='text-muted-foreground text-xs font-medium uppercase'>
            {t('Before')}
          </span>
          {beforeFormatted && (
            <CopyButton
              value={beforeFormatted}
              size='sm'
              tooltip={t('Copy JSON')}
            />
          )}
        </div>
        <pre className='bg-muted/50 max-h-80 overflow-auto rounded-lg border p-3 font-mono text-xs leading-relaxed whitespace-pre-wrap break-all'>
          {beforeFormatted || '-'}
        </pre>
      </div>
      <div className='min-w-0 space-y-1.5'>
        <div className='flex items-center justify-between'>
          <span className='text-muted-foreground text-xs font-medium uppercase'>
            {t('After')}
          </span>
          {afterFormatted && (
            <CopyButton
              value={afterFormatted}
              size='sm'
              tooltip={t('Copy JSON')}
            />
          )}
        </div>
        <pre className='bg-muted/50 max-h-80 overflow-auto rounded-lg border p-3 font-mono text-xs leading-relaxed whitespace-pre-wrap break-all'>
          {afterFormatted || '-'}
        </pre>
      </div>
    </div>
  )
}
