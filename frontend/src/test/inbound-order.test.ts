import { describe, expect, it } from 'vitest';

import { inboundOrderChanged, moveInboundToIndex } from '@/pages/inbounds/list/order';

const rows = [{ id: 10 }, { id: 20 }, { id: 30 }, { id: 40 }];

describe('inbound order helpers', () => {
  it('moves an inbound directly to any requested position', () => {
    expect(moveInboundToIndex(rows, 30, 0).map((row) => row.id)).toEqual([30, 10, 20, 40]);
    expect(moveInboundToIndex(rows, 20, 3).map((row) => row.id)).toEqual([10, 30, 40, 20]);
  });

  it('clamps positions and leaves unknown ids unchanged', () => {
    expect(moveInboundToIndex(rows, 10, 99).map((row) => row.id)).toEqual([20, 30, 40, 10]);
    expect(moveInboundToIndex(rows, 999, 0)).toEqual(rows);
  });

  it('detects whether the draft order changed', () => {
    expect(inboundOrderChanged(rows, [...rows])).toBe(false);
    expect(inboundOrderChanged(rows, moveInboundToIndex(rows, 20, 0))).toBe(true);
    expect(inboundOrderChanged(rows, rows.slice(0, 3))).toBe(true);
  });
});
