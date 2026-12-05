import { useCallback, useEffect, useState } from 'react';
import { Button, Input, Modal, Popconfirm, Space, Table, Tag, Typography, message } from 'antd';

// §7b: personal API keys. The signed-in user manages their OWN keys here;
// plaintext is shown exactly once at creation. Admins manage a user's keys
// from the Admins page (same component with a userId prop).

import { HttpUtil } from '@/utils';

export interface ApiKeyRow {
  id: number;
  name: string;
  prefix?: string;
  enabled: boolean;
  scope: string;
  createdAt: number;
  lastUsedAt?: number;
  userId?: number;
}

export default function MyApiKeys({ userId }: { userId?: number }) {
  const [rows, setRows] = useState<ApiKeyRow[]>([]);
  const [name, setName] = useState('');
  const suffix = userId ? `?userId=${userId}` : '';
  const load = useCallback(async () => {
    const msg = await HttpUtil.get<ApiKeyRow[]>(`/panel/api/apikeys/list${suffix}`);
    if (msg?.success && msg.obj) setRows(msg.obj);
  }, [suffix]);
  useEffect(() => {
    void load();
  }, [load]);
  const create = async () => {
    if (!name.trim()) return;
    const msg = await HttpUtil.post<ApiKeyRow & { token?: string }>('/panel/api/apikeys/create', {
      name: name.trim(),
      scope: 'admin',
      ...(userId ? { userId } : {}),
    });
    if (msg?.success && msg.obj?.token) {
      const plain = msg.obj.token;
      Modal.success({
        title: 'API key created — copy it now, it is shown only once',
        content: <Typography.Text copyable code>{plain}</Typography.Text>,
      });
      setName('');
      void load();
    } else {
      void message.error('failed to create key');
    }
  };
  return (
    <div>
      <Space style={{ marginBottom: 12 }}>
        <Input placeholder="key name (e.g. sales-bot)" value={name} onChange={(e) => setName(e.target.value)} style={{ width: 260 }} />
        <Button type="primary" onClick={() => void create()}>Create key</Button>
      </Space>
      <Table<ApiKeyRow>
        rowKey="id"
        size="small"
        pagination={false}
        dataSource={rows}
        columns={[
          { title: 'Name', dataIndex: 'name' },
          { title: 'Prefix', dataIndex: 'prefix', render: (v: string) => <code>{v || '—'}</code> },
          { title: 'Scope', dataIndex: 'scope' },
          {
            title: 'Last used',
            dataIndex: 'lastUsedAt',
            render: (v: number) => (v ? new Date(v * 1000).toLocaleString() : 'never'),
          },
          {
            title: 'Status',
            dataIndex: 'enabled',
            render: (v: boolean) => (v ? <Tag color="green">active</Tag> : <Tag>disabled</Tag>),
          },
          {
            title: '',
            render: (_: unknown, r: ApiKeyRow) => (
              <Popconfirm
                title="Revoke this key? It stops working immediately."
                onConfirm={async () => {
                  await HttpUtil.post(`/panel/api/apikeys/del/${r.id}${suffix}`);
                  void load();
                }}
              >
                <Button size="small" danger>Revoke</Button>
              </Popconfirm>
            ),
          },
        ]}
      />
    </div>
  );
}
