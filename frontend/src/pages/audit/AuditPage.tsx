import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import {
  Alert,
  Button,
  Card,
  Col,
  ConfigProvider,
  DatePicker,
  Descriptions,
  Drawer,
  Form,
  Input,
  InputNumber,
  Layout,
  Modal,
  Row,
  Select,
  Space,
  Statistic,
  Switch,
  Table,
  Tabs,
  Tag,
  Typography,
  Upload,
  message,
} from 'antd';
import { DownloadOutlined, ReloadOutlined, UploadOutlined } from '@ant-design/icons';
import dayjs from 'dayjs';
import { HttpUtil, SizeFormatter } from '@/utils';
import { httpRequest } from '@/api/http-init';
import { useTheme } from '@/hooks/useTheme';
import AppSidebar from '@/layouts/AppSidebar';
import PanelPageHeading from '@/layouts/PanelPageHeading';
import type {
  AccountUsage,
  AuditConfig,
  AuditEvent,
  AuditFilter,
  AuditStatus,
  OnlineState,
  UsagePoint,
} from './types';
import './audit.css';

const path = '/panel/api/audit';
const bytes = (n: number) => SizeFormatter.sizeFormat(n || 0);
const at = (n: number) => (n ? new Date(n).toLocaleString() : '—');
const initialRange = () => ({
  since: Date.now() - 86400000,
  until: Date.now(),
  page: 1,
  limit: 50,
});
export default function AuditPage() {
  const { t } = useTranslation();
  const { antdThemeConfig } = useTheme();
  const [toast, toastHolder] = message.useMessage();
  const [modal, modalHolder] = Modal.useModal();
  const [filter, setFilter] = useState<AuditFilter>(initialRange);
  const [live, setLive] = useState(true);
  const [draft, setDraft] = useState<Partial<AuditFilter>>({});
  const [status, setStatus] = useState<AuditStatus | null>(null);
  const [events, setEvents] = useState<AuditEvent[]>([]);
  const [total, setTotal] = useState(0);
  const [unique, setUnique] = useState(0);
  const [accountRows, setAccountRows] = useState<AccountUsage[]>([]);
  const [accountTotal, setAccountTotal] = useState(0);
  const [accountPage, setAccountPage] = useState(1);
  const [usageAvailable, setUsageAvailable] = useState(false);
  const [accountSearch, setAccountSearch] = useState('');
  const [usage, setUsage] = useState<UsagePoint[]>([]);
  const [online, setOnline] = useState<OnlineState | null>(null);
  const [error, setError] = useState('');
  const [onlineError, setOnlineError] = useState('');
  const [loading, setLoading] = useState(false);
  const [auto, setAuto] = useState(false);
  const [saving, setSaving] = useState(false);
  const [repairing, setRepairing] = useState(false);
  const [detail, setDetail] = useState<AuditEvent | null>(null);
  const [account, setAccount] = useState('');
  const [tab, setTab] = useState('events');
  const [form] = Form.useForm<AuditConfig>();
  const pending = useRef<AbortController | null>(null);
  const load = useCallback(async () => {
    pending.current?.abort();
    const ctrl = new AbortController();
    pending.current = ctrl;
    setLoading(true);
    const options = { silent: true, signal: ctrl.signal };
    try {
      const responses = await Promise.all([
        HttpUtil.get<AuditStatus>(path + '/status', undefined, options),
        HttpUtil.get<{ items: AuditEvent[]; total: number; uniqueIps: number }>(
          path + '/events',
          filter,
          options,
        ),
        HttpUtil.get<UsagePoint[]>(
          path + '/usage',
          { since: filter.since, until: filter.until, clientKey: account },
          options,
        ),
        HttpUtil.get<{ items: AccountUsage[]; total: number }>(
          path + '/accounts',
          {
            since: filter.since,
            until: filter.until,
            page: accountPage,
            limit: 50,
            email: accountSearch,
          },
          options,
        ),
      ]);
      if (ctrl.signal.aborted) return;
      const [s, e, u, a] = responses;
      const errors: string[] = [];
      if (s.success) {
        setStatus(s.obj);
      } else {
        setStatus(null);
        errors.push(s.msg || t('audit.loadFailed'));
      }
      if (e.success) {
        setEvents(e.obj?.items || []);
        setTotal(e.obj?.total || 0);
        setUnique(e.obj?.uniqueIps || 0);
      } else {
        setEvents([]);
        errors.push(e.msg || t('audit.loadFailed'));
      }
      setUsageAvailable(u.success);
      if (u.success) {
        setUsage(u.obj || []);
      } else {
        setUsage([]);
        errors.push(u.msg || t('audit.loadFailed'));
      }
      if (a.success) {
        setAccountRows(a.obj?.items || []);
        setAccountTotal(a.obj?.total || 0);
      } else {
        setAccountRows([]);
        errors.push(a.msg || t('audit.loadFailed'));
      }
      setError(errors.join(' · '));
    } catch (e) {
      if (!ctrl.signal.aborted) setError(e instanceof Error ? e.message : t('audit.loadFailed'));
    } finally {
      if (!ctrl.signal.aborted) setLoading(false);
    }
  }, [filter, account, accountPage, accountSearch, t]);
  const onlinePending = useRef<AbortController | null>(null);
  const loadOnline = useCallback(async () => {
    onlinePending.current?.abort();
    const ctrl = new AbortController();
    onlinePending.current = ctrl;
    const r = await HttpUtil.get<OnlineState>(path + '/online', undefined, {
      silent: true,
      signal: ctrl.signal,
    });
    if (ctrl.signal.aborted) return;
    if (r.success) {
      setOnline(r.obj);
      setOnlineError('');
    } else {
      setOnline(null);
      setOnlineError(r.msg || t('audit.loadFailed'));
    }
  }, [t]);
  useEffect(() => {
    if (tab === 'clients') void Promise.resolve().then(loadOnline);
    return () => onlinePending.current?.abort();
  }, [tab, loadOnline]);
  useEffect(() => {
    void Promise.resolve().then(load);
    return () => pending.current?.abort();
  }, [load]);
  const refresh = useCallback(() => {
    if (live) {
      const now = Date.now();
      setFilter((f) => ({ ...f, since: now - (f.until - f.since), until: now }));
    } else void load();
    if (tab === 'clients') void loadOnline();
  }, [live, load, loadOnline, tab]);
  useEffect(() => {
    if (!auto) return;
    const id = setInterval(refresh, 10000);
    return () => clearInterval(id);
  }, [auto, refresh]);
  useEffect(() => {
    if (status && !form.isFieldsTouched()) form.setFieldsValue(status.config);
  }, [status, form]);
  const selectedUsage = useMemo(
    () => usage.filter((x) => !account || x.clientKey === account),
    [usage, account],
  );
  const totals = selectedUsage.reduce((s, u) => ({ up: s.up + u.up, down: s.down + u.down }), {
    up: 0,
    down: 0,
  });
  const clients = accountRows;
  const trend = useMemo(() => {
    const m = new Map<number, { up: number; down: number }>();
    for (const u of selectedUsage) {
      const old = m.get(u.minute) || { up: 0, down: 0 };
      old.up += u.up;
      old.down += u.down;
      m.set(u.minute, old);
    }
    return [...m.entries()].sort((a, b) => a[0] - b[0]);
  }, [selectedUsage]);
  const maxTrend = Math.max(1, ...trend.map(([, v]) => v.up + v.down));
  const geo = (e: AuditEvent) =>
    [e.country === 'private' ? t('audit.private') : e.country, e.region, e.city]
      .filter(Boolean)
      .join(' / ') || t('audit.unknown');
  async function save(values: AuditConfig, confirm = false) {
    if (
      status &&
      !confirm &&
      (values.eventDays < status.config.eventDays ||
        values.maxEvents < status.config.maxEvents ||
        values.usageDays < status.config.usageDays)
    ) {
      modal.confirm({
        title: t('audit.deleteConfirm'),
        content: t('audit.deleteHelp'),
        okType: 'danger',
        onOk: () => save(values, true),
      });
      return;
    }
    setSaving(true);
    try {
      const r = await HttpUtil.post(
        path + '/config',
        { ...values, confirm },
        { headers: { 'Content-Type': 'application/json' }, silent: true },
      );
      if (!r.success) throw new Error(r.msg || t('audit.saveFailed'));
      toast.success(t('audit.saved'));
      form.resetFields();
      await load();
    } catch (e) {
      toast.error(e instanceof Error ? e.message : t('audit.saveFailed'));
    } finally {
      setSaving(false);
    }
  }
  function configureLog() {
    modal.confirm({
      title: t('audit.configureLog'),
      content: t('audit.configureLogHelp'),
      okText: t('audit.configureLog'),
      onOk: async () => {
        setRepairing(true);
        try {
          const r = await HttpUtil.post<{ backup: string; applied: boolean }>(
            path + '/log',
            { confirm: true, templateRevision: status?.templateRevision },
            { headers: { 'Content-Type': 'application/json' }, silent: true },
          );
          if (!r.success) throw new Error(r.msg || t('audit.saveFailed'));
          if (r.obj?.applied === false)
            toast.warning(t('audit.logSavedStopped', { path: r.obj.backup }));
          else toast.success(t('audit.logConfigured', { path: r.obj?.backup || '—' }));
        } catch (e) {
          toast.error(e instanceof Error ? e.message : t('audit.saveFailed'));
        } finally {
          setRepairing(false);
          await load();
        }
      },
    });
  }
  async function upload(kind: string, file: File) {
    const body = new FormData();
    body.append('file', file);
    try {
      const r = await HttpUtil.post(path + '/geo/' + kind, body, { silent: true });
      if (!r.success) throw new Error(r.msg);
      toast.success(t('audit.imported'));
      await load();
    } catch (e) {
      toast.error(e instanceof Error ? e.message : t('audit.saveFailed'));
    }
    return false;
  }
  async function exportCSV() {
    try {
      const r = await httpRequest('GET', path + '/export', undefined, { params: filter });
      if (typeof r.data !== 'string') throw new Error(t('audit.loadFailed'));
      const url = URL.createObjectURL(
        new Blob(['\ufeff' + r.data], { type: 'text/csv;charset=utf-8' }),
      );
      const a = document.createElement('a');
      a.href = url;
      a.download = 'connection-audit.csv';
      a.click();
      setTimeout(() => URL.revokeObjectURL(url), 1000);
      toast.info(t('audit.exportLimit'));
    } catch {
      toast.error(t('audit.loadFailed'));
    }
  }
  const columns = [
    { title: t('audit.time'), dataIndex: 'time', width: 175, render: at },
    {
      title: t('audit.client'),
      dataIndex: 'email',
      width: 150,
      render: (v: string) => v || t('audit.unattributed'),
    },
    {
      title: t('audit.source'),
      dataIndex: 'sourceIp',
      width: 190,
      render: (v: string, r: AuditEvent) => (
        <>
          <Typography.Text copyable>{v}</Typography.Text>
          <div className="audit-muted">{geo(r)}</div>
        </>
      ),
    },
    {
      title: t('audit.target'),
      dataIndex: 'targetHost',
      width: 230,
      render: (v: string, r: AuditEvent) => (
        <>
          <span className="audit-mono">
            {v}
            {r.targetPort ? ':' + r.targetPort : ''}
          </span>
          <div>
            <Tag>{r.network || t('audit.unknown')}</Tag>
          </div>
        </>
      ),
    },
    {
      title: t('audit.route'),
      key: 'route',
      width: 200,
      render: (_: unknown, r: AuditEvent) => (
        <span>
          {r.inbound || '—'} → {r.outbound || '—'}
        </span>
      ),
    },
    {
      title: t('audit.result'),
      dataIndex: 'outcome',
      width: 100,
      render: (v: string) => (
        <Tag color={v === 'rejected' ? 'red' : undefined}>
          {t(
            v === 'accepted'
              ? 'audit.accepted'
              : v === 'rejected'
                ? 'audit.rejected'
                : 'audit.unknown',
          )}
        </Tag>
      ),
    },
    {
      title: t('audit.details'),
      key: 'details',
      width: 90,
      render: (_: unknown, r: AuditEvent) => (
        <Button size="small" onClick={() => setDetail(r)}>
          {t('audit.details')}
        </Button>
      ),
    },
  ];
  const access = (
    <Card size="small">
      <Form
        layout="inline"
        className="audit-filters"
        onFinish={() => setFilter((f) => ({ ...f, ...draft, clientKey: undefined, page: 1 }))}
      >
        <Form.Item>
          <DatePicker.RangePicker
            aria-label={t('audit.time')}
            showTime
            allowClear={false}
            value={[dayjs(filter.since), dayjs(filter.until)]}
            onChange={(v) => {
              if (v?.[0] && v?.[1]) {
                setLive(false);
                setFilter((f) => ({
                  ...f,
                  since: v[0]!.valueOf(),
                  until: v[1]!.valueOf(),
                  page: 1,
                }));
              }
            }}
          />
        </Form.Item>
        {(['email', 'sourceIp', 'target', 'inbound', 'outbound'] as const).map((k) => (
          <Form.Item key={k}>
            <Input
              allowClear
              aria-label={t('audit.filter.' + k)}
              placeholder={t('audit.filter.' + k)}
              value={draft[k] || ''}
              onChange={(e) => setDraft((d) => ({ ...d, [k]: e.target.value }))}
            />
          </Form.Item>
        ))}
        <Form.Item>
          <Select
            aria-label={t('audit.result')}
            placeholder={t('audit.result')}
            allowClear
            style={{ width: 130 }}
            value={draft.outcome}
            onChange={(v) => setDraft((d) => ({ ...d, outcome: v }))}
            options={['accepted', 'rejected'].map((v) => ({
              value: v,
              label: t(v === 'accepted' ? 'audit.accepted' : 'audit.rejected'),
            }))}
          />
        </Form.Item>
        <Form.Item>
          <Button
            onClick={() => {
              setLive(true);
              setFilter((f) => ({ ...f, ...initialRange() }));
            }}
          >
            {t('audit.lastDay')}
          </Button>
        </Form.Item>
        <Form.Item>
          <Button htmlType="submit" type="primary">
            {t('audit.search')}
          </Button>
        </Form.Item>
        <Form.Item>
          <Button icon={<DownloadOutlined aria-hidden />} onClick={() => void exportCSV()}>
            {t('audit.export')}
          </Button>
        </Form.Item>
      </Form>
      <Table<AuditEvent>
        size="small"
        rowKey="id"
        columns={columns}
        dataSource={events}
        loading={loading}
        scroll={{ x: 1150 }}
        pagination={{
          current: filter.page,
          pageSize: filter.limit,
          total,
          showSizeChanger: true,
          pageSizeOptions: [25, 50, 100, 200],
          onChange: (page, limit) => setFilter((f) => ({ ...f, page, limit })),
        }}
      />
    </Card>
  );
  const accounts = (
    <Card size="small">
      {onlineError && (
        <Alert type="warning" title={t('audit.onlineFailed')} description={onlineError} />
      )}
      <Alert type="info" title={t('audit.usageScope')} />
      <Input.Search
        aria-label={t('audit.accountSearch')}
        placeholder={t('audit.accountSearch')}
        onSearch={(v) => {
          setAccountSearch(v);
          setAccountPage(1);
        }}
        className="audit-account-search"
      />
      <Typography.Title level={5}>{t('audit.liveClients')}</Typography.Title>
      {!online?.supported && <Alert type="info" title={t('audit.onlineFailed')} />}
      <Table
        size="small"
        rowKey={(r) => r.clientKey || r.email}
        dataSource={online?.users || []}
        columns={[
          { title: t('audit.client'), dataIndex: 'email' },
          {
            title: t('audit.online'),
            dataIndex: 'ips',
            render: (ips: NonNullable<OnlineState['users']>[number]['ips']) => (
              <Space orientation="vertical">
                {ips.map((ip) => (
                  <span key={ip.ip}>
                    {ip.ip} ·{' '}
                    {[ip.country, ip.region, ip.city].filter(Boolean).join(' / ') ||
                      t('audit.unknown')}{' '}
                    · {at(ip.lastSeen * 1000)}
                  </span>
                ))}
              </Space>
            ),
          },
        ]}
      />
      <Typography.Title level={5}>{t('audit.accountOverview')}</Typography.Title>
      <Table
        rowKey="key"
        pagination={{
          current: accountPage,
          pageSize: 50,
          total: accountTotal,
          showSizeChanger: false,
          onChange: setAccountPage,
        }}
        dataSource={clients}
        scroll={{ x: 760 }}
        columns={[
          {
            title: t('audit.client'),
            dataIndex: 'email',
            render: (email: string, r: (typeof clients)[number]) => (
              <Button
                type="link"
                onClick={() => {
                  setDraft((d) => ({ ...d, email: r.key.startsWith('online:') ? email : '' }));
                  setFilter((f) => ({
                    ...f,
                    email: r.key.startsWith('online:') ? email : undefined,
                    clientKey: r.key.startsWith('online:') ? undefined : r.key,
                    page: 1,
                  }));
                  setDetail(null);
                  setTab('events');
                }}
              >
                {email}
              </Button>
            ),
          },
          { title: t('audit.up'), dataIndex: 'up', render: bytes },
          { title: t('audit.down'), dataIndex: 'down', render: bytes },
          { title: t('audit.recentUsage'), dataIndex: 'last', render: at },
          {
            title: t('audit.online'),
            key: 'online',
            render: (_: unknown, r: (typeof clients)[number]) => {
              const found = online?.users?.find((u) =>
                u.clientKey ? u.clientKey === r.key : u.email === r.email,
              );
              return online?.supported ? (
                found ? (
                  <Space orientation="vertical">
                    {found.ips.map((ip) => (
                      <span key={ip.ip}>
                        {ip.ip} ·{' '}
                        {[ip.country, ip.region, ip.city].filter(Boolean).join(' / ') ||
                          t('audit.unknown')}{' '}
                        · {at(ip.lastSeen * 1000)}
                      </span>
                    ))}
                  </Space>
                ) : (
                  t('audit.offline')
                )
              ) : (
                t('audit.unavailable')
              );
            },
          },
        ]}
      />
      <Typography.Text type="secondary">
        {t('audit.onlineObserved')}: {at(online?.observedAt || 0)}
      </Typography.Text>
    </Card>
  );
  const usageView = (
    <Card size="small">
      <Space wrap>
        <Typography.Text>{t('audit.usageAccount')}</Typography.Text>
        <Select
          aria-label={t('audit.usageAccount')}
          style={{ minWidth: 220 }}
          value={account}
          onChange={setAccount}
          options={[
            { value: '', label: t('audit.allAccounts') },
            ...clients.map((c) => ({ value: c.key, label: c.email + ' · ' + c.key })),
          ]}
        />
      </Space>
      <p className="audit-muted">{t('audit.usageScope')}</p>
      <div className="audit-trend" role="img" aria-label={t('audit.trend')}>
        {trend.length ? (
          trend.map(([time, v]) => (
            <div
              key={time}
              className="audit-bar-slot"
              title={`${at(time)} · ↑ ${bytes(v.up)} · ↓ ${bytes(v.down)}`}
            >
              <div
                className="audit-bar"
                style={{ height: `${Math.max(2, ((v.up + v.down) / maxTrend) * 100)}%` }}
              />
            </div>
          ))
        ) : (
          <p>{t('audit.noUsage')}</p>
        )}
      </div>
      <div className="audit-chart-labels">
        <span>{at(trend[0]?.[0] || 0)}</span>
        <span>{at(trend.at(-1)?.[0] || 0)}</span>
      </div>
      <Table
        rowKey={(r) => r.clientKey + ':' + r.minute}
        dataSource={selectedUsage}
        size="small"
        columns={[
          { title: t('audit.time'), dataIndex: 'minute', render: at },
          {
            title: t('audit.client'),
            dataIndex: 'email',
            render: () =>
              clients.find((c) => c.key === account)?.email || account || t('audit.allAccounts'),
          },
          { title: t('audit.up'), dataIndex: 'up', render: bytes },
          { title: t('audit.down'), dataIndex: 'down', render: bytes },
        ]}
      />
    </Card>
  );
  const settings = (
    <Card size="small">
      <Row gutter={[32, 24]}>
        <Col xs={24} lg={12}>
          <Typography.Title level={4}>{t('audit.collection')}</Typography.Title>
          <Form<AuditConfig> form={form} layout="vertical" onFinish={(v) => void save(v)}>
            <Form.Item name="enabled" label={t('audit.enable')} valuePropName="checked">
              <Switch />
            </Form.Item>
            <Form.Item name="eventDays" label={t('audit.eventDays')} rules={[{ required: true }]}>
              <InputNumber min={1} max={365} />
            </Form.Item>
            <Form.Item name="maxEvents" label={t('audit.maxEvents')} rules={[{ required: true }]}>
              <InputNumber min={1000} max={2000000} step={1000} />
            </Form.Item>
            <Form.Item name="usageDays" label={t('audit.usageDays')} rules={[{ required: true }]}>
              <InputNumber min={1} max={365} />
            </Form.Item>
            <Button type="primary" htmlType="submit" loading={saving} disabled={!status}>
              {t('audit.save')}
            </Button>
          </Form>
          <p className="audit-muted">{t('audit.enableHelp')}</p>
        </Col>
        <Col xs={24} lg={12}>
          <Typography.Title level={4}>{t('audit.positionDB')}</Typography.Title>
          <p>{t('audit.positionHelp')}</p>
          {Object.entries(status?.geo || {})
            .filter(([k]) => k.endsWith('Error'))
            .map(([k, v]) => (
              <Alert key={k} type="error" title={t('audit.positionDB')} description={v} />
            ))}
          <Space orientation="vertical">
            {(['city', 'asn'] as const).map((kind) => (
              <Space key={kind} wrap>
                <Upload
                  showUploadList={false}
                  accept=".mmdb"
                  beforeUpload={(file) => upload(kind, file)}
                >
                  <Button icon={<UploadOutlined aria-hidden />}>{t('audit.import.' + kind)}</Button>
                </Upload>
                <Typography.Text type="secondary">
                  {status?.geo[kind] || t('audit.noDatabase')}
                </Typography.Text>
              </Space>
            ))}
          </Space>
          <Descriptions
            size="small"
            column={1}
            bordered
            className="audit-diagnostics"
            items={[
              {
                key: 'observed',
                label: t('audit.lastCollected'),
                children: at(status?.lastObserved || 0),
              },
              { key: 'parse', label: t('audit.parseErrors'), children: status?.parseErrors || 0 },
              { key: 'gaps', label: t('audit.gaps'), children: status?.gaps || 0 },
              {
                key: 'usage',
                label: t('audit.usageErrors'),
                children: status?.usageWriteFailures || 0,
              },
              {
                key: 'backlog',
                label: t('audit.backlog'),
                children: bytes(status?.backlogBytes || 0),
              },
              {
                key: 'size',
                label: t('audit.databaseSize'),
                children: bytes(status?.databaseBytes || 0),
              },
              {
                key: 'prune',
                label: t('audit.pendingDelete'),
                children: status?.pendingDelete || 0,
              },
            ]}
          />
          <Button
            className="audit-diagnostics"
            onClick={() =>
              modal.confirm({
                title: t('audit.pruneConfirm'),
                content: t('audit.pruneHelp'),
                onOk: async () => {
                  const r = await HttpUtil.post(
                    path + '/prune',
                    { confirm: true },
                    { headers: { 'Content-Type': 'application/json' }, silent: true },
                  );
                  if (!r.success) {
                    toast.error(r.msg || t('audit.saveFailed'));
                    return;
                  }
                  await load();
                },
              })
            }
          >
            {t('audit.prune')}
          </Button>
        </Col>
      </Row>
    </Card>
  );
  return (
    <ConfigProvider theme={antdThemeConfig}>
      {toastHolder}
      {modalHolder}
      <Layout>
        <AppSidebar />
        <Layout className="content-shell">
          <Layout.Content id="content-layout" className="content-area audit-page">
            <PanelPageHeading />
            <div className="audit-toolbar">
              <Typography.Paragraph type="secondary">{t('audit.summaryText')}</Typography.Paragraph>
              <Space wrap>
                <Switch aria-label={t('audit.autoRefresh')} checked={auto} onChange={setAuto} />
                <span>{t('audit.autoRefresh')}</span>
                <Button icon={<ReloadOutlined aria-hidden />} onClick={refresh} loading={loading}>
                  {t('audit.refresh')}
                </Button>
              </Space>
            </div>
            {error && (
              <Alert type="error" showIcon title={t('audit.loadFailed')} description={error} />
            )}
            <Alert
              type={status?.config.enabled ? 'info' : 'warning'}
              showIcon
              title={status?.config.enabled ? t('audit.collecting') : t('audit.disabled')}
              description={t('audit.coverage')}
            />
            {status && (!status.logEnabled || status.logMasked || status.logError) && (
              <Alert
                type={status.logError ? 'error' : 'warning'}
                showIcon
                title={t(
                  status.logError
                    ? 'audit.logConfigError'
                    : !status.logEnabled
                      ? 'audit.logDisabled'
                      : 'audit.logMasked',
                )}
                description={status.logError || t('audit.logHelp')}
                action={
                  <Button
                    onClick={configureLog}
                    loading={repairing}
                    disabled={!status.templateRevision}
                  >
                    {t('audit.configureLog')}
                  </Button>
                }
              />
            )}
            {((status?.error && status.logEnabled && !status.logError) ||
              (status?.usageWriteFailures || 0) > 0) && (
              <Alert
                type="error"
                showIcon
                title={t('audit.collectionError')}
                description={status?.error || t('audit.usageErrors')}
              />
            )}
            {((status?.gaps || 0) > 0 || (status?.parseErrors || 0) > 0) && (
              <Alert
                type="warning"
                showIcon
                title={t('audit.incomplete')}
                description={t('audit.gapHelp')}
              />
            )}
            <Row gutter={[12, 12]} className="audit-stats">
              {[
                [t('audit.records'), total],
                [t('audit.uniqueIps'), unique],
                [t('audit.accountUp'), usageAvailable ? bytes(totals.up) : '—'],
                [t('audit.accountDown'), usageAvailable ? bytes(totals.down) : '—'],
              ].map(([label, value]) => (
                <Col xs={12} lg={6} key={String(label)}>
                  <Card size="small">
                    <Statistic title={label} value={value} />
                  </Card>
                </Col>
              ))}
            </Row>
            <Tabs
              activeKey={tab}
              onChange={setTab}
              items={[
                { key: 'events', label: t('audit.access'), children: access },
                { key: 'clients', label: t('audit.clients'), children: accounts },
                { key: 'usage', label: t('audit.usage'), children: usageView },
                {
                  key: 'settings',
                  label: t('audit.settings'),
                  children: settings,
                  forceRender: true,
                },
              ]}
            />
          </Layout.Content>
        </Layout>
      </Layout>
      <Drawer
        open={!!detail}
        onClose={() => setDetail(null)}
        title={t('audit.details')}
        size="large"
      >
        {detail && (
          <Descriptions
            column={1}
            bordered
            items={[
              { key: 'time', label: t('audit.time'), children: at(detail.time) },
              {
                key: 'client',
                label: t('audit.client'),
                children: detail.email || t('audit.unattributed'),
              },
              {
                key: 'source',
                label: t('audit.source'),
                children: detail.sourceIp + (detail.sourcePort ? ':' + detail.sourcePort : ''),
              },
              { key: 'geo', label: t('audit.position'), children: geo(detail) },
              {
                key: 'asn',
                label: 'ASN',
                children: detail.asn
                  ? `AS${detail.asn} ${detail.organization}`
                  : t('audit.unknown'),
              },
              {
                key: 'target',
                label: t('audit.target'),
                children: detail.targetHost + (detail.targetPort ? ':' + detail.targetPort : ''),
              },
              {
                key: 'route',
                label: t('audit.route'),
                children: `${detail.inbound} → ${detail.outbound}`,
              },
              { key: 'usage', label: t('audit.connectionUsage'), children: t('audit.coreMissing') },
              { key: 'end', label: t('audit.endTime'), children: t('audit.coreMissing') },
              { key: 'observed', label: t('audit.lastCollected'), children: at(detail.observedAt) },
              {
                key: 'db',
                label: t('audit.positionDB'),
                children: detail.geoVersion || t('audit.unknown'),
              },
            ]}
          />
        )}
      </Drawer>
    </ConfigProvider>
  );
}
