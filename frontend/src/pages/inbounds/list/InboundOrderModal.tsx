import { useEffect, useMemo, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Alert, Button, Modal, Space, Tag, Tooltip } from 'antd';
import {
  ArrowDownOutlined,
  ArrowUpOutlined,
  HolderOutlined,
  VerticalAlignBottomOutlined,
  VerticalAlignTopOutlined,
} from '@ant-design/icons';

import type { NodeRecord } from '@/api/queries/useNodesQuery';
import type { DBInboundRecord } from './types';
import { inboundOrderChanged, moveInboundToIndex } from './order';

interface InboundOrderModalProps {
  open: boolean;
  inbounds: DBInboundRecord[];
  nodesById: Map<number, NodeRecord>;
  onClose: () => void;
  onSave: (ids: number[]) => Promise<boolean>;
}

export default function InboundOrderModal({
  open,
  inbounds,
  nodesById,
  onClose,
  onSave,
}: InboundOrderModalProps) {
  const { t } = useTranslation();
  const [draft, setDraft] = useState<DBInboundRecord[]>([]);
  const [draggedId, setDraggedId] = useState<number | null>(null);
  const [dropId, setDropId] = useState<number | null>(null);
  const [saving, setSaving] = useState(false);
  const wasOpenRef = useRef(false);

  useEffect(() => {
    if (open && !wasOpenRef.current) {
      setDraft([...inbounds]);
      setDraggedId(null);
      setDropId(null);
    }
    wasOpenRef.current = open;
  }, [open, inbounds]);

  const changed = useMemo(() => inboundOrderChanged(inbounds, draft), [inbounds, draft]);

  const move = (id: number, targetIndex: number) => {
    setDraft((rows) => moveInboundToIndex(rows, id, targetIndex));
  };

  const handleDrop = (targetId: number) => {
    if (draggedId == null || draggedId === targetId) {
      setDraggedId(null);
      setDropId(null);
      return;
    }
    const targetIndex = draft.findIndex((row) => row.id === targetId);
    move(draggedId, targetIndex);
    setDraggedId(null);
    setDropId(null);
  };

  const save = async () => {
    if (!changed) return;
    setSaving(true);
    try {
      const ok = await onSave(draft.map((row) => row.id));
      if (ok) onClose();
    } finally {
      setSaving(false);
    }
  };

  return (
    <Modal
      open={open}
      title={t('pages.inbounds.orderManagerTitle')}
      onCancel={onClose}
      width={760}
      destroyOnHidden
      footer={(
        <Space>
          <Button onClick={onClose} disabled={saving}>{t('cancel')}</Button>
          <Button type="primary" onClick={save} loading={saving} disabled={!changed}>
            {t('pages.inbounds.saveOrder')}
          </Button>
        </Space>
      )}
    >
      <Alert
        type="info"
        showIcon
        className="inbound-order-alert"
        title={t('pages.inbounds.orderManagerDesc')}
      />
      <div className="inbound-order-list">
        {draft.map((record, index) => {
          const nodeLabel = record.nodeId == null
            ? t('pages.inbounds.localPanel')
            : nodesById.get(record.nodeId)?.name || `node #${record.nodeId}`;
          return (
            <div
              key={record.id}
              className={[
                'inbound-order-row',
                draggedId === record.id ? 'is-dragging' : '',
                dropId === record.id && draggedId !== record.id ? 'is-drop-target' : '',
              ].filter(Boolean).join(' ')}
              draggable
              onDragStart={() => setDraggedId(record.id)}
              onDragEnd={() => { setDraggedId(null); setDropId(null); }}
              onDragOver={(event) => { event.preventDefault(); setDropId(record.id); }}
              onDrop={(event) => { event.preventDefault(); handleDrop(record.id); }}
            >
              <Tooltip title={t('pages.inbounds.dragToReorder')}>
                <HolderOutlined className="inbound-order-handle" aria-hidden />
              </Tooltip>
              <span className="inbound-order-position">{index + 1}</span>
              <div className="inbound-order-main">
                <strong>{record.remark || record.tag || `#${record.id}`}</strong>
                <span>#{record.id} · {record.protocol.toUpperCase()} · {record.port}</span>
              </div>
              <Tag className="inbound-order-node" color={record.nodeId == null ? 'default' : 'blue'}>
                {nodeLabel}
              </Tag>
              <Space size={2} className="inbound-order-actions">
                <Tooltip title={t('pages.inbounds.moveToTop')}>
                  <Button
                    type="text"
                    size="small"
                    aria-label={t('pages.inbounds.moveToTop')}
                    icon={<VerticalAlignTopOutlined />}
                    disabled={index === 0}
                    onClick={() => move(record.id, 0)}
                  />
                </Tooltip>
                <Tooltip title={t('pages.inbounds.moveUp')}>
                  <Button
                    type="text"
                    size="small"
                    aria-label={t('pages.inbounds.moveUp')}
                    icon={<ArrowUpOutlined />}
                    disabled={index === 0}
                    onClick={() => move(record.id, index - 1)}
                  />
                </Tooltip>
                <Tooltip title={t('pages.inbounds.moveDown')}>
                  <Button
                    type="text"
                    size="small"
                    aria-label={t('pages.inbounds.moveDown')}
                    icon={<ArrowDownOutlined />}
                    disabled={index === draft.length - 1}
                    onClick={() => move(record.id, index + 1)}
                  />
                </Tooltip>
                <Tooltip title={t('pages.inbounds.moveToBottom')}>
                  <Button
                    type="text"
                    size="small"
                    aria-label={t('pages.inbounds.moveToBottom')}
                    icon={<VerticalAlignBottomOutlined />}
                    disabled={index === draft.length - 1}
                    onClick={() => move(record.id, draft.length - 1)}
                  />
                </Tooltip>
              </Space>
            </div>
          );
        })}
      </div>
    </Modal>
  );
}
