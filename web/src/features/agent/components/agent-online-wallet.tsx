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
import { useQuery } from '@tanstack/react-query'
import { Link } from '@tanstack/react-router'
import { Info, Receipt, WalletCards } from 'lucide-react'
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { ErrorState } from '@/components/error-state'
import { SectionPageLayout } from '@/components/layout'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { TitledCard } from '@/components/ui/titled-card'
import { BillingHistoryDialog } from '@/features/wallet/components/dialogs/billing-history-dialog'
import { PaymentConfirmDialog } from '@/features/wallet/components/dialogs/payment-confirm-dialog'
import { RechargeFormCard } from '@/features/wallet/components/recharge-form-card'
import { WalletStatsCard } from '@/features/wallet/components/wallet-stats-card'
import { DEFAULT_DISCOUNT_RATE, PAYMENT_TYPES } from '@/features/wallet/constants'
import {
  usePayment,
  useTopupInfo,
  useWaffoPancakePayment,
  useWaffoPayment,
} from '@/features/wallet/hooks'
import {
  dispatchSelectedPayment,
  getDefaultPaymentType,
  getMinTopupAmount,
} from '@/features/wallet/lib'
import type {
  PaymentMethod,
  PresetAmount,
  UserWalletData,
  WaffoPayMethod,
} from '@/features/wallet/types'
import { useStatus } from '@/hooks/use-status'
import { useSystemConfig } from '@/hooks/use-system-config'
import { getSelf } from '@/lib/api'
import { parseHeaderNavModulesFromStatus } from '@/lib/nav-modules'
import { requireServerSuccess } from '@/lib/server-error-message'

import { AGENT_STATUS } from '../constants'
import { resolveWalletPayableCurrencySymbol } from '../lib/helpers'
import type { SelfAgentInfo } from '../types'
import { AgentContactRechargeCard } from './agent-contact-recharge-card'

interface AgentOnlineWalletProps {
  agentInfo: SelfAgentInfo
  initialShowHistory?: boolean
}

const noopStringChange = () => undefined
const noopRedeem = () => undefined

