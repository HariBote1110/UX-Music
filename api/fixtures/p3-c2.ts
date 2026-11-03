import assert from 'node:assert/strict';
import fs from 'node:fs';
import type { components } from '../generated/ts/schema';
type Schemas = components['schemas'];
const typedFixtures: Record<string, unknown> = {
  "union-JobItemResult-5.json": {"kind": "libraryItemResult", "trackId": "track_test", "action": "added"} satisfies Schemas["JobItemResult"],
  "union-JobItemResult-6.json": {"kind": "artworkImportItemResult", "artworkId": "art_test", "assetId": "asset_test", "sha256": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "byteSize": "12", "mediaType": "image/png"} satisfies Schemas["JobItemResult"],
  "union-JobItemResult-7.json": {"kind": "discTrackItemResult", "trackNumber": 1, "title": "Track"} satisfies Schemas["JobItemResult"],
  "union-JobItemResult-8.json": {"kind": "mtpPlanItemResult", "entryId": "entry_test", "unmatchedReason": "noLibraryMatch"} satisfies Schemas["JobItemResult"],
  "union-JobItemResult-9.json": {"kind": "mtpEntryItemResult", "entryId": "entry_test"} satisfies Schemas["JobItemResult"],
  "union-JobItemResult-10.json": {"kind": "discoveryItemResult", "candidate": {"deviceId": "dev_test", "displayName": "Test", "roles": ["host"]}} satisfies Schemas["JobItemResult"],
  "union-JobItemResult-11.json": {"kind": "peerPairingItemResult", "deviceId": "dev_test"} satisfies Schemas["JobItemResult"],
  "artwork-assignment-clear.json": {"kind": "artworkAssignmentResult", "albumId": "album_test"} satisfies Schemas["ArtworkAssignmentResult"],
};
const rows = JSON.parse(fs.readFileSync('../../../api/fixtures/manifest-p3-c2.json', 'utf8')) as {file: string}[];
for (const row of rows) {
  const raw = JSON.parse(fs.readFileSync('../../../api/fixtures/' + row.file, 'utf8'));
  assert.deepEqual(typedFixtures[row.file], raw, row.file);
  assert.deepEqual(JSON.parse(JSON.stringify(typedFixtures[row.file])), raw, row.file);
}
console.log(`P3-C2 typed fixture checks passed: ${rows.length}`);
