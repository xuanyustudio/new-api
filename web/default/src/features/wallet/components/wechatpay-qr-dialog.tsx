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
import { useTranslation } from 'react-i18next'
import { QRCodeSVG } from 'qrcode.react'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'

interface WechatPayQrDialogProps {
  open: boolean
  qrPayload: string | null
  onOpenChange: (open: boolean) => void
}

export function WechatPayQrDialog(props: WechatPayQrDialogProps) {
  const { t } = useTranslation()

  return (
    <Dialog open={props.open} onOpenChange={props.onOpenChange}>
      <DialogContent className='sm:max-w-sm'>
        <DialogHeader>
          <DialogTitle>{t('Scan to Pay')}</DialogTitle>
          <DialogDescription>
            {t(
              'Please scan the QR code with WeChat. Balance will update automatically after payment.'
            )}
          </DialogDescription>
        </DialogHeader>
        {props.qrPayload ? (
          <div className='flex justify-center py-2'>
            <QRCodeSVG value={props.qrPayload} size={224} />
          </div>
        ) : null}
      </DialogContent>
    </Dialog>
  )
}
