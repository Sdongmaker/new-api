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
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import { Textarea } from '@/components/ui/textarea'
import { handleServerError } from '@/lib/handle-server-error'

import { rejectAdminAgentApplication } from '../api'
import { AGENT_QUERY_KEYS } from '../constants'
import type { AgentApplicationRow } from '../types'

interface RejectApplicationDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  application: AgentApplicationRow | null
}

export function RejectApplicationDialog(props: RejectApplicationDialogProps) {
  if (!props.open || !props.application) return null
  return (
    <RejectApplicationDialogContent
      key={`reject-app-${props.application.id}`}
      open={props.open}
      onOpenChange={props.onOpenChange}
      application={props.application}
    />
  )
}

function RejectApplicationDialogContent(props: {
  open: boolean
  onOpenChange: (open: boolean) => void
  application: AgentApplicationRow
}) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const [reviewRemark, setReviewRemark] = useState('')

  const rejectMutation = useMutation({
    mutationFn: () =>
      rejectAdminAgentApplication(props.application.id, reviewRemark.trim()),
    meta: { errorToast: false },
    onSuccess: () => {
      toast.success(t('Agent application rejected'))
      void queryClient.invalidateQueries({ queryKey: AGENT_QUERY_KEYS.all })
      props.onOpenChange(false)
    },
    onError: (err) => {
      handleServerError(err, t('Failed to reject application'))
    },
  })

  return (
    <Dialog
      open={props.open}
      onOpenChange={props.onOpenChange}
      title={t('Reject Agent Application')}
      description={t(
        'Reject the application from @{{username}} ({{name}}). The applicant will see your reason.',
        {
          username:
            props.application.username || `#${props.application.user_id}`,
          name: props.application.desired_name,
        }
      )}
      contentClassName='sm:max-w-md'
      bodyClassName='space-y-3'
      footer={
        <>
          <Button
            type='button'
            variant='outline'
            onClick={() => props.onOpenChange(false)}
            disabled={rejectMutation.isPending}
          >
            {t('Cancel')}
          </Button>
          <Button
            type='button'
            variant='destructive'
            onClick={() => rejectMutation.mutate()}
            disabled={rejectMutation.isPending}
          >
            {rejectMutation.isPending
              ? t('Rejecting...')
              : t('Confirm Reject')}
          </Button>
        </>
      }
    >
      <div className='space-y-1.5'>
        <Label htmlFor='reject-app-remark'>{t('Rejection Reason')}</Label>
        <Textarea
          id='reject-app-remark'
          rows={3}
          maxLength={255}
          disabled={rejectMutation.isPending}
          value={reviewRemark}
          onChange={(e) => setReviewRemark(e.target.value)}
          placeholder={t('Explain why this application was rejected (optional)')}
        />
      </div>
    </Dialog>
  )
}
