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
import { useEffect, useState } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'
import { SettingsSection } from '../components/settings-section'
import { useUpdateOption } from '../hooks/use-update-option'

export interface WechatPaySettingsValues {
  WechatPayEnabled: boolean
  WechatPayAppId: string
  WechatPayMchId: string
  WechatPayApiV3Key: string
  WechatPaySerialNo: string
  WechatPayPrivateKey: string
  WechatPayPublicKey: string
  WechatPayPublicKeyId: string
  WechatPayUnitPrice: number
  WechatPayMinTopUp: number
}

interface Props {
  defaultValues: WechatPaySettingsValues
}

export function WechatPaySettingsSection(props: Props) {
  const { t } = useTranslation()
  const updateOption = useUpdateOption()
  const [loading, setLoading] = useState(false)

  const form = useForm<WechatPaySettingsValues>({
    defaultValues: props.defaultValues,
  })

  useEffect(() => {
    form.reset(props.defaultValues)
  }, [props.defaultValues, form])

  const handleSave = async () => {
    setLoading(true)
    try {
      const values = form.getValues()
      const options: { key: string; value: string }[] = [
        { key: 'WechatPayEnabled', value: String(values.WechatPayEnabled) },
        { key: 'WechatPayAppId', value: values.WechatPayAppId || '' },
        { key: 'WechatPayMchId', value: values.WechatPayMchId || '' },
        { key: 'WechatPaySerialNo', value: values.WechatPaySerialNo || '' },
        {
          key: 'WechatPayPublicKeyId',
          value: values.WechatPayPublicKeyId || '',
        },
        {
          key: 'WechatPayUnitPrice',
          value: String(values.WechatPayUnitPrice || 1),
        },
        {
          key: 'WechatPayMinTopUp',
          value: String(values.WechatPayMinTopUp || 1),
        },
      ]
      if (values.WechatPayApiV3Key) {
        options.push({
          key: 'WechatPayApiV3Key',
          value: values.WechatPayApiV3Key,
        })
      }
      if (values.WechatPayPrivateKey) {
        options.push({
          key: 'WechatPayPrivateKey',
          value: values.WechatPayPrivateKey,
        })
      }
      if (values.WechatPayPublicKey) {
        options.push({
          key: 'WechatPayPublicKey',
          value: values.WechatPayPublicKey,
        })
      }

      for (const opt of options) {
        await updateOption.mutateAsync(opt)
      }
      toast.success(t('Settings updated successfully'))
    } catch {
      toast.error(t('Failed to update settings'))
    } finally {
      setLoading(false)
    }
  }

  return (
    <SettingsSection
      title={t('Official WeChat Pay')}
      description={t(
        'Configure official WeChat Pay Native checkout. Users scan a QR code and the balance is credited after payment.'
      )}
    >
      <Alert className='mb-4'>
        <AlertDescription>
          {t('Callback URL')}:{' '}
          <code className='text-xs'>/api/wechatpay/notify</code>
          <br />
          {t('Docs')}:{' '}
          <a
            href='https://pay.weixin.qq.com/docs/merchant/apis/native-payment/direct-jsons/native-prepay.html'
            target='_blank'
            rel='noreferrer'
            className='underline'
          >
            pay.weixin.qq.com
          </a>
        </AlertDescription>
      </Alert>

      <div className='space-y-4'>
        <div className='flex items-center justify-between'>
          <Label>{t('Enable official WeChat Pay')}</Label>
          <Switch
            checked={form.watch('WechatPayEnabled')}
            onCheckedChange={(v) => form.setValue('WechatPayEnabled', v)}
          />
        </div>

        <div className='grid gap-4 sm:grid-cols-2'>
          <div className='space-y-2'>
            <Label>{t('WeChat AppID')}</Label>
            <Input {...form.register('WechatPayAppId')} />
          </div>
          <div className='space-y-2'>
            <Label>{t('Merchant ID')}</Label>
            <Input {...form.register('WechatPayMchId')} />
          </div>
          <div className='space-y-2'>
            <Label>{t('Merchant certificate serial number')}</Label>
            <Input {...form.register('WechatPaySerialNo')} />
          </div>
          <div className='space-y-2'>
            <Label>{t('APIv3 key')}</Label>
            <Input
              type='password'
              placeholder={t('Leave blank to keep unchanged')}
              {...form.register('WechatPayApiV3Key')}
            />
          </div>
          <div className='space-y-2'>
            <Label>{t('WeChat Pay public key ID')}</Label>
            <Input
              placeholder={t('Optional. Required when verifying with the WeChat Pay public key')}
              {...form.register('WechatPayPublicKeyId')}
            />
          </div>
          <div className='space-y-2'>
            <Label>{t('Unit Price (CNY)')}</Label>
            <Input
              type='number'
              step='0.01'
              {...form.register('WechatPayUnitPrice', { valueAsNumber: true })}
            />
          </div>
          <div className='space-y-2'>
            <Label>{t('Minimum Top-up')}</Label>
            <Input
              type='number'
              {...form.register('WechatPayMinTopUp', { valueAsNumber: true })}
            />
          </div>
        </div>

        <div className='space-y-2'>
          <Label>{t('Merchant API private key')}</Label>
          <Textarea
            rows={4}
            placeholder={t('Paste apiclient_key.pem. Leave blank to keep unchanged')}
            {...form.register('WechatPayPrivateKey')}
          />
        </div>
        <div className='space-y-2'>
          <Label>{t('WeChat Pay public key')}</Label>
          <Textarea
            rows={4}
            placeholder={t(
              'Optional. When set, callbacks are verified with this public key. Otherwise platform certificates are downloaded automatically.'
            )}
            {...form.register('WechatPayPublicKey')}
          />
        </div>

        <Button onClick={handleSave} disabled={loading}>
          {loading ? t('Saving...') : t('Save WeChat Pay settings')}
        </Button>
      </div>
    </SettingsSection>
  )
}
