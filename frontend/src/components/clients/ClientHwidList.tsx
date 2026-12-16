import './ClientHwidList.css';
import { useState } from 'react';
import { HttpUtil, SizeFormatter } from '@/utils';
import { Button, Modal, Popconfirm, Badge, Empty, Spin, Typography } from 'antd';
import { DownOutlined, LaptopOutlined, MobileOutlined, ReloadOutlined } from '@ant-design/icons';
import { useTranslation } from 'react-i18next';
import type { ClientHwidInfo } from '@/lib/clients/hwid-log';

interface ClientHwidListModalProps {
  open: boolean;
  email?: string;
  zIndex?: number;
  hwids: ClientHwidInfo[];
  loading: boolean;
  clearing: boolean;
  deletingId: number | null;
  formatDate: (ts: number) => string;
  onRefresh: () => void;
  onClearAll: () => void;
  onDelete: (id: number) => void;
  onClose: () => void;
}

// The single place the HWID device list is rendered — the edit form and the
// info card share it so date format and row layout can't drift apart again.
export default function ClientHwidListModal({
  open,
  email,
  zIndex,
  hwids,
  loading,
  clearing,
  deletingId,
  formatDate,
  onRefresh,
  onClearAll,
  onDelete,
  onClose,
}: ClientHwidListModalProps) {
  const { t } = useTranslation();
  const [busy, setBusy] = useState<number>();
  async function control(id: number, action: 'kick' | 'block' | 'allow') {
    setBusy(id);
    try {
      const msg = await HttpUtil.post('/panel/api/clients/device/' + id + '/' + action);
      if (msg?.success) await onRefresh();
    } finally {
      setBusy(undefined);
    }
  }

  const disabled = busy !== undefined || clearing || deletingId !== null || loading;
  return (
    <Modal
      open={open}
      width={600}
      zIndex={zIndex}
      onCancel={onClose}
      title={
        <span>
          {t('pages.clients.hwidDevices')} · {hwids.length}{' '}
          <Typography.Text type="secondary">{email}</Typography.Text>
        </span>
      }
      footer={
        <div className="device-footer">
          <Popconfirm
            title={t('pages.clients.clearHwidsConfirm')}
            onConfirm={onClearAll}
            okType="danger"
            okText={t('delete')}
            cancelText={t('cancel')}
          >
            <Button type="text" danger loading={clearing} disabled={disabled || !hwids.length}>
              {t('pages.clients.clearAll')}
            </Button>
          </Popconfirm>
          <Button
            icon={<ReloadOutlined aria-hidden />}
            loading={loading}
            disabled={disabled}
            onClick={onRefresh}
          >
            {t('refresh')}
          </Button>
          <Button type="primary" onClick={onClose}>
            {t('close')}
          </Button>
        </div>
      }
    >
      <div className="device-list">
        {!hwids.length &&
          (loading ? (
            <Spin />
          ) : (
            <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description={t('pages.clients.noHwids')} />
          ))}
        {hwids.map((e) => {
          const Icon = /android|ios|phone|ipad/i.test(e.deviceOs || e.deviceModel)
            ? MobileOutlined
            : LaptopOutlined;
          const os = [e.deviceOs, e.osVersion].filter(Boolean).join(' ');
          const name = e.deviceModel || os || t('pages.clients.hwidDevice');
          const status = e.blocked
            ? t('pages.clients.hwidBlocked')
            : e.connections
              ? t('pages.clients.hwidConnections', { count: e.connections })
              : t('pages.clients.hwidOffline');
          return (
            <details key={e.id} className="device-row">
              <summary>
                <Icon aria-hidden className="device-icon" />
                <span className="device-name">
                  <strong>{name}</strong>
                  <span>{[os !== name && os, e.sourceIp].filter(Boolean).join(' · ')}</span>
                </span>
                {e.connections !== undefined && (
                  <Badge
                    status={e.blocked ? 'error' : e.connections ? 'success' : 'default'}
                    text={status}
                  />
                )}
                <DownOutlined className="device-arrow" aria-hidden />
              </summary>
              <dl>
                {e.userAgent && (
                  <>
                    <dt>User-Agent</dt>
                    <dd>{e.userAgent}</dd>
                  </>
                )}
                <dt>{t('pages.clients.firstSeen')}</dt>
                <dd>{formatDate(e.firstSeen)}</dd>
                <dt>{t('pages.clients.lastSeen')}</dt>
                <dd>{formatDate(e.lastSeen)}</dd>
                {!!e.connectedAt && (
                  <>
                    <dt>{t('pages.clients.hwidHandshake')}</dt>
                    <dd>{formatDate(e.connectedAt)}</dd>
                  </>
                )}
                {e.connections !== undefined && (
                  <>
                    <dt>{t('pages.clients.hwidClosedTraffic')}</dt>
                    <dd>
                      ↑ {SizeFormatter.sizeFormat(e.uploadBytes ?? 0)}　↓{' '}
                      {SizeFormatter.sizeFormat(e.downloadBytes ?? 0)}
                    </dd>
                  </>
                )}
                {e.fingerprint && (
                  <>
                    <dt>{t('pages.clients.hwidFingerprint')}</dt>
                    <dd>
                      <code>{e.fingerprint}</code>
                    </dd>
                  </>
                )}
              </dl>
              <div className="device-actions">
                {e.connections !== undefined &&
                  (['kick', e.blocked ? 'allow' : 'block'] as const).map((action) => {
                    if (action === 'kick' && !e.connections) return null;
                    const label = t('pages.clients.hwidAction.' + action);
                    return (
                      <Popconfirm
                        key={action}
                        title={label + ' · ' + name + '?'}
                        onConfirm={() => control(e.id, action)}
                        okText={label}
                        cancelText={t('cancel')}
                      >
                        <Button disabled={disabled}>{label}</Button>
                      </Popconfirm>
                    );
                  })}
                <Popconfirm
                  title={t('pages.clients.deleteHwidConfirm')}
                  onConfirm={() => onDelete(e.id)}
                  okType="danger"
                  okText={t('delete')}
                  cancelText={t('cancel')}
                >
                  <Button type="text" danger disabled={disabled} loading={deletingId === e.id}>
                    {t('pages.clients.deleteHwid')}
                  </Button>
                </Popconfirm>
              </div>
            </details>
          );
        })}
      </div>
    </Modal>
  );
}
