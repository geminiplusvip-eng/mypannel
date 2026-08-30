import { z } from 'zod';

import { ClientRecordSchema, hasForbiddenClientChars } from '@/schemas/client';

export const TestConfigCreatedItemSchema = z.object({
  sequence: z.number().int(),
  email: z.string(),
  subId: z.string(),
  links: z.array(z.string()).nullable().transform((value) => value ?? []),
  warning: z.string().optional(),
});

export const TestConfigCreateResultSchema = z.object({
  batchId: z.string(),
  requested: z.number().int(),
  created: z.array(TestConfigCreatedItemSchema).nullable().transform((value) => value ?? []),
  skipped: z.array(z.object({ email: z.string(), reason: z.string() })).optional(),
});

export const TestConfigDeleteResultSchema = z.object({
  deleted: z.number().int(),
});

export const TestConfigBatchSummarySchema = z.object({
  batchId: z.string(),
  prefix: z.string(),
  count: z.number().int(),
  start: z.number().int(),
  end: z.number().int(),
  totalGB: z.number(),
  expiryTime: z.number(),
  createdAt: z.number(),
});

export const TestConfigBatchListSchema = z.array(TestConfigBatchSummarySchema);

export const TestConfigClientListSchema = z.array(ClientRecordSchema);

export const TestConfigFormSchema = z.object({
  start: z.number().int().min(1),
  end: z.number().int().min(1),
  prefix: z.string().trim().min(1).refine((value) => !hasForbiddenClientChars(value)),
  inboundIds: z.array(z.number().int()).min(1),
  totalGB: z.number().min(0),
  delayedDays: z.number().int().min(0),
  includeDirect: z.boolean(),
  includeSubscription: z.boolean(),
}).superRefine((value, ctx) => {
  if (value.end < value.start) {
    ctx.addIssue({ code: 'custom', path: ['end'], message: 'pages.testConfigs.invalidRange' });
  }
  if (value.end - value.start + 1 > 1000) {
    ctx.addIssue({ code: 'custom', path: ['end'], message: 'pages.testConfigs.tooMany' });
  }
  if (!value.includeDirect && !value.includeSubscription) {
    ctx.addIssue({ code: 'custom', path: ['includeDirect'], message: 'pages.testConfigs.outputRequired' });
  }
});

export type TestConfigCreatedItem = z.infer<typeof TestConfigCreatedItemSchema>;
export type TestConfigCreateResult = z.infer<typeof TestConfigCreateResultSchema>;
export type TestConfigBatchSummary = z.infer<typeof TestConfigBatchSummarySchema>;
export type TestConfigClient = z.infer<typeof ClientRecordSchema>;
export type TestConfigFormValues = z.infer<typeof TestConfigFormSchema>;
