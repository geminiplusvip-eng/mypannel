export interface OrderedInbound {
  id: number;
}

export function moveInboundToIndex<T extends OrderedInbound>(
  rows: readonly T[],
  id: number,
  targetIndex: number,
): T[] {
  const fromIndex = rows.findIndex((row) => row.id === id);
  if (fromIndex < 0 || rows.length < 2) return [...rows];
  const boundedTarget = Math.max(0, Math.min(rows.length - 1, targetIndex));
  if (fromIndex === boundedTarget) return [...rows];

  const next = [...rows];
  const [moved] = next.splice(fromIndex, 1);
  next.splice(boundedTarget, 0, moved);
  return next;
}

export function inboundOrderChanged(
  original: readonly OrderedInbound[],
  draft: readonly OrderedInbound[],
): boolean {
  if (original.length !== draft.length) return true;
  return original.some((row, index) => row.id !== draft[index]?.id);
}
