import type { components } from '../generated/ts/schema';
type Schemas = components['schemas'];
const transfer = {
  kind: 'syncTransferItemResult', peerDeviceId: 'dev_peer', direction: 'pull',
  imported: 2, deferred: 1, rejected: 1, pauseReason: 'peerUnreachable',
  rejections: [{ entityId: 'trk_test', code: 'permission_denied' }],
} satisfies Schemas['JobItemResult'];
const proposal = {
  kind: 'syncProposalItemResult', entityId: 'trk_test', appliedOwnerRevision: '2', cancelOutcome: 'tooLate',
} satisfies Schemas['JobItemResult'];
for (const value of [transfer, proposal]) {
  if (JSON.stringify(JSON.parse(JSON.stringify(value))) !== JSON.stringify(value)) {
    throw new Error('P3-C3 fixture round trip failed');
  }
}
