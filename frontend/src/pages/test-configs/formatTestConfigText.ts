import type { TestConfigCreatedItem } from '@/schemas/test-config';

export interface TestConfigTextOptions {
  includeDirect: boolean;
  includeSubscription: boolean;
  subscriptionBase: string;
}

export function formatTestConfigText(items: TestConfigCreatedItem[], options: TestConfigTextOptions): string {
  const blocks: string[] = [];
  for (const item of items) {
    const values: string[] = [];
    if (options.includeDirect) {
      values.push(...item.links.map((link) => link.trim()).filter(Boolean));
    }
    if (options.includeSubscription && options.subscriptionBase && item.subId) {
      values.push(`${options.subscriptionBase}${item.subId}`);
    }
    if (values.length === 0) continue;
    blocks.push(values
      .map((value, index) => (index === 0 ? `${item.sequence}\t${value}` : value))
      .join('\n\n'));
  }
  return blocks.length > 0 ? `${blocks.join('\n\n')}\n` : '';
}
