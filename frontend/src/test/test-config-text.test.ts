import { describe, expect, it } from 'vitest';

import { formatTestConfigText } from '@/pages/test-configs/formatTestConfigText';
import type { TestConfigCreatedItem } from '@/schemas/test-config';

function item(sequence: number, links: string[], subId = `sub-${sequence}`): TestConfigCreatedItem {
  return { sequence, email: `test-${sequence}`, subId, links };
}

describe('formatTestConfigText', () => {
  it('uses a tab after each number and one blank line between numbered items', () => {
    expect(formatTestConfigText([
      item(1, ['vless://one']),
      item(2, ['vless://two']),
    ], {
      includeDirect: true,
      includeSubscription: false,
      subscriptionBase: '',
    })).toBe('1\tvless://one\n\n2\tvless://two\n');
  });

  it('uses exactly one blank line between configs from different servers', () => {
    expect(formatTestConfigText([
      item(1, ['vless://server-one', 'vmess://server-two']),
      item(2, ['trojan://server-one', 'ss://server-two']),
    ], {
      includeDirect: true,
      includeSubscription: false,
      subscriptionBase: '',
    })).toBe(
      '1\tvless://server-one\n\nvmess://server-two\n\n' +
      '2\ttrojan://server-one\n\nss://server-two\n',
    );
  });

  it('can append a subscription link without adding separators or labels', () => {
    expect(formatTestConfigText([item(7, ['vless://direct'], 'abc')], {
      includeDirect: true,
      includeSubscription: true,
      subscriptionBase: 'https://example.com/sub/',
    })).toBe('7\tvless://direct\n\nhttps://example.com/sub/abc\n');
  });

  it('omits blank links and returns an empty string when no output is selected', () => {
    expect(formatTestConfigText([item(1, [' ', 'vless://ok'])], {
      includeDirect: true,
      includeSubscription: false,
      subscriptionBase: '',
    })).toBe('1\tvless://ok\n');
    expect(formatTestConfigText([item(1, ['vless://ignored'])], {
      includeDirect: false,
      includeSubscription: false,
      subscriptionBase: '',
    })).toBe('');
  });
});
