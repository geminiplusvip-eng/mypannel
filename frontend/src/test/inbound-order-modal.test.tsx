import { fireEvent, render, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';

import { ThemeProvider } from '@/hooks/useTheme';
import InboundOrderModal from '@/pages/inbounds/list/InboundOrderModal';
import type { DBInboundRecord } from '@/pages/inbounds/list/types';

function inbound(id: number, remark: string, up = 0): DBInboundRecord {
  return {
    id,
    remark,
    tag: `inbound-${id}`,
    port: 10000 + id,
    protocol: 'vless',
    enable: true,
    subSortIndex: id,
    displayOrder: id,
    up,
    down: 0,
    total: 0,
    expiryTime: 0,
    _expiryTime: null,
    nodeId: null,
    settings: {},
    streamSettings: {},
  };
}

function modal(rows: DBInboundRecord[]) {
  return (
    <ThemeProvider>
      <InboundOrderModal
        open
        inbounds={rows}
        nodesById={new Map()}
        onClose={() => {}}
        onSave={vi.fn(async () => true)}
      />
    </ThemeProvider>
  );
}

describe('InboundOrderModal', () => {
  it('keeps the draft order when live inbound statistics refresh', () => {
    const initial = [inbound(1, 'first'), inbound(2, 'second')];
    const { rerender } = render(modal(initial));

    fireEvent.click(screen.getAllByRole('button', { name: 'Move up' })[1]);
    expect(screen.getByRole('button', { name: 'Save order' }).hasAttribute('disabled')).toBe(false);

    rerender(modal([inbound(1, 'first', 1234), inbound(2, 'second', 5678)]));

    const names = Array.from(document.querySelectorAll('.inbound-order-main strong'))
      .map((element) => element.textContent);
    expect(names).toEqual(['second', 'first']);
    expect(screen.getByRole('button', { name: 'Save order' }).hasAttribute('disabled')).toBe(false);
  });
});
