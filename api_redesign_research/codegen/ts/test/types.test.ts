import type { components } from '../gen/schema';
type S = components['schemas'];
type Equal<A,B> = (<T>()=>T extends A?1:2) extends (<T>()=>T extends B?1:2) ? true : false;
type Assert<T extends true> = T;
type RevisionString = Assert<Equal<S['Revision'], string>>;
type ByteSizeString = Assert<Equal<S['ByteSize'], string>>;
type PatchTitle = Assert<Equal<S['TrackMetadataPatchNullable']['title'], string|null|undefined>>;
type PatchAlbum = Assert<Equal<S['TrackMetadataPatchNullable']['albumId'], string|null|undefined>>;
type PatchDuration = Assert<Equal<S['TrackMetadataPatchNullable']['durationSeconds'], number|null|undefined>>;
const omitted: S['TrackMetadataPatchNullable'] = {};
const cleared: S['TrackMetadataPatchNullable'] = {title:null,albumId:null,durationSeconds:null};
const set: S['TrackMetadataPatchNullable'] = {title:'題',albumId:'album',durationSeconds:2};
// @ts-expect-error exactOptionalPropertyTypes forbids explicit undefined
const explicitUndefined: S['TrackMetadataPatchNullable'] = {title:undefined};
// @ts-expect-error numeric wire revisions are forbidden
const revision: S['Revision'] = 123;
// @ts-expect-error number must not be a NaN-like string
const duration: S['TrackMetadataPatchNullable'] = {durationSeconds:'NaN'};
// @ts-expect-error action null is expressed with clear
const actionNull: S['TrackMetadataPatchActions'] = {title:null};
export function source(s:S['TrackSource']):string {switch(s.kind){case 'file':return s.fileExtension;case 'youtube':return s.videoId;default:const never:never=s;return never;}}
export function event(e:S['EventPayload']):string {switch(e.kind){case 'queue.changed':return e.queueRevision;case 'job.progressed':return e.progress.stage;default:const never:never=e;return never;}}
export function action(p:S['TrackMetadataPatchActions']):string|undefined {if(p.title===undefined)return undefined;switch(p.title.kind){case 'set':return p.title.value;case 'clear':return 'clear';default:const never:never=p.title;return never;}}
export function response(r:S['CallResponse']):unknown {return r.kind==='success'?r.result:r.error;}
export function details(d:S['ErrorDetails']):unknown{return d.kind==='validation'?d.fields:d.reason;}
export function job(j:S['JobResult']):number{return j.kind==='scan'?j.tracksAdded:j.tracksRipped;}
export function media(m:S['MediaResolution']):string {switch(m.kind){case 'ready':return m.byteSize;case 'preparing':return m.jobId;case 'unavailable':return m.reason;default:const never:never=m;return never;}}
import type { paths } from '../gen/schema';
type BinaryIsString = Assert<Equal<paths['/v1/assets/{assetId}/renditions/{renditionId}']['get']['responses'][206]['content']['audio/*'],string>>;
type SourceKind = Assert<Equal<S['TrackSource']['kind'],'file'|'youtube'>>;
type EventKind = Assert<Equal<S['EventPayload']['kind'],'queue.changed'|'job.progressed'>>;
type ActionDurationString = Assert<Equal<Extract<NonNullable<S['TrackMetadataPatchActions']['durationSeconds']>, {kind:'set'}>['value'],string>>;
import type { operations } from '../gen/schema';
type OperationNames = Assert<Equal<keyof operations,'listTracks'|'updateTrackMetadata'|'subscribeEvents'|'readMedia'|'invoke'>>;
type SSEIsString = Assert<Equal<operations['subscribeEvents']['responses'][200]['content']['text/event-stream'],string>>;
