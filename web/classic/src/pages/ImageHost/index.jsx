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

import React, { useState } from 'react';
import {
  Button,
  Card,
  Typography,
  Upload,
  Banner,
  Space,
  Image,
} from '@douyinfe/semi-ui';
import { IconCopy, IconUpload } from '@douyinfe/semi-icons';
import { useTranslation } from 'react-i18next';
import { API, showError, showSuccess, copy } from '../../helpers';

const { Title, Text, Paragraph } = Typography;

export default function ImageHost() {
  const { t } = useTranslation();
  const [uploading, setUploading] = useState(false);
  const [url, setUrl] = useState('');

  const uploadFile = async (file) => {
    if (!file) return;
    if (file.size > 10 * 1024 * 1024) {
      showError(t('图片不能超过 10MB'));
      return;
    }
    const form = new FormData();
    form.append('file', file);
    setUploading(true);
    try {
      const res = await API.post('/v1/images/host', form, {
        headers: { 'Content-Type': 'multipart/form-data' },
      });
      const publicUrl = res?.data?.url;
      if (!publicUrl) {
        showError(res?.data?.error?.message || t('上传失败'));
        return;
      }
      setUrl(publicUrl);
      showSuccess(t('上传成功'));
    } catch (e) {
      showError(e?.response?.data?.error?.message || e.message || t('上传失败'));
    } finally {
      setUploading(false);
    }
  };

  return (
    <div className='mt-[64px] px-4 py-6 max-w-3xl mx-auto'>
      <Card>
        <Title heading={3} style={{ marginBottom: 8 }}>
          {t('图床')}
        </Title>
        <Paragraph type='tertiary' style={{ marginBottom: 16 }}>
          {t(
            '上传参考图后获得公网地址，可直接用于图生视频等需要公开图片 URL 的模型。支持 jpg / png / webp / gif，单张不超过 10MB。',
          )}
        </Paragraph>

        <Banner
          type='info'
          closeIcon={null}
          description={
            <Text>
              {t('API 也可调用：')}
              <Text code>POST /v1/images/host</Text>
              {t('（令牌或登录态），表单字段 ')}
              <Text code>file</Text>
              {t('；公开访问 ')}
              <Text code>GET /v1/images/host/&#123;文件名&#125;</Text>
            </Text>
          }
          style={{ marginBottom: 20 }}
        />

        <Upload
          action=''
          accept='image/jpeg,image/png,image/webp,image/gif,.jpg,.jpeg,.png,.webp,.gif'
          showUploadList={false}
          customRequest={({ file, onSuccess, onError }) => {
            uploadFile(file?.fileInstance || file)
              .then(() => onSuccess?.())
              .catch((err) => onError?.(err));
          }}
          disabled={uploading}
          dragIcon={<IconUpload size='extra-large' />}
          dragMainText={t('点击或拖拽图片到这里上传')}
          dragSubText={t('jpg / png / webp / gif，最大 10MB')}
          style={{ marginBottom: 20 }}
        />

        {url ? (
          <Space vertical align='start' style={{ width: '100%' }}>
            <Text strong>{t('公共地址')}</Text>
            <Space wrap>
              <Text
                code
                copyable={false}
                style={{ wordBreak: 'break-all', maxWidth: '100%' }}
              >
                {url}
              </Text>
              <Button
                icon={<IconCopy />}
                theme='light'
                onClick={async () => {
                  if (await copy(url)) {
                    showSuccess(t('已复制'));
                  } else {
                    showError(t('复制失败'));
                  }
                }}
              >
                {t('复制')}
              </Button>
            </Space>
            <Image src={url} alt='uploaded' width={240} style={{ marginTop: 8 }} />
          </Space>
        ) : null}
      </Card>
    </div>
  );
}
