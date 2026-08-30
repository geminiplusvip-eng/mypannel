import { useCallback, useEffect, useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import {
  Alert,
  Button,
  Card,
  Col,
  Empty,
  Form,
  Input,
  InputNumber,
  List,
  Popconfirm,
  Progress,
  Row,
  Select,
  Space,
  Statistic,
  Switch,
  Table,
  Tag,
  Tooltip,
  Typography,
  message,
  type TableColumnsType,
} from 'antd';
import {
  CalendarOutlined,
  CopyOutlined,
  DeleteOutlined,
  DownloadOutlined,
  EyeOutlined,
  ExperimentOutlined,
  FileTextOutlined,
  HddOutlined,
  ReloadOutlined,
  SearchOutlined,
  ThunderboltOutlined,
} from '@ant-design/icons';

import { useInboundOptions } from '@/api/queries/useInboundOptions';
import { useNodesQuery } from '@/api/queries/useNodesQuery';
import { useAllSettings } from '@/api/queries/useAllSettings';
import {
  createTestConfigBatch,
  deleteTestConfigBatch,
  getTestConfigBatch,
  listTestConfigBatches,
  listTestConfigClients,
} from '@/api/test-configs';
import { SelectAllClearButtons } from '@/components/form';
import { formatInboundLabel } from '@/lib/inbounds/label';
import {
  TestConfigCreateResultSchema,
  TestConfigBatchListSchema,
  TestConfigClientListSchema,
  TestConfigDeleteResultSchema,
  TestConfigFormSchema,
  type TestConfigCreateResult,
  type TestConfigBatchSummary,
  type TestConfigClient,
  type TestConfigFormValues,
} from '@/schemas/test-config';
import { SizeFormatter } from '@/utils';
import { parseMsg } from '@/utils/zodValidate';
import { formatTestConfigText } from './formatTestConfigText';
import './TestConfigsPage.css';

const MULTI_CLIENT_PROTOCOLS = new Set([
  'shadowsocks', 'vless', 'vmess', 'trojan', 'hysteria', 'wireguard',
]);
const EMPTY_INBOUND_IDS: number[] = [];
const ONE_DAY_MS = 86_400_000;

type PageFormValues = TestConfigFormValues;

const INITIAL_VALUES: PageFormValues = {
  start: 1,
  end: 10,
  prefix: 'test-',
  inboundIds: [],
  totalGB: 1,
  delayedDays: 1,
  includeDirect: true,
  includeSubscription: false,
};

function safeFilenamePart(value: string): string {
  return value.trim().replace(/[^a-zA-Z0-9._-]+/g, '-').replace(/^-+|-+$/g, '') || 'test';
}

function downloadText(text: string, filename: string) {
  const blob = new Blob([text], { type: 'text/plain;charset=utf-8' });
  const url = URL.createObjectURL(blob);
  const anchor = document.createElement('a');
  anchor.href = url;
  anchor.download = filename;
  document.body.appendChild(anchor);
  anchor.click();
  anchor.remove();
  URL.revokeObjectURL(url);
}

export default function TestConfigsPage() {
  const { t } = useTranslation();
  const [form] = Form.useForm<PageFormValues>();
  const [messageApi, messageContextHolder] = message.useMessage();
  const inboundQuery = useInboundOptions();
  const { nodes } = useNodesQuery();
  const { allSetting } = useAllSettings();
  const [creating, setCreating] = useState(false);
  const [result, setResult] = useState<TestConfigCreateResult | null>(null);
  const [batches, setBatches] = useState<TestConfigBatchSummary[]>([]);
  const [testClients, setTestClients] = useState<TestConfigClient[]>([]);
  const [historyLoading, setHistoryLoading] = useState(false);
  const [clientsLoading, setClientsLoading] = useState(false);
  const [loadingBatchId, setLoadingBatchId] = useState('');
  const [deletingBatchId, setDeletingBatchId] = useState('');
  const [historySearch, setHistorySearch] = useState('');
  const [clientSearch, setClientSearch] = useState('');
  const [output, setOutput] = useState('');
  const selectedInboundIds = Form.useWatch('inboundIds', form) ?? EMPTY_INBOUND_IDS;
  const includeDirect = Form.useWatch('includeDirect', form) ?? true;
  const includeSubscription = Form.useWatch('includeSubscription', form) ?? false;

  const nodeNames = useMemo(
    () => new Map(nodes.map((node) => [node.id, node.name || node.remark || `${t('menu.nodes')} ${node.id}`])),
    [nodes, t],
  );

  const eligibleInbounds = useMemo(
    () => (inboundQuery.data ?? []).filter((inbound) => MULTI_CLIENT_PROTOCOLS.has(inbound.protocol || '')),
    [inboundQuery.data],
  );

  const inboundOptions = useMemo(
    () => eligibleInbounds.map((inbound) => {
      const server = inbound.nodeId
        ? nodeNames.get(inbound.nodeId) || `${t('menu.nodes')} ${inbound.nodeId}`
        : t('pages.testConfigs.localServer');
      const inboundName = formatInboundLabel(inbound.tag, inbound.remark);
      const protocol = (inbound.protocol || '').toUpperCase();
      return {
        value: inbound.id,
        label: `${server} · ${inboundName}${protocol ? ` · ${protocol}` : ''}`,
      };
    }),
    [eligibleInbounds, nodeNames, t],
  );

  const inboundLabels = useMemo(
    () => new Map(inboundOptions.map((option) => [option.value, option.label])),
    [inboundOptions],
  );

  const subscriptionBase = allSetting.subEnable ? allSetting.subURI || '' : '';
  const filteredBatches = useMemo(() => {
    const query = historySearch.trim().toLowerCase();
    if (!query) return batches;
    return batches.filter((batch) => [
      batch.prefix,
      `${batch.start}`,
      `${batch.end}`,
      `${batch.start}-${batch.end}`,
    ].some((value) => value.toLowerCase().includes(query)));
  }, [batches, historySearch]);

  const filteredTestClients = useMemo(() => {
    const query = clientSearch.trim().toLowerCase();
    if (!query) return testClients;
    return testClients.filter((client) => [
      client.email,
      client.testSequence?.toString() || '',
      ...(client.inboundIds ?? []).map((id) => inboundLabels.get(id) || ''),
    ].some((value) => value.toLowerCase().includes(query)));
  }, [clientSearch, inboundLabels, testClients]);

  const refreshBatches = useCallback(async () => {
    setHistoryLoading(true);
    try {
      const response = await listTestConfigBatches();
      if (!response?.success) return;
      const parsed = TestConfigBatchListSchema.safeParse(response.obj);
      if (parsed.success) setBatches(parsed.data);
    } finally {
      setHistoryLoading(false);
    }
  }, []);

  const refreshTestClients = useCallback(async () => {
    setClientsLoading(true);
    try {
      const response = await listTestConfigClients();
      if (!response?.success) return;
      const parsed = TestConfigClientListSchema.safeParse(response.obj);
      if (parsed.success) setTestClients(parsed.data);
    } finally {
      setClientsLoading(false);
    }
  }, []);

  useEffect(() => {
    void refreshBatches();
    void refreshTestClients();
  }, [refreshBatches, refreshTestClients]);

  const testClientColumns = useMemo<TableColumnsType<TestConfigClient>>(() => [
    {
      title: t('pages.testConfigs.clientName'),
      key: 'email',
      width: 235,
      render: (_value, client) => (
        <div className="test-client-name">
          <Typography.Text copyable={{ text: client.email }}>{client.email}</Typography.Text>
          <Typography.Text type="secondary">
            #{client.testSequence ?? '—'} · {client.createdAt ? new Date(client.createdAt).toLocaleString() : '—'}
          </Typography.Text>
        </div>
      ),
    },
    {
      title: t('pages.testConfigs.status'),
      key: 'status',
      width: 145,
      render: (_value, client) => {
        const used = (client.traffic?.up ?? 0) + (client.traffic?.down ?? 0);
        const total = client.totalGB ?? 0;
        const expired = (client.expiryTime ?? 0) > 0 && (client.expiryTime ?? 0) <= Date.now();
        const depleted = total > 0 && used >= total;
        if (!client.enable) return <Tag color="default">{t('pages.testConfigs.disabled')}</Tag>;
        if (depleted) return <Tag color="volcano">{t('pages.testConfigs.depleted')}</Tag>;
        if (expired) return <Tag color="red">{t('pages.testConfigs.expired')}</Tag>;
        if ((client.expiryTime ?? 0) < 0) return <Tag color="blue">{t('pages.testConfigs.waitingFirstUse')}</Tag>;
        return <Tag color="green">{t('pages.testConfigs.activeClient')}</Tag>;
      },
    },
    {
      title: t('pages.testConfigs.usage'),
      key: 'usage',
      width: 250,
      render: (_value, client) => {
        const used = (client.traffic?.up ?? 0) + (client.traffic?.down ?? 0);
        const total = client.totalGB ?? 0;
        const percent = total > 0 ? Math.min(100, Math.round((used / total) * 100)) : 0;
        return (
          <div className="test-client-usage">
            <Progress percent={percent} size="small" showInfo={total > 0} status={percent >= 100 ? 'exception' : 'active'} />
            <Typography.Text type="secondary">
              {SizeFormatter.sizeFormat(used)} / {total > 0 ? SizeFormatter.sizeFormat(total) : '∞'}
            </Typography.Text>
          </div>
        );
      },
    },
    {
      title: t('pages.testConfigs.remainingTraffic'),
      key: 'remaining',
      width: 150,
      render: (_value, client) => {
        const total = client.totalGB ?? 0;
        if (total <= 0) return <Tag color="purple">∞</Tag>;
        const used = (client.traffic?.up ?? 0) + (client.traffic?.down ?? 0);
        const remaining = Math.max(0, total - used);
        return <Tag color={remaining > 0 ? 'cyan' : 'red'}>{SizeFormatter.sizeFormat(remaining)}</Tag>;
      },
    },
    {
      title: t('pages.testConfigs.expiry'),
      key: 'expiry',
      width: 190,
      render: (_value, client) => {
        const expiry = client.expiryTime ?? 0;
        if (expiry === 0) return <Tag color="purple">∞</Tag>;
        if (expiry < 0) {
          const days = Math.round(Math.abs(expiry) / ONE_DAY_MS);
          return <Tag color="blue">{t('pages.testConfigs.startsOnFirstUse', { days })}</Tag>;
        }
        const days = Math.max(0, Math.ceil((expiry - Date.now()) / ONE_DAY_MS));
        return <Tag color={days > 3 ? 'green' : days > 0 ? 'orange' : 'red'}>{t('pages.testConfigs.daysRemaining', { days })}</Tag>;
      },
    },
    {
      title: t('pages.testConfigs.attachedServers'),
      key: 'servers',
      width: 280,
      render: (_value, client) => {
        const ids = client.inboundIds ?? [];
        return (
          <Space size={[4, 4]} wrap>
            {ids.slice(0, 2).map((id) => <Tag key={id}>{inboundLabels.get(id) || `#${id}`}</Tag>)}
            {ids.length > 2 && <Tag>+{ids.length - 2}</Tag>}
          </Space>
        );
      },
    },
    {
      title: t('pages.testConfigs.lastOnline'),
      key: 'lastOnline',
      width: 180,
      render: (_value, client) => client.traffic?.lastOnline
        ? new Date(client.traffic.lastOnline).toLocaleString()
        : <Typography.Text type="secondary">{t('pages.testConfigs.neverOnline')}</Typography.Text>,
    },
  ], [inboundLabels, t]);

  const formatOutput = useCallback((batchResult: TestConfigCreateResult) => formatTestConfigText(
    batchResult.created,
    { includeDirect, includeSubscription, subscriptionBase },
  ), [includeDirect, includeSubscription, subscriptionBase]);

  useEffect(() => {
    setOutput(result ? formatOutput(result) : '');
  }, [formatOutput, result]);

  async function fetchBatch(batchId: string): Promise<TestConfigCreateResult> {
    const response = await getTestConfigBatch(batchId);
    if (!response?.success) throw new Error(response?.msg || t('somethingWentWrong'));
    const parsed = parseMsg(response, TestConfigCreateResultSchema, 'test-configs/batch');
    if (!parsed.obj) throw new Error(t('somethingWentWrong'));
    return parsed.obj;
  }

  async function loadBatch(batchId: string) {
    setLoadingBatchId(batchId);
    try {
      setResult(await fetchBatch(batchId));
      document.querySelector('.test-configs-result-card')?.scrollIntoView({ behavior: 'smooth', block: 'start' });
    } catch (error) {
      messageApi.error(error instanceof Error ? error.message : t('somethingWentWrong'));
    } finally {
      setLoadingBatchId('');
    }
  }

  async function createBatch(values: PageFormValues) {
    const normalized = TestConfigFormSchema.safeParse(values);
    if (!normalized.success) {
      const issue = normalized.error.issues[0];
      messageApi.error(t(issue?.message ?? 'somethingWentWrong'));
      return;
    }
    if (normalized.data.includeSubscription && !subscriptionBase) {
      messageApi.error(t('pages.testConfigs.subscriptionDisabled'));
      return;
    }

    setCreating(true);
    try {
      const response = await createTestConfigBatch({
        start: normalized.data.start,
        end: normalized.data.end,
        prefix: normalized.data.prefix,
        inboundIds: normalized.data.inboundIds,
        includeDirect: normalized.data.includeDirect,
        client: {
          totalGB: Math.round(normalized.data.totalGB * SizeFormatter.ONE_GB),
          expiryTime: -ONE_DAY_MS * normalized.data.delayedDays,
          limitIp: 0,
          reset: 0,
          flow: '',
          comment: '',
          enable: true,
        },
      });
      if (!response?.success) throw new Error(response?.msg || t('somethingWentWrong'));
      const parsed = parseMsg(response, TestConfigCreateResultSchema, 'test-configs/create');
      if (!parsed.obj) throw new Error(t('somethingWentWrong'));
      setResult(parsed.obj);
      await Promise.all([refreshBatches(), refreshTestClients()]);
      const skipped = parsed.obj.skipped?.length ?? 0;
      if (parsed.obj.created.length === 0 && skipped > 0) {
        messageApi.error(t('pages.testConfigs.duplicateBatch'));
      } else if (skipped > 0) {
        messageApi.warning(t('pages.testConfigs.createdPartial'));
      } else {
        messageApi.success(t('pages.testConfigs.createdSuccess'));
      }
    } catch (error) {
      messageApi.error(error instanceof Error ? error.message : t('somethingWentWrong'));
    } finally {
      setCreating(false);
    }
  }

  async function copyOutput() {
    try {
      await navigator.clipboard.writeText(output);
      messageApi.success(t('copied'));
    } catch {
      messageApi.error(t('somethingWentWrong'));
    }
  }

  function currentDownloadName() {
    const batch = batches.find((item) => item.batchId === result?.batchId);
    if (!batch) return `test-configs-${result?.batchId || Date.now()}.txt`;
    return `test-configs-${safeFilenamePart(batch.prefix)}-${batch.start}-${batch.end}.txt`;
  }

  function downloadOutput() {
    if (output) downloadText(output, currentDownloadName());
  }

  async function downloadBatch(batch: TestConfigBatchSummary) {
    setLoadingBatchId(batch.batchId);
    try {
      const batchResult = await fetchBatch(batch.batchId);
      const batchOutput = formatOutput(batchResult);
      if (!batchOutput) {
        messageApi.error(t('pages.testConfigs.outputRequired'));
        return;
      }
      downloadText(batchOutput, `test-configs-${safeFilenamePart(batch.prefix)}-${batch.start}-${batch.end}.txt`);
      messageApi.success(t('pages.testConfigs.downloadReady'));
    } catch (error) {
      messageApi.error(error instanceof Error ? error.message : t('somethingWentWrong'));
    } finally {
      setLoadingBatchId('');
    }
  }

  async function deleteBatch(batchId: string) {
    setDeletingBatchId(batchId);
    try {
      const response = await deleteTestConfigBatch(batchId);
      if (!response?.success) throw new Error(response?.msg || t('somethingWentWrong'));
      parseMsg(response, TestConfigDeleteResultSchema, 'test-configs/delete');
      if (result?.batchId === batchId) {
        setResult(null);
        setOutput('');
      }
      await Promise.all([refreshBatches(), refreshTestClients()]);
      messageApi.success(t('pages.testConfigs.deletedSuccess'));
    } catch (error) {
      messageApi.error(error instanceof Error ? error.message : t('somethingWentWrong'));
    } finally {
      setDeletingBatchId('');
    }
  }

  return (
    <div className="test-configs-page">
      {messageContextHolder}
      <div className="test-configs-heading">
        <div className="test-configs-icon"><ExperimentOutlined /></div>
        <div>
          <Typography.Title level={2}>{t('pages.testConfigs.title')}</Typography.Title>
          <Typography.Text type="secondary">{t('pages.testConfigs.subtitle')}</Typography.Text>
        </div>
      </div>

      <Row gutter={[16, 16]} align="top">
        <Col xs={24} xl={14}>
          <Card title={t('pages.testConfigs.formTitle')} className="test-configs-form-card">
            <Form<PageFormValues>
              form={form}
              layout="vertical"
              initialValues={INITIAL_VALUES}
              onFinish={createBatch}
            >
              <Row gutter={16}>
                <Col xs={24} md={8}>
                  <Form.Item name="start" label={t('pages.testConfigs.start')} required>
                    <InputNumber min={1} max={1000000} style={{ width: '100%' }} />
                  </Form.Item>
                </Col>
                <Col xs={24} md={8}>
                  <Form.Item name="end" label={t('pages.testConfigs.end')} required>
                    <InputNumber min={1} max={1000999} style={{ width: '100%' }} />
                  </Form.Item>
                </Col>
                <Col xs={24} md={8}>
                  <Form.Item name="prefix" label={t('pages.testConfigs.prefix')} required>
                    <Input dir="ltr" />
                  </Form.Item>
                </Col>
              </Row>

              <Alert className="test-configs-prefix-hint" type="info" showIcon title={t('pages.testConfigs.prefixHint')} />

              <Form.Item label={t('pages.testConfigs.servers')} required>
                <SelectAllClearButtons
                  options={inboundOptions}
                  value={selectedInboundIds}
                  onChange={(value) => form.setFieldValue('inboundIds', value)}
                />
                <Form.Item name="inboundIds" noStyle>
                  <Select
                    mode="multiple"
                    options={inboundOptions}
                    loading={inboundQuery.isFetching}
                    placeholder={t('pages.testConfigs.selectServers')}
                    maxTagCount="responsive"
                    showSearch={{
                      filterOption: (input, option) => String(option?.label || '').toLowerCase().includes(input.toLowerCase()),
                    }}
                  />
                </Form.Item>
              </Form.Item>

              <Row gutter={16}>
                <Col xs={24} md={12}>
                  <Form.Item name="totalGB" label={t('pages.clients.totalGB')}>
                    <InputNumber min={0} step={1} style={{ width: '100%' }} />
                  </Form.Item>
                </Col>
                <Col xs={24} md={12}>
                  <Form.Item name="delayedDays" label={t('pages.clients.expireDays')}>
                    <InputNumber min={0} style={{ width: '100%' }} />
                  </Form.Item>
                </Col>
              </Row>

              <Card size="small" title={t('pages.testConfigs.outputSettings')} className="test-configs-output-options">
                <Row gutter={[16, 8]}>
                  <Col xs={24} md={12}>
                    <Form.Item name="includeDirect" valuePropName="checked" noStyle><Switch /></Form.Item>
                    <span>{t('pages.testConfigs.directConfigs')}</span>
                  </Col>
                  <Col xs={24} md={12}>
                    <Form.Item name="includeSubscription" valuePropName="checked" noStyle><Switch /></Form.Item>
                    <span>{t('pages.testConfigs.subscriptionLinks')}</span>
                  </Col>
                </Row>
                {!includeDirect && !includeSubscription && (
                  <Alert type="warning" showIcon title={t('pages.testConfigs.outputRequired')} />
                )}
              </Card>

              <Button
                type="primary"
                size="large"
                htmlType="submit"
                loading={creating}
                icon={<ThunderboltOutlined />}
                block
                className="test-configs-submit"
              >
                {t('pages.testConfigs.create')}
              </Button>
            </Form>
          </Card>
        </Col>

        <Col xs={24} xl={10}>
          <Card title={t('pages.testConfigs.resultTitle')} className="test-configs-result-card">
            {!result && (
              <div className="test-configs-empty">
                <ExperimentOutlined />
                <Typography.Text type="secondary">{t('pages.testConfigs.emptyResult')}</Typography.Text>
              </div>
            )}
            {result && (
              <>
                <Row gutter={12}>
                  <Col span={8}><Statistic title={t('pages.testConfigs.requested')} value={result.requested} /></Col>
                  <Col span={8}><Statistic title={t('pages.testConfigs.created')} value={result.created.length} valueStyle={{ color: '#19a974' }} /></Col>
                  <Col span={8}><Statistic title={t('pages.testConfigs.failed')} value={result.skipped?.length ?? 0} valueStyle={{ color: '#d84a4a' }} /></Col>
                </Row>

                {(result.skipped?.length ?? 0) > 0 && (
                  <Alert
                    type="warning"
                    showIcon
                    title={t('pages.testConfigs.failedDetails')}
                    description={result.skipped?.slice(0, 5).map((row) => `${row.email}: ${row.reason}`).join('\n')}
                  />
                )}

                <Input.TextArea
                  value={output}
                  readOnly
                  autoSize={{ minRows: 14, maxRows: 24 }}
                  className="test-configs-preview"
                  aria-label={t('pages.testConfigs.txtPreview')}
                />

                <Space wrap className="test-configs-actions">
                  <Button icon={<CopyOutlined />} disabled={!output} onClick={copyOutput}>{t('copy')}</Button>
                  <Button type="primary" icon={<DownloadOutlined />} disabled={!output} onClick={downloadOutput}>{t('download')}</Button>
                  <Popconfirm
                    title={t('pages.testConfigs.deleteConfirm')}
                    onConfirm={() => void deleteBatch(result.batchId)}
                    okButtonProps={{ danger: true }}
                  >
                    <Button danger icon={<DeleteOutlined />} loading={deletingBatchId === result.batchId}>
                      {t('pages.testConfigs.deleteBatch')}
                    </Button>
                  </Popconfirm>
                </Space>
              </>
            )}
          </Card>
        </Col>
      </Row>

      <Card className="test-configs-library" bordered={false}>
        <div className="test-configs-library-head">
          <div className="test-configs-library-title">
            <div className="test-configs-library-icon"><FileTextOutlined /></div>
            <div>
              <Space size={8} wrap>
                <Typography.Title level={3}>{t('pages.testConfigs.historyTitle')}</Typography.Title>
                <Tag color="cyan">{batches.length}</Tag>
              </Space>
              <Typography.Text type="secondary">{t('pages.testConfigs.historySubtitle')}</Typography.Text>
            </div>
          </div>
          <Space wrap>
            <Input
              allowClear
              value={historySearch}
              onChange={(event) => setHistorySearch(event.target.value)}
              prefix={<SearchOutlined />}
              placeholder={t('pages.testConfigs.searchHistory')}
              className="test-configs-history-search"
            />
            <Tooltip title={t('refresh')}>
              <Button icon={<ReloadOutlined />} loading={historyLoading} onClick={() => void refreshBatches()} />
            </Tooltip>
          </Space>
        </div>

        <List
          loading={historyLoading && batches.length === 0}
          dataSource={filteredBatches}
          locale={{ emptyText: <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description={t('pages.testConfigs.noHistory')} /> }}
          pagination={filteredBatches.length > 8 ? { pageSize: 8, hideOnSinglePage: true } : false}
          grid={{ gutter: 16, xs: 1, sm: 1, md: 2, xl: 3, xxl: 4 }}
          renderItem={(batch) => {
            const isActive = result?.batchId === batch.batchId;
            const durationDays = batch.expiryTime < 0 ? Math.round(Math.abs(batch.expiryTime) / ONE_DAY_MS) : 0;
            const trafficGB = batch.totalGB / SizeFormatter.ONE_GB;
            return (
              <List.Item key={batch.batchId}>
                <div className={`test-configs-batch-card${isActive ? ' is-active' : ''}`}>
                  <div className="test-configs-batch-top">
                    <div className="test-configs-batch-identity">
                      <Typography.Text className="test-configs-batch-prefix" ellipsis={{ tooltip: batch.prefix }}>
                        {batch.prefix}
                      </Typography.Text>
                      <div className="test-configs-batch-date">
                        <CalendarOutlined /> {new Date(batch.createdAt).toLocaleString()}
                      </div>
                    </div>
                    {isActive && <Tag color="success">{t('pages.testConfigs.active')}</Tag>}
                  </div>

                  <div className="test-configs-range">
                    <span>{t('pages.testConfigs.range')}</span>
                    <strong>{batch.start.toLocaleString()} <small>—</small> {batch.end.toLocaleString()}</strong>
                  </div>

                  <div className="test-configs-batch-meta">
                    <span><b>{batch.count}</b>{t('pages.testConfigs.configsUnit')}</span>
                    <span><b>{trafficGB.toLocaleString()}</b> GB</span>
                    <span><b>{durationDays.toLocaleString()}</b>{t('pages.testConfigs.daysUnit')}</span>
                  </div>

                  <Space.Compact block className="test-configs-batch-actions">
                    <Button
                      icon={<EyeOutlined />}
                      loading={loadingBatchId === batch.batchId}
                      onClick={() => void loadBatch(batch.batchId)}
                    >
                      {t('pages.testConfigs.view')}
                    </Button>
                    <Button
                      type="primary"
                      ghost
                      icon={<DownloadOutlined />}
                      loading={loadingBatchId === batch.batchId}
                      onClick={() => void downloadBatch(batch)}
                    >
                      {t('pages.testConfigs.downloadTxt')}
                    </Button>
                    <Popconfirm
                      title={t('pages.testConfigs.deleteConfirm')}
                      onConfirm={() => void deleteBatch(batch.batchId)}
                      okButtonProps={{ danger: true }}
                    >
                      <Button
                        danger
                        aria-label={t('pages.testConfigs.deleteBatch')}
                        icon={<DeleteOutlined />}
                        loading={deletingBatchId === batch.batchId}
                      />
                    </Popconfirm>
                  </Space.Compact>
                </div>
              </List.Item>
            );
          }}
        />
      </Card>

      <Card className="test-configs-clients" bordered={false}>
        <div className="test-configs-clients-head">
          <div className="test-configs-clients-title">
            <div className="test-configs-clients-icon"><HddOutlined /></div>
            <div>
              <Space size={8} wrap>
                <Typography.Title level={3}>{t('pages.testConfigs.clientsTitle')}</Typography.Title>
                <Tag color="green">{testClients.length}</Tag>
              </Space>
              <Typography.Text type="secondary">{t('pages.testConfigs.clientsSubtitle')}</Typography.Text>
            </div>
          </div>
          <Space wrap>
            <Input
              allowClear
              value={clientSearch}
              onChange={(event) => setClientSearch(event.target.value)}
              prefix={<SearchOutlined />}
              placeholder={t('pages.testConfigs.searchClients')}
              className="test-configs-client-search"
            />
            <Tooltip title={t('refresh')}>
              <Button icon={<ReloadOutlined />} loading={clientsLoading} onClick={() => void refreshTestClients()} />
            </Tooltip>
          </Space>
        </div>

        <Table<TestConfigClient>
          rowKey={(client) => client.id?.toString() || client.email}
          columns={testClientColumns}
          dataSource={filteredTestClients}
          loading={clientsLoading}
          locale={{ emptyText: <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description={t('pages.testConfigs.noTestClients')} /> }}
          pagination={{ pageSize: 15, showSizeChanger: true, pageSizeOptions: [15, 30, 50, 100], hideOnSinglePage: true }}
          scroll={{ x: 1430 }}
          size="middle"
        />
      </Card>
    </div>
  );
}
