import { describe, expect, it } from 'vitest';

import { TestConfigFormSchema } from '@/schemas/test-config';

const validMinimalForm = {
  start: 1,
  end: 10,
  prefix: 'test-',
  inboundIds: [1],
  totalGB: 1,
  delayedDays: 1,
  includeDirect: true,
  includeSubscription: false,
};

describe('test config form', () => {
  it('accepts the simple volume-and-days form without IP or advanced fields', () => {
    expect(TestConfigFormSchema.safeParse(validMinimalForm).success).toBe(true);
  });

  it('rejects a reversed number range', () => {
    const result = TestConfigFormSchema.safeParse({ ...validMinimalForm, start: 11, end: 10 });
    expect(result.success).toBe(false);
  });

  it('requires at least one TXT output type', () => {
    const result = TestConfigFormSchema.safeParse({
      ...validMinimalForm,
      includeDirect: false,
      includeSubscription: false,
    });
    expect(result.success).toBe(false);
  });
});
