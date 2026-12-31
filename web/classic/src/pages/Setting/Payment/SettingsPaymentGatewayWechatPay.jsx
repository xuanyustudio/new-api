/*
Copyright (C) 2025 QuantumNous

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

import React, { useEffect, useState, useRef } from 'react';
import { Banner, Button, Form, Row, Col, Spin } from '@douyinfe/semi-ui';
import {
  API,
  removeTrailingSlash,
  showError,
  showSuccess,
} from '../../../helpers';
import { useTranslation } from 'react-i18next';
import { BookOpen } from 'lucide-react';

export default function SettingsPaymentGatewayWechatPay(props) {
  const { t } = useTranslation();
  const sectionTitle = props.hideSectionTitle ? undefined : t('官方微信支付');
  const [loading, setLoading] = useState(false);
  const [inputs, setInputs] = useState({
    WechatPayEnabled: false,
    WechatPayAppId: '',
    WechatPayMchId: '',
    WechatPayApiV3Key: '',
    WechatPaySerialNo: '',
    WechatPayPrivateKey: '',
    WechatPayPublicKey: '',
    WechatPayPublicKeyId: '',
    WechatPayUnitPrice: 1.0,
    WechatPayMinTopUp: 1,
  });
  const formApiRef = useRef(null);

  useEffect(() => {
    if (props.options && formApiRef.current) {
      const currentInputs = {
        WechatPayEnabled: !!props.options.WechatPayEnabled,
        WechatPayAppId: props.options.WechatPayAppId || '',
        WechatPayMchId: props.options.WechatPayMchId || '',
        WechatPayApiV3Key: '',
        WechatPaySerialNo: props.options.WechatPaySerialNo || '',
        WechatPayPrivateKey: '',
        WechatPayPublicKey: '',
        WechatPayPublicKeyId: props.options.WechatPayPublicKeyId || '',
        WechatPayUnitPrice:
          props.options.WechatPayUnitPrice !== undefined
            ? parseFloat(props.options.WechatPayUnitPrice)
            : 1.0,
        WechatPayMinTopUp:
          props.options.WechatPayMinTopUp !== undefined
            ? parseFloat(props.options.WechatPayMinTopUp)
            : 1,
      };
      setInputs(currentInputs);
      formApiRef.current.setValues(currentInputs);
    }
  }, [props.options]);

  const handleFormChange = (values) => {
    setInputs(values);
  };

  const submitWechatPaySetting = async () => {
    setLoading(true);
    try {
      const options = [
        {
          key: 'WechatPayEnabled',
          value: inputs.WechatPayEnabled ? 'true' : 'false',
        },
        { key: 'WechatPayAppId', value: inputs.WechatPayAppId || '' },
        { key: 'WechatPayMchId', value: inputs.WechatPayMchId || '' },
        { key: 'WechatPaySerialNo', value: inputs.WechatPaySerialNo || '' },
        {
          key: 'WechatPayPublicKeyId',
          value: inputs.WechatPayPublicKeyId || '',
        },
        {
          key: 'WechatPayUnitPrice',
          value: String(inputs.WechatPayUnitPrice ?? 1),
        },
        {
          key: 'WechatPayMinTopUp',
          value: String(inputs.WechatPayMinTopUp ?? 1),
        },
      ];
      if (inputs.WechatPayApiV3Key) {
        options.push({
          key: 'WechatPayApiV3Key',
          value: inputs.WechatPayApiV3Key,
        });
      }
      if (inputs.WechatPayPrivateKey) {
        options.push({
          key: 'WechatPayPrivateKey',
          value: inputs.WechatPayPrivateKey,
        });
      }
      if (inputs.WechatPayPublicKey) {
        options.push({
          key: 'WechatPayPublicKey',
          value: inputs.WechatPayPublicKey,
        });
      }

      const results = await Promise.all(
        options.map((opt) =>
          API.put('/api/option/', { key: opt.key, value: opt.value }),
        ),
      );
      const errorResults = results.filter((res) => !res.data.success);
      if (errorResults.length > 0) {
        errorResults.forEach((res) => showError(res.data.message));
      } else {
        showSuccess(t('更新成功'));
        props.refresh?.();
      }
    } catch (error) {
      showError(t('更新失败'));
    }
    setLoading(false);
  };

  return (
    <Spin spinning={loading}>
      <Form
        initValues={inputs}
        onValueChange={handleFormChange}
        getFormApi={(api) => (formApiRef.current = api)}
      >
        <Form.Section text={sectionTitle}>
          <Banner
            type='info'
            icon={<BookOpen size={16} />}
            description={
              <>
                {t('微信支付文档')}：
                <a
                  href='https://pay.weixin.qq.com/docs/merchant/apis/native-payment/direct-jsons/native-prepay.html'
                  target='_blank'
                  rel='noreferrer'
                >
                  pay.weixin.qq.com
                </a>
                <br />
                {t('回调地址')}：
                {props.options.ServerAddress
                  ? removeTrailingSlash(props.options.ServerAddress)
                  : t('网站地址')}
                /api/wechatpay/notify
                <br />
                {t(
                  '请在微信商户平台开通 Native 支付，并将回调地址配置为可公网访问的 HTTPS 地址。',
                )}
              </>
            }
            style={{ marginBottom: 16 }}
          />
          <Row gutter={{ xs: 8, sm: 16, md: 24, lg: 24, xl: 24, xxl: 24 }}>
            <Col xs={24} sm={12}>
              <Form.Switch
                field='WechatPayEnabled'
                label={t('启用官方微信支付')}
              />
            </Col>
            <Col xs={24} sm={12}>
              <Form.Input field='WechatPayAppId' label={t('微信 AppID')} />
            </Col>
            <Col xs={24} sm={12}>
              <Form.Input field='WechatPayMchId' label={t('商户号')} />
            </Col>
            <Col xs={24} sm={12}>
              <Form.Input
                field='WechatPaySerialNo'
                label={t('商户 API 证书序列号')}
              />
            </Col>
            <Col xs={24} sm={12}>
              <Form.Input
                field='WechatPayApiV3Key'
                label={t('APIv3 密钥')}
                mode='password'
                placeholder={t('留空则不修改')}
              />
            </Col>
            <Col xs={24} sm={12}>
              <Form.Input
                field='WechatPayPublicKeyId'
                label={t('微信支付公钥 ID')}
                placeholder={t('可选，使用微信支付公钥验签时填写')}
              />
            </Col>
            <Col span={24}>
              <Form.TextArea
                field='WechatPayPrivateKey'
                label={t('商户 API 私钥')}
                placeholder={t('粘贴 apiclient_key.pem 内容，留空则不修改')}
                rows={4}
              />
            </Col>
            <Col span={24}>
              <Form.TextArea
                field='WechatPayPublicKey'
                label={t('微信支付公钥')}
                placeholder={t(
                  '可选。填写后优先使用公钥验签，留空则自动下载平台证书',
                )}
                rows={4}
              />
            </Col>
            <Col xs={24} sm={12}>
              <Form.InputNumber
                field='WechatPayUnitPrice'
                label={t('单价（元）')}
                min={0.01}
                step={0.01}
              />
            </Col>
            <Col xs={24} sm={12}>
              <Form.InputNumber
                field='WechatPayMinTopUp'
                label={t('最低充值额度')}
                min={1}
                step={1}
              />
            </Col>
          </Row>
          <Button onClick={submitWechatPaySetting} style={{ marginTop: 16 }}>
            {t('保存官方微信支付设置')}
          </Button>
        </Form.Section>
      </Form>
    </Spin>
  );
}
