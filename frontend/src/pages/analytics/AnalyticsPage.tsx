import AppSidebar from '@/layouts/AppSidebar';
import { useMediaQuery } from '@/hooks/useMediaQuery';
import { useTheme } from '@/hooks/useTheme';
import { ConfigProvider, Layout } from 'antd';
import { useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import {
  Alert,
  Button,
  Card,
  Drawer,
  Flex,
  Input,
  Segmented,
  Skeleton,
  Table,
  Tag,
  Tooltip,
  Typography,
  theme,
} from 'antd';
import { ReloadOutlined, SearchOutlined } from '@ant-design/icons';
import { keys } from '@/api/queryKeys';
import { HttpUtil, SizeFormatter } from '@/utils';

type Point = { time: number; up: number; down: number };
type Account = {
  id: number;
  email: string;
  today: number;
  yesterday: number;
  month: number;
  upRate: number;
  downRate: number;
  online: number | null;
  limit: number;
  connections: number | null;
  alert: boolean;
  domainsEnabled: boolean;
  devices: { name: string; ip: string; connections: number }[];
};
type Summary = { since: number; now: number; threshold: number; accounts: Account[] };
type Detail = {
  hours: Point[];
  days: Point[];
  domains: { domain: string; up: number; down: number; connections: number }[];
};
const { sizeFormat: bytes, speedFormat: rate } = SizeFormatter;
const stamp = (ms: number) =>
  new Date(ms + 8 * 3600000).toISOString().slice(0, 16).replace('T', ' ');

function useAnalytics<T>(id?: number) {
  return useQuery({
    queryKey: keys.clients.analytics(id),
    queryFn: async () => {
      const msg = await HttpUtil.get<T>(
        '/panel/api/clients/analytics' + (id === undefined ? '' : '/' + id),
        undefined,
        { silent: true },
      );
      if (!msg.success || !msg.obj) throw new Error(msg.msg);
      return msg.obj;
    },
    refetchInterval: id === undefined ? 10000 : 60000,
    gcTime: 0,
    retry: 1,
  });
}

function Failure({ retry }: { retry: () => void }) {
  const { t } = useTranslation();
  return (
    <Alert
      type="error"
      showIcon
      title={t('analytics.error')}
      action={<Button onClick={retry}>{t('analytics.retry')}</Button>}
    />
  );
}

function Trend({ data }: { data: Detail }) {
  const { token } = theme.useToken();
  const { t } = useTranslation();
  const [range, setRange] = useState('24h');
  const points = range === '24h' ? data.hours : data.days.slice(range === '7d' ? -7 : -30);
  const max = Math.max(1, ...points.map((p) => p.up + p.down));
  const label = (p: Point) =>
    range === '24h' ? stamp(p.time).slice(11) : stamp(p.time).slice(5, 10);
  const sum = points.reduce((s, p) => ({ up: s.up + p.up, down: s.down + p.down }), {
    up: 0,
    down: 0,
  });
  return (
    <Flex vertical gap={12}>
      <Flex align="center" justify="space-between" wrap gap={8}>
        <Typography.Text strong>{t('analytics.trend')}</Typography.Text>
        <Segmented options={['24h', '7d', '30d']} value={range} onChange={setRange} />
      </Flex>
      <Flex wrap gap={12}>
        <Typography.Text strong>{bytes(sum.up + sum.down)}</Typography.Text>
        <span style={{ color: token.colorPrimaryText }}>↑ {bytes(sum.up)}</span>
        <span style={{ color: token.colorSuccessText }}>↓ {bytes(sum.down)}</span>
      </Flex>
      <Flex gap={3} style={{ height: 156, borderBottom: '1px solid ' + token.colorBorder }}>
        {points.map((p) => {
          const title =
            stamp(p.time).slice(0, range === '24h' ? 16 : 10) +
            ' · ↑ ' +
            bytes(p.up) +
            ' ↓ ' +
            bytes(p.down);
          return (
            <Tooltip key={p.time} title={title} trigger={['hover', 'focus', 'click']}>
              <Flex
                vertical
                justify="end"
                flex={1}
                tabIndex={0}
                aria-label={title}
                style={{
                  background: token.colorFillQuaternary,
                  borderRadius: 4,
                  overflow: 'hidden',
                }}
              >
                <div style={{ background: token.colorPrimary, height: (p.up / max) * 100 + '%' }} />
                <div
                  style={{ background: token.colorSuccess, height: (p.down / max) * 100 + '%' }}
                />
              </Flex>
            </Tooltip>
          );
        })}
      </Flex>
      <Flex justify="space-between" style={{ color: token.colorTextSecondary }}>
        {points.length > 0 && label(points[0])}
        <span>UTC+8</span>
        {points.length > 0 && label(points[points.length - 1])}
      </Flex>
    </Flex>
  );
}

function AccountDetail({ account }: { account: Account }) {
  const { t } = useTranslation();
  const { data, isError, refetch } = useAnalytics<Detail>(account.id);
  const domains = data?.domains ?? [];
  const unknown = domains.find((d) => !d.domain);
  return (
    <Flex vertical gap={20}>
      {isError ? <Failure retry={refetch} /> : data ? <Trend data={data} /> : <Skeleton active />}
      <Typography.Text strong>{t('analytics.devices')}</Typography.Text>
      {account.online === null ? (
        <Typography.Text type="secondary">{t('analytics.unavailable')}</Typography.Text>
      ) : (
        <Table
          size="small"
          dataSource={account.devices.map((device, key) => ({ ...device, key }))}
          pagination={{ hideOnSinglePage: true, pageSize: 5 }}
          columns={[
            { title: t('analytics.device'), dataIndex: 'name', render: (n) => n || '—' },
            { title: 'IP', dataIndex: 'ip', render: (ip) => <bdi>{ip || '—'}</bdi> },
            { title: t('analytics.connections'), dataIndex: 'connections', align: 'end' },
          ]}
        />
      )}
      <Typography.Text strong>{t('analytics.domains')}</Typography.Text>
      {!account.domainsEnabled ? (
        <Typography.Text type="secondary">{t('analytics.private')}</Typography.Text>
      ) : (
        data &&
        !isError && (
          <>
            <Table
              size="small"
              rowKey="domain"
              scroll={{ x: 520 }}
              dataSource={domains.filter((d) => d.domain)}
              pagination={{ hideOnSinglePage: true, pageSize: 10 }}
              columns={[
                { title: t('domainName'), dataIndex: 'domain', width: 190 },
                {
                  title: t('analytics.total'),
                  key: 'total',
                  render: (_, d) => bytes(d.up + d.down),
                  sorter: (a, b) => a.up + a.down - b.up - b.down,
                  defaultSortOrder: 'descend',
                },
                { title: '↑', dataIndex: 'up', render: (n) => bytes(n) },
                { title: '↓', dataIndex: 'down', render: (n) => bytes(n) },
                { title: t('analytics.connections'), dataIndex: 'connections' },
              ]}
            />
            {unknown && (
              <Typography.Text type="secondary">
                {t('analytics.unknown')} · ↑ {bytes(unknown.up)} ↓ {bytes(unknown.down)} ·{' '}
                {t('analytics.connections')} {unknown.connections}
              </Typography.Text>
            )}
          </>
        )
      )}
    </Flex>
  );
}

export default function AnalyticsPage() {
  const { t } = useTranslation();
  const { isMobile } = useMediaQuery();
  const { isDark, isUltra, antdThemeConfig } = useTheme();
  return (
    <ConfigProvider theme={antdThemeConfig}>
      <Layout
        className={['analytics-page', isDark && 'is-dark', isUltra && 'is-ultra']
          .filter(Boolean)
          .join(' ')}
      >
        <AppSidebar />
        <Layout className="content-shell">
          <Layout.Content id="content-layout" className="content-area">
            <Typography.Title
              level={4}
              style={{
                marginBlock: 0,
                marginBottom: 16,
                paddingInlineStart: isMobile ? 52 : 0,
                lineHeight: '48px',
              }}
            >
              {t('menu.analytics')}
            </Typography.Title>
            <Ranking />
          </Layout.Content>
        </Layout>
      </Layout>
    </ConfigProvider>
  );
}
function Ranking() {
  const { t } = useTranslation();
  const { data, isError, isFetching, refetch } = useAnalytics<Summary>();
  const [selected, setSelected] = useState<number>();
  const [search, setSearch] = useState('');
  if (!data) return isError ? <Failure retry={refetch} /> : <Skeleton active />;
  if (!data.since) return <Alert type="info" showIcon title={t('analytics.off')} />;
  const accounts = data.accounts ?? [];
  const account = accounts.find((a) => a.id === selected);
  const alerts = accounts.filter((a) => a.alert);
  const numeric = (
    key: 'today' | 'yesterday' | 'month' | 'upRate' | 'downRate' | 'online' | 'connections',
    label: string,
    format: (n: number) => string,
  ) => ({
    title: t('analytics.' + label),
    dataIndex: key,
    sorter: (a: Account, b: Account) => (a[key] ?? -1) - (b[key] ?? -1),
    render: (n: number | null) => (n === null ? '—' : format(n)),
  });
  return (
    <Flex vertical gap={16} style={{ minWidth: 0, fontVariantNumeric: 'tabular-nums' }}>
      {isError && <Failure retry={refetch} />}
      {alerts.length > 0 && (
        <Alert
          showIcon
          type="warning"
          title={
            t('analytics.alert') + ' (' + alerts.length + ') · ↑ + ↓ ≥ ' + rate(data.threshold)
          }
          description={alerts.map((a) => (
            <Button key={a.id} type="link" onClick={() => setSelected(a.id)}>
              {a.email}
            </Button>
          ))}
        />
      )}
      <Card>
        <Flex justify="space-between" align="center" wrap gap={12} style={{ marginBottom: 16 }}>
          <Flex vertical>
            <Typography.Text strong>
              {t('analytics.since')} · {stamp(data.since)} UTC+8
            </Typography.Text>
            <Typography.Text type="secondary">{t('analytics.source')}</Typography.Text>
          </Flex>
          <Flex gap={8} align="center">
            <Input
              allowClear
              prefix={<SearchOutlined aria-hidden />}
              aria-label={t('analytics.search')}
              placeholder={t('analytics.search')}
              value={search}
              onChange={(e) => setSearch(e.target.value)}
              style={{ width: 160 }}
            />
            <Button
              loading={isFetching}
              aria-label={t('refresh')}
              icon={<ReloadOutlined aria-hidden />}
              onClick={() => void refetch()}
            >
              {stamp(data.now).slice(11)}
            </Button>
          </Flex>
        </Flex>
        <Table<Account>
          rowKey="id"
          size="middle"
          scroll={{ x: 1020 }}
          pagination={{ hideOnSinglePage: true, pageSize: 20, showSizeChanger: false }}
          dataSource={accounts.filter((a) =>
            a.email.toLowerCase().includes(search.trim().toLowerCase()),
          )}
          columns={[
            {
              title: t('analytics.account'),
              dataIndex: 'email',
              fixed: 'start',
              width: 148,
              render: (email, a) => (
                <>
                  <Typography.Link
                    onClick={() => setSelected(a.id)}
                    style={{ overflowWrap: 'anywhere' }}
                  >
                    {email}
                  </Typography.Link>
                  {a.alert && <Tag color="warning">{t('analytics.alert')}</Tag>}
                </>
              ),
            },
            {
              ...numeric('today', 'today', bytes),
              defaultSortOrder: 'descend',
              render: (n) => <strong>{bytes(n)}</strong>,
            },
            numeric('yesterday', 'yesterday', bytes),
            numeric('month', 'month', bytes),
            numeric('upRate', 'up', rate),
            numeric('downRate', 'down', rate),
            {
              ...numeric('online', 'online', String),
              render: (n, a) => (n ?? '—') + ' / ' + (a.limit || '∞'),
            },
            numeric('connections', 'connections', String),
          ]}
        />
      </Card>
      <Drawer
        open={!!account}
        title={account?.email}
        size="min(640px, 100vw)"
        onClose={() => setSelected(undefined)}
      >
        {account && <AccountDetail key={account.id} account={account} />}
      </Drawer>
    </Flex>
  );
}
