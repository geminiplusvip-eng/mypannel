import { HttpUtil } from '@/utils';

export const TEST_CONFIG_JSON_OPTIONS = {
  headers: { 'Content-Type': 'application/json' },
  silent: true,
} as const;

export function createTestConfigBatch(payload: unknown) {
  return HttpUtil.post('/panel/api/test-configs/create', payload, TEST_CONFIG_JSON_OPTIONS);
}

export function listTestConfigBatches() {
  return HttpUtil.get('/panel/api/test-configs/batches', undefined, { silent: true });
}

export function listTestConfigClients() {
  return HttpUtil.get('/panel/api/test-configs/clients', undefined, { silent: true });
}

export function getTestConfigBatch(batchId: string) {
  return HttpUtil.get(
    `/panel/api/test-configs/batch/${encodeURIComponent(batchId)}`,
    undefined,
    { silent: true },
  );
}

export function deleteTestConfigBatch(batchId: string) {
  return HttpUtil.post(
    `/panel/api/test-configs/delete/${encodeURIComponent(batchId)}`,
    undefined,
    { silent: true },
  );
}
