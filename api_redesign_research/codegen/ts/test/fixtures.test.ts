import { readFileSync } from 'node:fs';
import { strict as assert } from 'node:assert';
import type { components } from '../gen/schema';
const manifest: {file:string;schema:keyof components['schemas'];expectation:string}[] = JSON.parse(readFileSync('../fixtures/manifest.json','utf8'));
assert.ok(readFileSync('gen/schema.d.ts','utf8').includes('TrackMetadataPatchNullable'));
function knownEvent(value:unknown):boolean {
 if(typeof value!=='object'||value===null)return false;
 const kind=(value as {kind?:unknown}).kind;
 return kind==='queue.changed'||kind==='job.progressed';
}
let accepted=0, invalidParsed=0, unknown=0;
for(const f of manifest){
 const value:unknown=JSON.parse(readFileSync('../fixtures/'+f.file,'utf8'));
 assert.deepEqual(JSON.parse(JSON.stringify(value)),value,f.file);
 if(f.expectation==='reject'){invalidParsed++;continue;} // Type generation provides no runtime validation.
 if(f.schema==='EventEnvelope') assert.equal(knownEvent((value as {payload:unknown}).payload),f.expectation!=='acceptUnknown',f.file);
 if(f.expectation==='acceptUnknown')unknown++;else accepted++;
}
assert.ok(invalidParsed>0);assert.equal(unknown,1);
console.log(`TestFixtures: accept=${accepted}, invalid JSON parsed without validation=${invalidParsed}, detected unknown=${unknown}`);
let patchCases=0;
for(const f of manifest.filter(f=>f.schema.startsWith('TrackMetadataPatch')&&f.expectation==='accept')){
 const value=JSON.parse(readFileSync('../fixtures/'+f.file,'utf8')) as Record<string,unknown>;
 for(const field of ['title','albumId','durationSeconds']){
  const present=Object.hasOwn(value,field);
  if(!present){assert.equal(value[field],undefined);continue;}
  assert.notEqual(value[field],undefined);
  if(f.schema==='TrackMetadataPatchActions'){
   const action=value[field] as {kind:string;value?:unknown};
   assert.ok(action.kind==='set'||action.kind==='clear');
   assert.equal(Object.hasOwn(action,'value'),action.kind==='set');
  }
 }
 patchCases++;
}
console.log(`TestPatchTriState: ${patchCases} fixture cases`);
const missing=JSON.parse(readFileSync('../fixtures/invalid/Track.missing-discriminator.json','utf8'));
assert.equal(missing.source.kind,undefined);
console.log('TestUnsupportedRuntimeValidation: missing discriminator parses; generated types perform no checks');
