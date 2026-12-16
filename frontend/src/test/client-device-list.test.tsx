import { render, screen, fireEvent } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import i18next from 'i18next';
import zh from '../../../internal/web/translation/zh-CN.json';
import ClientHwidListModal from '@/components/clients/ClientHwidList';

it('renders localized session counts and keeps actions inside each device', async () => {
  i18next.addResourceBundle('zh-CN', 'translation', zh);
  await i18next.changeLanguage('zh-CN');
  const row = {
    id: 1,
    deviceOs: 'macOS',
    deviceModel: 'Laptop',
    connections: 2,
    userAgent: 'Demo',
    osVersion: '',
    firstSeen: 1,
    lastSeen: 2,
    fingerprint: 'abcd',
  };
  render(
    <ClientHwidListModal
      open
      hwids={[row, { ...row, id: 2, deviceModel: 'Phone', connections: 0 }]}
      loading={false}
      clearing={false}
      deletingId={null}
      formatDate={String}
      onRefresh={vi.fn()}
      onClose={vi.fn()}
      onDelete={vi.fn()}
      onClearAll={vi.fn()}
    />,
  );
  expect(screen.getByText('2 个连接')).toBeTruthy();
  expect(screen.getByText('离线')).toBeTruthy();
  expect(screen.queryByText(/\{count\}/)).toBeNull();
  const summary = screen.getByText('Laptop').closest('summary')!;
  fireEvent.click(summary);
  expect(summary.closest('details')?.open).toBe(true);
  expect(screen.getByText('断开连接')).toBeTruthy();
});