export function AgentOnlineWallet(props: AgentOnlineWalletProps) {
  const { t } = useTranslation()
  const [customAmount, setCustomAmount] = useState<number | null>(null)
  const [selectedPreset, setSelectedPreset] = useState<number | null>(null)
  const [selectedPaymentMethod, setSelectedPaymentMethod] =
    useState<PaymentMethod>()
  const [selectedWaffoMethodIndex, setSelectedWaffoMethodIndex] = useState<
    number | null
  >(null)
  const [paymentLoading, setPaymentLoading] = useState<string | null>(null)
  const [confirmDialogOpen, setConfirmDialogOpen] = useState(false)
  const [billingDialogOpen, setBillingDialogOpen] = useState(() =>
    Boolean(props.initialShowHistory)
  )

  const { status } = useStatus()
  const { currency } = useSystemConfig()
  const { topupInfo, presetAmounts, loading: topupLoading } = useTopupInfo()

  const selfQuery = useQuery({
    queryKey: ['wallet', 'agent-online-self'],
    queryFn: async () => {
      const response = await getSelf()
      const checked = requireServerSuccess(response)
      return (checked?.data as UserWalletData | undefined) ?? null
    },
  })

  const effectiveUsdExchangeRate = useMemo(() => {
    return currency?.quotaDisplayType === 'USD'
      ? 1
      : currency?.usdExchangeRate || 1
  }, [currency?.quotaDisplayType, currency?.usdExchangeRate])

  const {
    amount: paymentAmount,
    calculating,
    processing,
    calculatePaymentAmount,
    processPayment,
  } = usePayment()
  const { processing: waffoProcessing, processWaffoPayment } = useWaffoPayment()
  const { processing: pancakeProcessing, processWaffoPancakePayment } =
    useWaffoPancakePayment()

  const hasConfigurableTopup = Boolean(
    topupInfo?.enable_online_topup ||
      topupInfo?.enable_stripe_topup ||
      topupInfo?.enable_waffo_topup ||
      topupInfo?.enable_waffo_pancake_topup
  )
  const hasStandardMethods =
    Array.isArray(topupInfo?.pay_methods) && topupInfo.pay_methods.length > 0
  const hasWaffoMethods = Boolean(
    topupInfo?.enable_waffo_topup &&
      Array.isArray(topupInfo?.waffo_pay_methods) &&
      topupInfo.waffo_pay_methods.length > 0
  )
  const onlineTopupAvailable =
    topupLoading ||
    (hasConfigurableTopup && (hasStandardMethods || hasWaffoMethods))

  const defaultMinTopup = topupInfo ? getMinTopupAmount(topupInfo) : 0
  const topupAmount = customAmount ?? defaultMinTopup

  useEffect(() => {
    if (props.initialShowHistory) {
      window.history.replaceState({}, '', window.location.pathname)
    }
  }, [props.initialShowHistory])

  const initialCalcDoneRef = useRef(false)
  useEffect(() => {
    if (
      topupInfo &&
      onlineTopupAvailable &&
      !topupLoading &&
      !initialCalcDoneRef.current
    ) {
      initialCalcDoneRef.current = true
      const minTopup = getMinTopupAmount(topupInfo)
      const defaultPaymentType = getDefaultPaymentType(topupInfo)
      void calculatePaymentAmount(minTopup, defaultPaymentType)
    }
  }, [topupInfo, topupLoading, onlineTopupAvailable, calculatePaymentAmount])

  const getCurrentPaymentType = useCallback(() => {
    return selectedPaymentMethod?.type || getDefaultPaymentType(topupInfo)
  }, [selectedPaymentMethod, topupInfo])

  const handleSelectPreset = (preset: PresetAmount) => {
    setCustomAmount(preset.value)
    setSelectedPreset(preset.value)
    void calculatePaymentAmount(preset.value, getCurrentPaymentType())
  }

  const handleTopupAmountChange = (amount: number) => {
    setCustomAmount(amount)
    setSelectedPreset(null)
    void calculatePaymentAmount(amount, getCurrentPaymentType())
  }

  const handlePaymentMethodSelect = async (method: PaymentMethod) => {
    setSelectedPaymentMethod(method)
    setSelectedWaffoMethodIndex(null)
    setPaymentLoading(method.type)

    try {
      const minTopup = getMinTopupAmount(topupInfo)
      if (topupAmount < minTopup) {
        return
      }
      await calculatePaymentAmount(topupAmount, method.type)
      setConfirmDialogOpen(true)
    } finally {
      setPaymentLoading(null)
    }
  }

  const handlePaymentConfirm = async () => {
    if (!selectedPaymentMethod) return

    const success = await dispatchSelectedPayment(
      selectedPaymentMethod,
      topupAmount,
      selectedWaffoMethodIndex,
      {
        regular: processPayment,
        waffo: processWaffoPayment,
        waffoPancake: processWaffoPancakePayment,
      }
    )

    if (success) {
      setConfirmDialogOpen(false)
      await selfQuery.refetch()
    }
  }

  const handleWaffoMethodSelect = async (
    method: WaffoPayMethod,
    index: number
  ) => {
    const loadingKey = `waffo-${index}`
    setSelectedPaymentMethod({
      name: method.name,
      type: PAYMENT_TYPES.WAFFO,
      icon: method.icon,
    })
    setSelectedWaffoMethodIndex(index)
    setPaymentLoading(loadingKey)

    try {
      await calculatePaymentAmount(topupAmount, PAYMENT_TYPES.WAFFO)
      setConfirmDialogOpen(true)
    } finally {
      setPaymentLoading(null)
    }
  }

  const isAgent = props.agentInfo.is_agent
  const isSubLevelAgent = isAgent && (props.agentInfo.level ?? 1) > 1
  const effectiveStatus =
    props.agentInfo.effective_status ??
    props.agentInfo.agent_status ??
    AGENT_STATUS.ACTIVE
  const isAgentRestricted =
    isAgent &&
    (effectiveStatus !== AGENT_STATUS.ACTIVE ||
      props.agentInfo.effective_allow_self_online_topup === false ||
      props.agentInfo.allow_self_online_topup === false)
  let agentOnlineNotice = t(
    'Online self-funding credits your agent wallet directly at the platform base rate (identical to administrator funding). Wholesale profit margins settle automatically into your wallet as customers consume API quota.'
  )
  if (isSubLevelAgent) {
    agentOnlineNotice = t(
      'Online self-funding credits your agent wallet directly at your current wholesale rate. Profit margins from your customers and sub-agents settle automatically into your wallet.'
    )
  }
  let unavailableTopupMessage = t(
    'Online top-up is currently unavailable. Please use the agent contact information below to recharge.'
  )
  if (isSubLevelAgent) {
    unavailableTopupMessage = t(
      'Online top-up is currently unavailable. Please contact your parent agent for quota allocation.'
    )
  } else if (isAgent) {
    unavailableTopupMessage = t(
      'Online top-up is currently unavailable. Please contact the platform operator to fund your agent wallet.'
    )
  }
  const headerNav = parseHeaderNavModulesFromStatus(
    status as Record<string, unknown> | null
  )
  const showPricingLink = headerNav.pricing.enabled
  const activePaymentType =
    selectedPaymentMethod?.type ??
    (topupInfo ? getDefaultPaymentType(topupInfo) : undefined)
  const formPayableCurrencySymbol = resolveWalletPayableCurrencySymbol({
    paymentMethodType: activePaymentType,
    enableOnlineTopup: topupInfo?.enable_online_topup,
    enableStripeTopup: topupInfo?.enable_stripe_topup,
    enableWaffoTopup: topupInfo?.enable_waffo_topup,
    enableWaffoPancakeTopup: topupInfo?.enable_waffo_pancake_topup,
  })
  const confirmPayableCurrencySymbol = resolveWalletPayableCurrencySymbol({
    paymentMethodType: selectedPaymentMethod?.type,
    enableOnlineTopup: topupInfo?.enable_online_topup,
    enableStripeTopup: topupInfo?.enable_stripe_topup,
    enableWaffoTopup: topupInfo?.enable_waffo_topup,
    enableWaffoPancakeTopup: topupInfo?.enable_waffo_pancake_topup,
  })

  return (
    <>
      <SectionPageLayout>
        <SectionPageLayout.Title>{t('Wallet')}</SectionPageLayout.Title>
        <SectionPageLayout.Content>
          <div className='mx-auto flex w-full max-w-7xl flex-col gap-4 sm:gap-5'>
            {selfQuery.isError ? (
              <ErrorState onRetry={() => void selfQuery.refetch()} />
            ) : (
              <WalletStatsCard
                user={selfQuery.data ?? null}
                loading={selfQuery.isLoading}
              />
            )}

            {isAgentRestricted ? (
              <AgentContactRechargeCard agentInfo={props.agentInfo} />
            ) : (
              <>
                <Alert>
                  <Info className='size-4' aria-hidden='true' />
                  <AlertTitle>
                    {isAgent
                      ? t('Agent Online Self-Funding')
                      : t('Online Top-Up Notice')}
                  </AlertTitle>
                  <AlertDescription className='flex flex-wrap items-center gap-x-2 gap-y-1'>
                    {isAgent ? (
                      <span>{agentOnlineNotice}</span>
                    ) : (
                      <>
                        <span>
                          {t(
                            'Online top-up credits your wallet balance at 1:1 with no group or tiered discount. API usage is billed according to this site model pricing.'
                          )}
                        </span>
                        {showPricingLink && (
                          <Link
                            to='/pricing'
                            className='text-foreground font-medium underline underline-offset-4'
                          >
                            {t('View Model Pricing')}
                          </Link>
                        )}
                      </>
                    )}
                  </AlertDescription>
                </Alert>

                <div id='wallet-add-funds' className='scroll-mt-4'>
                  {onlineTopupAvailable ? (
                    <RechargeFormCard
                      topupInfo={topupInfo}
                      presetAmounts={presetAmounts}
                      selectedPreset={selectedPreset}
                      onSelectPreset={handleSelectPreset}
                      topupAmount={topupAmount}
                      onTopupAmountChange={handleTopupAmountChange}
                      paymentAmount={paymentAmount}
                      calculating={calculating}
                      onPaymentMethodSelect={handlePaymentMethodSelect}
                      paymentLoading={paymentLoading}
                      redemptionCode=''
                      onRedemptionCodeChange={noopStringChange}
                      onRedeem={noopRedeem}
                      redeeming={false}
                      hideRedemption
                      loading={topupLoading}
                      priceRatio={(status?.price as number) || 1}
                      usdExchangeRate={effectiveUsdExchangeRate}
                      onOpenBilling={() => setBillingDialogOpen(true)}
                      enableCreemTopup={false}
                      enableWaffoTopup={topupInfo?.enable_waffo_topup}
                      waffoPayMethods={topupInfo?.waffo_pay_methods}
                      waffoMinTopup={topupInfo?.waffo_min_topup}
                      onWaffoMethodSelect={handleWaffoMethodSelect}
                      enableWaffoPancakeTopup={
                        topupInfo?.enable_waffo_pancake_topup
                      }
                      payableCurrencySymbol={formPayableCurrencySymbol}
                    />
                  ) : (
                    <TitledCard
                      title={t('Add Funds')}
                      description={t('Choose an amount and payment method')}
                      icon={<WalletCards className='h-4 w-4' />}
                      iconTone='success'
                      disableHoverEffect
                      action={
                        <Button
                          variant='outline'
                          size='sm'
                          onClick={() => setBillingDialogOpen(true)}
                          className='w-full gap-2 sm:w-auto'
                        >
                          <Receipt className='h-4 w-4' />
                          {t('Order History')}
                        </Button>
                      }
                    >
                      <Alert>
                        <AlertDescription>
                          {unavailableTopupMessage}
                        </AlertDescription>
                      </Alert>
                    </TitledCard>
                  )}
                </div>

                {props.agentInfo.is_sub_user && (
                  <AgentContactRechargeCard
                    agentInfo={props.agentInfo}
                    onlineTopUpEnabled={onlineTopupAvailable}
                  />
                )}
              </>
            )}
          </div>
        </SectionPageLayout.Content>
      </SectionPageLayout>

      <PaymentConfirmDialog
        open={confirmDialogOpen}
        onOpenChange={setConfirmDialogOpen}
        onConfirm={handlePaymentConfirm}
        topupAmount={topupAmount}
        paymentAmount={paymentAmount}
        paymentMethod={selectedPaymentMethod}
        calculating={calculating}
        processing={processing || waffoProcessing || pancakeProcessing}
        discountRate={DEFAULT_DISCOUNT_RATE}
        usdExchangeRate={effectiveUsdExchangeRate}
        payableCurrencySymbol={confirmPayableCurrencySymbol}
      />

      <BillingHistoryDialog
        open={billingDialogOpen}
        onOpenChange={setBillingDialogOpen}
      />
    </>
  )
}
