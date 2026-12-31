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
import { useState, useCallback, useEffect, useRef } from 'react'
import i18next from 'i18next'
import { toast } from 'sonner'
import {
  requestWechatPayPayment,
  syncWechatPayPayment,
  isApiSuccess,
} from '../api'

const SYNC_INTERVAL_MS = 5000
const SYNC_MAX_ATTEMPTS = 120

function isMobileDevice(): boolean {
  if (typeof navigator === 'undefined') {
    return false
  }
  return /Android|webOS|iPhone|iPad|iPod|BlackBerry|IEMobile|Opera Mini/i.test(
    navigator.userAgent
  )
}

function getErrorMessage(message: string | undefined, data: unknown): string {
  if (typeof data === 'string' && data.trim()) {
    return data
  }
  return message || i18next.t('Payment request failed')
}

function isPaidSyncData(data: unknown): boolean {
  return (
    !!data &&
    typeof data === 'object' &&
    'paid' in data &&
    (data as { paid?: boolean }).paid === true
  )
}

export function useWechatPayPayment(options?: {
  onPaid?: () => void | Promise<void>
}) {
  const [processing, setProcessing] = useState(false)
  const [qrPayload, setQrPayload] = useState<string | null>(null)
  const [pendingTradeNo, setPendingTradeNo] = useState<string | null>(null)
  const onPaidRef = useRef(options?.onPaid)
  onPaidRef.current = options?.onPaid

  const stopPolling = useCallback(() => {
    setPendingTradeNo(null)
  }, [])

  const closeQrDialog = useCallback(() => {
    setQrPayload(null)
    stopPolling()
  }, [stopPolling])

  const trySyncOnce = useCallback(async (tradeNo: string): Promise<boolean> => {
    try {
      const response = await syncWechatPayPayment(tradeNo)
      if (!isApiSuccess(response)) {
        return false
      }
      return isPaidSyncData(response.data)
    } catch {
      return false
    }
  }, [])

  useEffect(() => {
    if (!pendingTradeNo) {
      return
    }

    let cancelled = false
    let attempts = 0

    const tick = async () => {
      if (cancelled) return
      attempts += 1
      const paid = await trySyncOnce(pendingTradeNo)
      if (cancelled) return
      if (paid) {
        toast.success(i18next.t('Payment successful'))
        setQrPayload(null)
        setPendingTradeNo(null)
        await onPaidRef.current?.()
        return
      }
      if (attempts >= SYNC_MAX_ATTEMPTS) {
        setPendingTradeNo(null)
      }
    }

    void tick()
    const timer = window.setInterval(() => {
      void tick()
    }, SYNC_INTERVAL_MS)

    return () => {
      cancelled = true
      window.clearInterval(timer)
    }
  }, [pendingTradeNo, trySyncOnce])

  const syncTradeNo = useCallback(
    async (tradeNo: string) => {
      const paid = await trySyncOnce(tradeNo)
      if (paid) {
        toast.success(i18next.t('Payment successful'))
        await onPaidRef.current?.()
        return true
      }
      setPendingTradeNo(tradeNo)
      return false
    },
    [trySyncOnce]
  )

  const processWechatPayPayment = useCallback(async (topupAmount: number) => {
    setProcessing(true)

    try {
      const mobile = isMobileDevice()
      const response = await requestWechatPayPayment({
        amount: Math.floor(topupAmount),
        client: mobile ? 'mobile' : 'desktop',
      })

      if (!isApiSuccess(response)) {
        toast.error(getErrorMessage(response.message, response.data))
        return false
      }

      const data = response.data
      if (!data || typeof data !== 'object') {
        toast.error(i18next.t('Payment request failed'))
        return false
      }

      const codeUrl =
        'code_url' in data && typeof data.code_url === 'string'
          ? data.code_url
          : ''
      const h5Url =
        'h5_url' in data && typeof data.h5_url === 'string' ? data.h5_url : ''
      const tradeNo =
        'trade_no' in data && typeof data.trade_no === 'string'
          ? data.trade_no
          : ''

      if (tradeNo) {
        setPendingTradeNo(tradeNo)
      }

      if (mobile && h5Url) {
        window.location.href = h5Url
        toast.success(i18next.t('Redirecting to payment page...'))
        return true
      }

      if (codeUrl) {
        setQrPayload(codeUrl)
        return true
      }

      toast.error(i18next.t('Payment request failed'))
      return false
    } catch {
      toast.error(i18next.t('Payment request failed'))
      return false
    } finally {
      setProcessing(false)
    }
  }, [])

  return {
    processing,
    processWechatPayPayment,
    qrPayload,
    closeQrDialog,
    syncTradeNo,
  }
}
