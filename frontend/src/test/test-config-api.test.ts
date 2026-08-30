import { afterEach, describe, expect, it, vi } from 'vitest';

import {
  createTestConfigBatch,
  listTestConfigClients,
  TEST_CONFIG_JSON_OPTIONS,
} from '@/api/test-configs';
import { HttpUtil, Msg } from '@/utils';

describe('test config API', () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('always sends the nested create payload as JSON', async () => {
    const payload = { start: 1, end: 1, inboundIds: [1], client: { totalGB: 1024 } };
    const post = vi.spyOn(HttpUtil, 'post').mockResolvedValue(new Msg(true));

    await createTestConfigBatch(payload);

    expect(post).toHaveBeenCalledWith(
      '/panel/api/test-configs/create',
      payload,
      TEST_CONFIG_JSON_OPTIONS,
    );
    expect(TEST_CONFIG_JSON_OPTIONS.headers['Content-Type']).toBe('application/json');
  });

  it('loads the isolated test-client usage list silently', async () => {
    const get = vi.spyOn(HttpUtil, 'get').mockResolvedValue(new Msg(true));

    await listTestConfigClients();

    expect(get).toHaveBeenCalledWith(
      '/panel/api/test-configs/clients',
      undefined,
      { silent: true },
    );
  });
});
