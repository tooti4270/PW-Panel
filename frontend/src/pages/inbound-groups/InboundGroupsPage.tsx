import { useCallback, useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import {
  Button,
  ConfigProvider,
  Drawer,
  Form,
  Input,
  InputNumber,
  Layout,
  Modal,
  Popconfirm,
  Select,
  Space,
  Table,
  Tag,
  Typography,
  message,
} from 'antd';
import { PlusOutlined } from '@ant-design/icons';

import { useTheme } from '@/hooks/useTheme';
import AppSidebar from '@/layouts/AppSidebar';
import { HttpUtil } from '@/utils';

// §8 Inbound Groups (black-box, PasarGuard model): super-admin management
// of inbound bundles — CRUD, inbound membership with display aliases,
// assignment, freeze/unfreeze, transfer, live pool usage. A non-super
// assignee opening this page sees only their picker: group name + alias,
// never a real remark/protocol/port. This page is deliberately separate
// from the client-label Groups page (/groups).

const GB = 1024 * 1024 * 1024;
const gb = (bytes: number) => (bytes / GB).toFixed(2);

interface GroupView {
  group: {
    id: number;
    name: string;
    note: string;
    volumeCapBytes: number;
    maxClients: number;
    frozen: boolean;
  };
  inbounds: { inboundId: number; alias: string; remark?: string }[];
  assignedUserIds: number[];
  poolClients: number;
  poolUsageBytes: number;
}

interface PickerEntry {
  groupId: number;
  groupName: string;
  inboundId: number;
  alias: string;
}

interface InboundLite {
  id: number;
  remark: string;
}

export default function InboundGroupsPage() {
  const { t } = useTranslation();
  const { antdThemeConfig } = useTheme();
  const [views, setViews] = useState<GroupView[]>([]);
  const [picker, setPicker] = useState<PickerEntry[]>([]);
  const [isSuper, setIsSuper] = useState(false);
  const [inbounds, setInbounds] = useState<InboundLite[]>([]);
  const [editing, setEditing] = useState<GroupView | null>(null);
  const [editOpen, setEditOpen] = useState(false);
  const [membersOf, setMembersOf] = useState<GroupView | null>(null);
  const [memberRows, setMemberRows] = useState<{ inboundId: number; alias: string }[]>([]);
  const [assignOf, setAssignOf] = useState<GroupView | null>(null);
  const [assignUserId, setAssignUserId] = useState<number>(0);
  const [transferOf, setTransferOf] = useState<GroupView | null>(null);
  const [transferFrom, setTransferFrom] = useState<number>(0);
  const [transferTo, setTransferTo] = useState<number>(0);
  const [form] = Form.useForm();

  const load = useCallback(async () => {
    const msg = await HttpUtil.get<GroupView[]>('/panel/api/groups/list', undefined, { silent: true });
    if (msg?.success && msg.obj) {
      setIsSuper(true);
      setViews(msg.obj);
      const ib = await HttpUtil.get<InboundLite[]>('/panel/api/inbounds/list', undefined, { silent: true });
      if (ib?.success && ib.obj) {
        setInbounds(ib.obj.map((x) => ({ id: x.id, remark: x.remark })));
      }
      return;
    }
    // Not a super admin: the page degrades to the black-box picker.
    setIsSuper(false);
    const pk = await HttpUtil.get<PickerEntry[]>('/panel/api/groups/picker', undefined, { silent: true });
    if (pk?.success && pk.obj) setPicker(pk.obj);
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const openEdit = (row: GroupView | null) => {
    setEditing(row);
    form.setFieldsValue({
      name: row?.group.name ?? '',
      note: row?.group.note ?? '',
      volumeCapGB: row ? row.group.volumeCapBytes / GB : 0,
      maxClients: row?.group.maxClients ?? 0,
    });
    setEditOpen(true);
  };

  const saveEdit = async () => {
    const v = await form.validateFields();
    const payload = {
      name: v.name,
      note: v.note ?? '',
      volumeCapBytes: Math.round((v.volumeCapGB ?? 0) * GB),
      maxClients: v.maxClients ?? 0,
    };
    const msg = editing
      ? await HttpUtil.post(`/panel/api/groups/update/${editing.group.id}`, payload)
      : await HttpUtil.post('/panel/api/groups/add', payload);
    if (msg?.success) {
      message.success(t('pages.inboundGroups.saved'));
      setEditOpen(false);
      void load();
    }
  };

  const openMembers = (row: GroupView) => {
    setMembersOf(row);
    setMemberRows(row.inbounds.map((x) => ({ inboundId: x.inboundId, alias: x.alias })));
  };

  const saveMembers = async () => {
    if (!membersOf) return;
    const msg = await HttpUtil.post(`/panel/api/groups/inbounds/${membersOf.group.id}`, {
      inbounds: memberRows.filter((r) => r.inboundId > 0),
    });
    if (msg?.success) {
      message.success(t('pages.inboundGroups.saved'));
      setMembersOf(null);
      void load();
    }
  };

  const doAssign = async (unassign: boolean) => {
    if (!assignOf || !assignUserId) return;
    const msg = await HttpUtil.post(
      `/panel/api/groups/${unassign ? 'unassign' : 'assign'}/${assignOf.group.id}`,
      { userId: assignUserId },
    );
    if (msg?.success) {
      message.success(t('pages.inboundGroups.saved'));
      setAssignOf(null);
      void load();
    }
  };

  const doTransfer = async () => {
    if (!transferOf || !transferFrom || !transferTo) return;
    const msg = await HttpUtil.post(`/panel/api/groups/transfer/${transferOf.group.id}`, {
      fromUserId: transferFrom,
      toUserId: transferTo,
    });
    if (msg?.success) {
      message.success(t('pages.inboundGroups.saved'));
      setTransferOf(null);
      void load();
    }
  };

  const doFreeze = async (row: GroupView, freeze: boolean) => {
    const msg = await HttpUtil.post(
      `/panel/api/groups/${freeze ? 'freeze' : 'unfreeze'}/${row.group.id}`,
      {},
    );
    if (msg?.success) {
      message.success(t('pages.inboundGroups.saved'));
      void load();
    }
  };

  return (
    <ConfigProvider theme={antdThemeConfig}>
      <Layout>
        <AppSidebar />
        <Layout className="content-shell">
          <Layout.Content className="content-area">
            <Space direction="vertical" size="large" style={{ width: '100%', padding: 24 }}>
              <Space style={{ justifyContent: 'space-between', width: '100%' }}>
                <Typography.Title level={3} style={{ margin: 0 }}>
                  {t('pages.inboundGroups.title')}
                </Typography.Title>
                {isSuper && (
                  <Button type="primary" icon={<PlusOutlined />} onClick={() => openEdit(null)}>
                    {t('pages.inboundGroups.add')}
                  </Button>
                )}
              </Space>

              {isSuper ? (
                <Table<GroupView>
                  rowKey={(r) => r.group.id}
                  dataSource={views}
                  pagination={false}
                  columns={[
                    { title: t('pages.inboundGroups.name'), render: (_, r) => r.group.name },
                    { title: t('pages.inboundGroups.note'), render: (_, r) => r.group.note },
                    {
                      title: t('pages.inboundGroups.volumeCap'),
                      render: (_, r) =>
                        r.group.volumeCapBytes > 0 ? `${gb(r.group.volumeCapBytes)} GB` : '∞',
                    },
                    {
                      title: t('pages.inboundGroups.maxClients'),
                      render: (_, r) => (r.group.maxClients > 0 ? r.group.maxClients : '∞'),
                    },
                    { title: t('pages.inboundGroups.poolClients'), dataIndex: 'poolClients' },
                    {
                      title: t('pages.inboundGroups.poolUsage'),
                      render: (_, r) => `${gb(r.poolUsageBytes)} GB`,
                    },
                    {
                      title: t('pages.inboundGroups.inbounds'),
                      render: (_, r) =>
                        r.inbounds.map((x) => x.alias || x.remark || `#${x.inboundId}`).join(', '),
                    },
                    {
                      title: t('pages.inboundGroups.assignees'),
                      render: (_, r) => r.assignedUserIds.join(', '),
                    },
                    {
                      title: t('pages.inboundGroups.frozen'),
                      render: (_, r) =>
                        r.group.frozen ? (
                          <Tag color="blue">{t('pages.inboundGroups.frozen')}</Tag>
                        ) : (
                          <Tag color="green">{t('pages.inboundGroups.active')}</Tag>
                        ),
                    },
                    {
                      title: t('pages.inboundGroups.actions'),
                      render: (_, r) => (
                        <Space wrap>
                          <Button size="small" onClick={() => openEdit(r)}>
                            {t('pages.inboundGroups.edit')}
                          </Button>
                          <Button size="small" onClick={() => openMembers(r)}>
                            {t('pages.inboundGroups.inbounds')}
                          </Button>
                          <Button
                            size="small"
                            onClick={() => {
                              setAssignOf(r);
                              setAssignUserId(0);
                            }}
                          >
                            {t('pages.inboundGroups.assign')}
                          </Button>
                          <Button
                            size="small"
                            onClick={() => {
                              setTransferOf(r);
                              setTransferFrom(r.assignedUserIds[0] ?? 0);
                              setTransferTo(0);
                            }}
                          >
                            {t('pages.inboundGroups.transfer')}
                          </Button>
                          {r.group.frozen ? (
                            <Button size="small" onClick={() => void doFreeze(r, false)}>
                              {t('pages.inboundGroups.unfreeze')}
                            </Button>
                          ) : (
                            <Button size="small" onClick={() => void doFreeze(r, true)}>
                              {t('pages.inboundGroups.freeze')}
                            </Button>
                          )}
                          <Popconfirm
                            title={t('pages.inboundGroups.confirmDelete')}
                            onConfirm={async () => {
                              const msg = await HttpUtil.post(`/panel/api/groups/del/${r.group.id}`, {});
                              if (msg?.success) void load();
                            }}
                          >
                            <Button size="small" danger>
                              {t('pages.inboundGroups.delete')}
                            </Button>
                          </Popconfirm>
                        </Space>
                      ),
                    },
                  ]}
                />
              ) : (
                <>
                  <Typography.Title level={4} style={{ margin: 0 }}>
                    {t('pages.inboundGroups.pickerTitle')}
                  </Typography.Title>
                  <Table<PickerEntry>
                    rowKey={(r) => `${r.groupId}-${r.inboundId}`}
                    dataSource={picker}
                    pagination={false}
                    columns={[
                      { title: t('pages.inboundGroups.group'), dataIndex: 'groupName' },
                      { title: t('pages.inboundGroups.alias'), dataIndex: 'alias' },
                    ]}
                  />
                </>
              )}
            </Space>
          </Layout.Content>
        </Layout>
      </Layout>

      <Modal
        open={editOpen}
        title={editing ? t('pages.inboundGroups.edit') : t('pages.inboundGroups.add')}
        onOk={() => void saveEdit()}
        onCancel={() => setEditOpen(false)}
      >
        <Form form={form} layout="vertical">
          <Form.Item name="name" label={t('pages.inboundGroups.name')} rules={[{ required: true }]}>
            <Input />
          </Form.Item>
          <Form.Item name="note" label={t('pages.inboundGroups.note')}>
            <Input />
          </Form.Item>
          <Form.Item name="volumeCapGB" label={t('pages.inboundGroups.volumeCap')}>
            <InputNumber min={0} style={{ width: '100%' }} />
          </Form.Item>
          <Form.Item name="maxClients" label={t('pages.inboundGroups.maxClients')}>
            <InputNumber min={0} style={{ width: '100%' }} />
          </Form.Item>
        </Form>
      </Modal>

      <Drawer
        open={!!membersOf}
        title={t('pages.inboundGroups.inbounds')}
        onClose={() => setMembersOf(null)}
        width={520}
        extra={
          <Button type="primary" onClick={() => void saveMembers()}>
            {t('pages.inboundGroups.done')}
          </Button>
        }
      >
        <Space direction="vertical" style={{ width: '100%' }}>
          {memberRows.map((row, i) => (
            <Space key={i} style={{ width: '100%' }}>
              <Select
                style={{ width: 260 }}
                value={row.inboundId || undefined}
                placeholder={t('pages.inboundGroups.inbound')}
                options={inbounds.map((x) => ({ value: x.id, label: `${x.remark} (#${x.id})` }))}
                onChange={(v) => {
                  const next = [...memberRows];
                  next[i] = { ...next[i], inboundId: v };
                  setMemberRows(next);
                }}
              />
              <Input
                style={{ width: 180 }}
                value={row.alias}
                placeholder={t('pages.inboundGroups.alias')}
                onChange={(e) => {
                  const next = [...memberRows];
                  next[i] = { ...next[i], alias: e.target.value };
                  setMemberRows(next);
                }}
              />
              <Button
                danger
                size="small"
                onClick={() => setMemberRows(memberRows.filter((_, j) => j !== i))}
              >
                {t('pages.inboundGroups.delete')}
              </Button>
            </Space>
          ))}
          <Button onClick={() => setMemberRows([...memberRows, { inboundId: 0, alias: '' }])}>
            {t('pages.inboundGroups.add')}
          </Button>
        </Space>
      </Drawer>

      <Modal
        open={!!assignOf}
        title={t('pages.inboundGroups.assign')}
        onCancel={() => setAssignOf(null)}
        footer={[
          <Button key="unassign" onClick={() => void doAssign(true)}>
            {t('pages.inboundGroups.unassign')}
          </Button>,
          <Button key="assign" type="primary" onClick={() => void doAssign(false)}>
            {t('pages.inboundGroups.assign')}
          </Button>,
        ]}
      >
        <Space>
          <Typography.Text>{t('pages.inboundGroups.userId')}</Typography.Text>
          <InputNumber min={0} value={assignUserId} onChange={(v) => setAssignUserId(v ?? 0)} />
        </Space>
      </Modal>

      <Modal
        open={!!transferOf}
        title={t('pages.inboundGroups.transfer')}
        onOk={() => void doTransfer()}
        onCancel={() => setTransferOf(null)}
      >
        <Space direction="vertical">
          <Space>
            <Typography.Text>{t('pages.inboundGroups.fromUserId')}</Typography.Text>
            <InputNumber min={0} value={transferFrom} onChange={(v) => setTransferFrom(v ?? 0)} />
          </Space>
          <Space>
            <Typography.Text>{t('pages.inboundGroups.toUserId')}</Typography.Text>
            <InputNumber min={0} value={transferTo} onChange={(v) => setTransferTo(v ?? 0)} />
          </Space>
        </Space>
      </Modal>
    </ConfigProvider>
  );
}
